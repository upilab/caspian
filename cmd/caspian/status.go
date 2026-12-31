// `caspian status`: the orgs, projects and instances on this machine.
//
// Key responsibilities:
//
//   - Tree: on a terminal, every org, project and instance, with each project's setup repository,
//     the totals and what needs attention.
//   - Table: piped or with --flat, the flat table of instances for scripts.
//   - Cards: with a name, the card of that org, project or instance, and an instance's processes
//     while it runs.

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"caspian/internal/cli"
	"caspian/internal/config"
	"caspian/internal/image"
	"caspian/internal/instance"
	"caspian/internal/secrets"
	"caspian/internal/state"
	"caspian/internal/ui"
)

// newStatusCommands builds `caspian status [name]`.
func newStatusCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	var flat bool
	statusCmd := &cobra.Command{
		Use:   "status [name]",
		Short: "Show every org, project and instance; with a name, the card of that org, project or instance",
		Args:  cli.MaxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			if len(args) == 1 {
				return printCard(out, g, args[0])
			}
			// The tree is for people: piped, or with --flat, the table.
			if flat || !ui.New(out).Color() {
				return printStatuses(out, g)
			}
			home, err := g.home()
			if err != nil {
				return err
			}
			paths, err := config.HostPaths(home)
			if err != nil {
				return err
			}
			return printTree(out, home, paths)
		},
	}
	statusCmd.Flags().BoolVar(&flat, "flat", false, "one line per instance, as when piped")
	commands = append(commands, statusCmd)

	return commands
}

// statusProject is a project of the tree: where its setup repository is, the
// image version it names and its instances.
type statusProject struct {
	org, name string
	dir       string
	// problem says why the setup repository cannot be read: gone, or
	// naming another project now; "" when it loads.
	problem string
	// config is the project's configuration when its folder loads.
	config *config.Config
	// instances are its instances, sorted by name.
	instances []instance.Status
}

// inventory gathers the orgs, their projects and their instances.
func inventory(home state.Home, paths state.Paths) ([]string, []*statusProject, []instance.Status, error) {
	statuses, err := instance.AllStatuses(home, paths)
	if err != nil {
		return nil, nil, nil, err
	}
	instance.FillUsage(paths, statuses)
	known, err := instance.Projects(paths, "")
	if err != nil {
		return nil, nil, nil, err
	}
	orgs, err := config.Orgs(home)
	if err != nil {
		return nil, nil, nil, err
	}
	var projects []*statusProject
	for _, p := range known {
		project := &statusProject{org: p[0], name: p[1]}
		project.dir, _ = instance.ProjectFolder(paths, p[0], p[1])
		project.problem = projectProblem(home, project)
		for _, s := range statuses {
			if s.Record.Org == p[0] && s.Record.Project == p[1] {
				project.instances = append(project.instances, s)
			}
		}
		if !slices.Contains(orgs, p[0]) {
			orgs = append(orgs, p[0])
		}
		projects = append(projects, project)
	}
	slices.Sort(orgs)
	return orgs, projects, statuses, nil
}

// projectProblem loads a project's configuration from its folder, and says
// why it cannot.
func projectProblem(home state.Home, p *statusProject) string {
	if _, err := os.Stat(filepath.Join(p.dir, "caspian.yaml")); p.dir == "" || err != nil {
		return "folder missing"
	}
	merged, err := config.Load(config.Options{Dir: p.dir, Home: home})
	if err != nil {
		return "caspian.yaml does not load"
	}
	if merged.Config.Org != p.org || merged.Config.Project.Name != p.name {
		return "now names " + merged.Config.Org + "." + merged.Config.Project.Name
	}
	p.config = &merged.Config
	return ""
}

// stateText returns an instance's state: its marker in the state's color and the word plain, so
// that the eye finds the marker and reads the word. A stopped instance is dimmed as a whole.
func stateText(p *ui.Printer, s instance.Status) string {
	switch {
	case s.Ready:
		return p.Paint(ui.Green, "●") + " running"
	case s.Running:
		return p.Paint(ui.Cyan, "◐") + " booting"
	}
	return p.Paint(ui.Dim, "○ stopped")
}

// pad fills text to width columns.
func pad(text string, width int) string {
	return text + strings.Repeat(" ", max(width-utf8.RuneCountInString(text), 0))
}

// printTree writes every org, project and instance as a tree, then the
// totals and what needs attention.
func printTree(w io.Writer, home state.Home, paths state.Paths) error {
	orgs, projects, statuses, err := inventory(home, paths)
	if err != nil {
		return err
	}
	p := ui.New(w)
	// The names' column is as wide as the widest line's start.
	width := 22
	for _, project := range projects {
		width = max(width, len(project.org)+2, 3+len(project.name)+2)
		for _, s := range project.instances {
			width = max(width, 6+len(s.Record.Name)+2)
		}
	}
	columns := columnsOf(statuses)
	var behind []string
	for _, org := range orgs {
		_, _ = fmt.Fprintln(w, p.Paint(ui.Bold, pad(org, width))+p.Paint(ui.Dim, home.Short(home.Org(org))))
		var mine []*statusProject
		for _, project := range projects {
			if project.org == org {
				mine = append(mine, project)
			}
		}
		for i, project := range mine {
			branch, stem := "├─ ", "│  "
			if i == len(mine)-1 {
				branch, stem = "└─ ", "   "
			}
			where := home.Short(project.dir)
			if project.problem != "" {
				where = p.Paint(ui.Yellow, where+" ("+project.problem+")")
			}
			version := ""
			if project.config != nil {
				version = "  " + p.Paint(ui.Dim, project.config.Org+"/"+project.config.Project.Image)
			}
			_, _ = fmt.Fprintln(w, p.Paint(ui.Dim, branch)+p.Paint(ui.Bold, project.name)+
				strings.Repeat(" ", max(width-3-len(project.name), 1))+where+version)
			if len(project.instances) == 0 {
				_, _ = fmt.Fprintln(w, p.Paint(ui.Dim, stem+"└─ no instances"))
			}
			for j, s := range project.instances {
				twig := "├─ "
				if j == len(project.instances)-1 {
					twig = "└─ "
				}
				line := p.Paint(ui.Dim, stem+twig) + pad(s.Record.Name, width-6) + instanceSummary(p, s, columns)
				if !s.Running {
					line = p.Paint(ui.Dim, stem+twig+pad(s.Record.Name, width-6)+"○ stopped")
				}
				_, _ = fmt.Fprintln(w, line)
				if s.Behind {
					behind = append(behind, s.Record.ID().String())
				}
			}
		}
	}
	return printTotals(w, home, len(orgs), len(projects), statuses, behind)
}

// keptText says in short what keeps a running instance running: the background ("bg"), the
// number of its connections ("+2"), or both ("bg +2"); nothing for an instance that is about to
// stop. The card of the instance names both in full.
func keptText(s instance.Status) string {
	var parts []string
	if s.Background {
		parts = append(parts, "bg")
	}
	if n := len(s.Connections); n > 0 {
		parts = append(parts, fmt.Sprintf("+%d", n))
	}
	return strings.Join(parts, " ")
}

// barCells is the length of a bar in the tree and in a card.
const barCells = 8

// treeColumns holds the widths of the columns that the running instances' lines share, so that
// their bars stand under each other.
type treeColumns struct{ kept, cpu, memory int }

// columnsOf returns the widths for these instances.
func columnsOf(statuses []instance.Status) treeColumns {
	var c treeColumns
	for _, s := range statuses {
		if s.Running {
			c.kept = max(c.kept, len(keptText(s)))
			c.cpu = max(c.cpu, len(cpuText(s)))
			c.memory = max(c.memory, len(humanBytes(s.MemoryNow())))
		}
	}
	return c
}

// cpuText is an instance's number of vCPUs.
func cpuText(s instance.Status) string { return fmt.Sprintf("%d CPU", s.CPU) }

// usagePercents returns an instance's load of the last minute and the share of its memory that
// it occupies, in percent; -1 for both while its guest has not answered.
func usagePercents(s instance.Status) (load, occupied int) {
	if !s.Usage {
		return -1, -1
	}
	return s.LoadPercent(), s.OccupiedPercent()
}

// instanceSummary is the rest of a running instance's line in the tree: its state, what keeps
// it running, its vCPUs with the bar of its load, and the memory it has now with the bar of what
// it occupies, each bar with its percent. After them comes only what needs attention. The SSH
// name, the ports and the other numbers are in the instance's card.
func instanceSummary(p *ui.Printer, s instance.Status, c treeColumns) string {
	line := stateText(p, s)
	if c.kept > 0 {
		line += " " + p.Paint(ui.Dim, pad(keptText(s), c.kept))
	}
	if !s.Ready {
		return strings.TrimRight(line, " ")
	}
	load, occupied := usagePercents(s)
	// The vCPUs and the memory are plain and the percents dimmed, so that the two differ.
	memory := leftPad(humanBytes(s.MemoryNow()), c.memory)
	if s.Over {
		memory = p.Paint(ui.Yellow, memory)
	}
	// A bar is full at 100 %: a load above that, where programs wait for a CPU, stands out.
	loadStyle := ui.Dim
	if load > 100 {
		loadStyle = ui.Red
	}
	line += "  " + leftPad(cpuText(s), c.cpu) + " " + p.Bar(load, barCells) +
		" " + p.Paint(loadStyle, percentText(load)) +
		"   " + memory + " " + p.Bar(occupied, barCells) +
		" " + p.Paint(ui.Dim, percentText(occupied))
	if s.Over {
		line += "   " + p.Paint(ui.Yellow, "given "+humanBytes(s.Given))
	}
	if s.Swapped > 0 {
		line += "   " + p.Paint(ui.Yellow, "swap")
	}
	if s.Behind {
		line += "   " + p.Paint(ui.Yellow, "behind")
	}
	return strings.TrimRight(line, " ")
}

// percentText is the number after a bar, right after it and filled to the width of "100%": a bar
// of 8 cells draws nothing under 7 %, and the number shows that it works. A share that is not
// known has no number.
func percentText(percent int) string {
	if percent < 0 {
		return "    "
	}
	return pad(fmt.Sprintf("%d%%", percent), 4)
}

// leftPad fills text to width columns, on its left.
func leftPad(text string, width int) string {
	return strings.Repeat(" ", max(width-utf8.RuneCountInString(text), 0)) + text
}

// usageFields writes what a running instance uses to its card, each with a bar: its load, its
// memory, and the disks as its guest sees them; then what its connections sent and received.
// The load and the disks are missing while its guest has not answered.
func usageFields(w io.Writer, p *ui.Printer, s instance.Status, running instance.State) {
	bar := func(percent int, text string) string {
		return p.Bar(percent, barCells) + "  " + text
	}
	load, occupied := usagePercents(s)
	memory := humanBytes(s.MemoryNow())
	if s.Usage {
		percent := func(load float64) int { return int(load*100/float64(max(s.CPU, 1)) + 0.5) }
		cardField(w, p, "load", bar(load, fmt.Sprintf("%d%% in the last minute, %d%% in 5, %d%% in 15", load,
			percent(s.Load[1]), percent(s.Load[2]))+"  "+p.Paint(ui.Dim, "of its "+cpuText(s))))
		memory = humanBytes(s.Occupied) + " occupied of " + memory
	}
	if s.Swapped > 0 {
		memory += " · " + p.Paint(ui.Yellow, humanBytes(s.Swapped)+" in swap")
	}
	if s.MemoryNow() < s.Memory {
		memory += " · recommended " + humanBytes(s.Memory)
	}
	if s.Over {
		memory += "  " + p.Paint(ui.Yellow, "given "+humanBytes(s.Given))
	}
	cardField(w, p, "memory", bar(occupied, memory))
	for _, disk := range []struct{ label, mount string }{{"work + home", "/work"}, {"system", "/"}} {
		if d, found := s.Disks[disk.mount]; found && d[1] > 0 {
			cardField(w, p, disk.label, bar(int(d[0]*100/d[1]), humanBytes(d[0])+" of "+humanBytes(d[1])))
		}
	}
	cardField(w, p, "network", humanBytes(running.Sent)+" sent · "+humanBytes(running.Received)+" received")
}

// memoryText is an instance's memory: what it has now while it runs, with its recommended memory
// when that is more, and with what it was given when it holds more than that. A stopped instance
// shows its recommended memory.
func memoryText(s instance.Status) string {
	if !s.Running {
		return humanBytes(s.Memory)
	}
	text := humanBytes(s.MemoryNow())
	if s.MemoryNow() < s.Memory {
		text += " of " + humanBytes(s.Memory)
	}
	if s.Over {
		text += " (given " + humanBytes(s.Given) + ")"
	}
	return text
}

// memoryCell is memoryText for the tree and the card: yellow for an instance that holds more than
// it was given.
func memoryCell(p *ui.Printer, s instance.Status) string {
	if s.Running && s.Over {
		return p.Paint(ui.Yellow, memoryText(s))
	}
	return p.Paint(ui.Dim, memoryText(s))
}

// printTotals writes the totals under status: the numbers of orgs, projects and instances, then
// the memory, as a bar of what the running VMs occupy together of limits.memory, with what they
// have now; and the command for each instance behind its caspian.yaml. A VM whose guest has not
// answered counts as occupying all that it has.
func printTotals(w io.Writer, home state.Home, orgs, projects int, statuses []instance.Status,
	behind []string) error {
	p := ui.New(w)
	limit, err := config.HostMemoryLimit(home)
	if err != nil {
		return err
	}
	var running int
	var has, occupied int64
	for _, s := range statuses {
		if s.Running {
			running++
			has += s.MemoryNow()
			if s.Usage {
				occupied += min(s.Occupied, s.MemoryNow())
			} else {
				occupied += s.MemoryNow()
			}
		}
	}
	total := fmt.Sprintf("%s, %d running", count(len(statuses), "instance"), running)
	if orgs > 0 {
		total = count(orgs, "org") + " · " + count(projects, "project") + " · " + total
	}
	_, _ = fmt.Fprintln(w)
	p.Note(total)
	if limit > 0 {
		_, _ = fmt.Fprintln(w, p.Paint(ui.Dim, "memory ")+p.Bar(int(occupied*100/limit), 3*barCells)+" "+
			p.Paint(ui.Dim, fmt.Sprintf("%s occupied · the VMs have %s · limits.memory %s", humanBytes(occupied),
				humanBytes(has), humanBytes(limit))))
	}
	for _, id := range behind {
		p.Note(id + " is behind its caspian.yaml: `caspian recreate " + id + "`")
	}
	return nil
}

// count writes a number of things: "1 org", "2 orgs".
func count(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return strconv.Itoa(n) + " " + thing + "s"
}

// cardField writes one line of a card: its label, dimmed, and its value.
func cardField(w io.Writer, p *ui.Printer, label, value string) {
	_, _ = fmt.Fprintf(w, "  %s %s\n", p.Paint(ui.Dim, pad(label, 11)), value)
}

// printCard writes the card of the org, project or instance a name means.
func printCard(w io.Writer, g *globals, name string) error {
	home, err := g.home()
	if err != nil {
		return err
	}
	paths, err := config.HostPaths(home)
	if err != nil {
		return err
	}
	orgs, projects, _, err := inventory(home, paths)
	if err != nil {
		return err
	}
	type candidate struct {
		kind, name string
		project    *statusProject
		id         instance.ID
	}
	var found []candidate
	if !strings.Contains(name, ".") && slices.Contains(orgs, name) {
		found = append(found, candidate{kind: "org", name: name})
	}
	for _, project := range projects {
		if name == project.name || name == project.org+"."+project.name {
			found = append(found, candidate{kind: "project", name: project.org + "." + project.name, project: project})
		}
	}
	ids, err := instance.Find(paths, name)
	if err != nil {
		return err
	}
	var instances []candidate
	for _, id := range ids {
		// A single word means an instance by its name here; a project by
		// its name is the project's card.
		if strings.Contains(name, ".") || id.Name == name {
			instances = append(instances, candidate{kind: "instance", name: id.String(), id: id})
		}
	}
	// In a setup repository, its project's instance of that name comes first.
	if merged, _, err := folderProject(g, home, io.Discard, false); err == nil && merged != nil {
		for _, c := range instances {
			if c.id.Org == merged.Config.Org && c.id.Project == merged.Config.Project.Name {
				instances = []candidate{c}
				break
			}
		}
	}
	found = append(found, instances...)
	switch len(found) {
	case 0:
		return ui.WithHelp(fmt.Errorf("there is no org, project or instance %s", name), "`caspian status` lists them")
	case 1:
	default:
		var names []string
		for _, c := range found {
			names = append(names, "  "+c.name+" ("+c.kind+")")
		}
		return fmt.Errorf("%s means several things; say which one:\n%s", name, strings.Join(names, "\n"))
	}
	switch c := found[0]; c.kind {
	case "org":
		return orgCard(w, home, paths, c.name, projects)
	case "project":
		return projectCard(w, home, paths, c.project)
	default:
		return instanceCard(w, g, home, paths, c.id, projects)
	}
}

// orgCard writes an org's card: its folder, projects, base, secrets and
// images.
func orgCard(w io.Writer, home state.Home, paths state.Paths, org string, projects []*statusProject) error {
	p := ui.New(w)
	_, _ = fmt.Fprintln(w, p.Paint(ui.Bold, org)+"  "+p.Paint(ui.Dim, "org"))
	folder := home.Short(home.Org(org))
	if _, err := os.Stat(home.Org(org)); err != nil {
		folder = p.Paint(ui.Yellow, folder+" (not created)")
	}
	cardField(w, p, "folder", folder)
	var names []string
	for _, project := range projects {
		if project.org == org {
			text := project.name
			if project.problem != "" {
				text += " " + p.Paint(ui.Yellow, "("+project.problem+")")
			}
			names = append(names, text)
		}
	}
	cardField(w, p, "projects", orNone(p, strings.Join(names, ", ")))
	cardField(w, p, "base", baseText(p, home, org))
	store, err := secrets.Load([]secrets.Folder{{Path: home.OrgSecrets(org)}})
	if err == nil {
		var secretNames []string
		for _, s := range store.Secrets {
			secretNames = append(secretNames, s.Name)
		}
		value := orNone(p, strings.Join(secretNames, ", "))
		if len(secretNames) > 0 {
			value += "  " + p.Paint(ui.Dim, "values never shown")
		}
		cardField(w, p, "secrets", value)
	}
	infos, err := image.Store{Paths: paths}.List()
	if err != nil {
		return err
	}
	var refs []string
	var size int64
	for _, info := range infos {
		if info.Org == org {
			refs = append(refs, info.Ref().String())
			size += info.Size
		}
	}
	value := orNone(p, strings.Join(refs, ", "))
	if len(refs) > 0 {
		value += "  " + p.Paint(ui.Dim, humanBytes(size))
	}
	cardField(w, p, "images", value)
	return nil
}

// baseText says which base an org's builds use.
func baseText(p *ui.Printer, home state.Home, org string) string {
	dir := image.OrgBase(home, org)
	if _, err := os.Stat(dir); err == nil {
		return "the org's own  " + p.Paint(ui.Dim, home.Short(dir))
	}
	return "Caspian's default  " + p.Paint(ui.Dim, "`caspian org base "+org+"` writes it to change it")
}

// orNone returns text, or a dimmed "none" when it is empty.
func orNone(p *ui.Printer, text string) string {
	if text == "" {
		return p.Paint(ui.Dim, "none")
	}
	return text
}

// projectCard writes a project's card: its folder, image, base, resources,
// services, network, mounts and instances.
func projectCard(w io.Writer, home state.Home, paths state.Paths, project *statusProject) error {
	p := ui.New(w)
	_, _ = fmt.Fprintln(w, p.Paint(ui.Bold, project.org+"."+project.name)+"  "+p.Paint(ui.Dim, "project"))
	folder := home.Short(project.dir)
	if project.problem != "" {
		folder = p.Paint(ui.Yellow, folder+" ("+project.problem+")")
	}
	cardField(w, p, "folder", folder)
	if c := project.config; c != nil {
		ref, err := image.ParseRef(c.Project.Image, c.Org)
		if err != nil {
			return err
		}
		built := p.Paint(ui.Yellow, "not built yet")
		if info, err := (image.Store{Paths: paths}).Get(ref); err == nil {
			built = p.Paint(ui.Dim, fmt.Sprintf("built %s · %s · build %.12s", info.Built.Local().Format(time.DateOnly),
				humanBytes(info.Size), strings.TrimPrefix(info.ImageID, "sha256:")))
		}
		cardField(w, p, "image", ref.String()+"  "+built)
		if fromBase, err := image.StartsFromBase(c.Project.Containerfile); err == nil && fromBase {
			cardField(w, p, "base", baseText(p, home, c.Org))
		}
		cardField(w, p, "resources", fmt.Sprintf("%d CPU · %s · %s disk · %s system disk", c.Resources.CPU,
			humanBytes(c.Resources.Memory), humanBytes(c.Resources.Disk), humanBytes(c.Resources.SystemDisk)))
		var services []string
		for _, s := range c.Services {
			services = append(services, s.Name)
		}
		cardField(w, p, "services", orNone(p, strings.Join(services, ", ")))
		cardField(w, p, "network", fmt.Sprintf("%d rules  %s", len(c.NetworkAllow),
			p.Commands("`caspian config show` lists them")))
		var mounts []string
		for _, m := range c.Mounts {
			mounts = append(mounts, m.Written+" → "+m.Guest)
		}
		cardField(w, p, "mounts", orNone(p, strings.Join(mounts, ", ")))
	}
	var instances []string
	for _, s := range project.instances {
		text := s.Record.Name + " " + stateText(p, s)
		if s.Behind {
			text += " " + p.Paint(ui.Yellow, "(behind)")
		}
		instances = append(instances, text)
	}
	cardField(w, p, "instances", orNone(p, strings.Join(instances, ", ")))
	return nil
}

// instanceCard writes an instance's card, then its processes when it runs.
func instanceCard(w io.Writer, g *globals, home state.Home, paths state.Paths, id instance.ID,
	projects []*statusProject) error {
	p := ui.New(w)
	var status instance.Status
	var project *statusProject
	for _, candidate := range projects {
		for _, s := range candidate.instances {
			if s.Record.ID() == id {
				status, project = s, candidate
			}
		}
	}
	if project == nil {
		return fmt.Errorf("there is no instance %s", id)
	}
	_, _ = fmt.Fprintln(w, p.Paint(ui.Bold, id.String())+"  "+p.Paint(ui.Dim, "instance"))
	state := stateText(p, status)
	detail := cpuText(status) + " · "
	running, _ := instance.Running(instance.DirsOf(paths, id))
	if status.Running && !running.Started.IsZero() {
		detail = fmt.Sprintf("since %s (%s) · ", running.Started.Local().Format("15:04"),
			time.Since(running.Started).Round(time.Minute)) + detail
	}
	if status.Running {
		detail = strings.TrimSuffix(detail, " · ")
		cardField(w, p, "state", state+"  "+p.Paint(ui.Dim, detail))
		background := "yes, until " + p.Paint(ui.Command, "caspian stop")
		if !status.Background {
			background = "no: it stops when its last connection closes"
		}
		cardField(w, p, "background", background)
		cardField(w, p, "connections", orNone(p, strings.Join(status.Connections, ", ")))
		usageFields(w, p, status, running)
	} else {
		cardField(w, p, "state", state+"  "+p.Paint(ui.Dim, detail)+memoryCell(p, status))
	}
	cardField(w, p, "ssh", p.Paint(ui.Command, instance.SSHName(paths, id)))
	var ports []string
	for _, port := range status.Ports {
		ports = append(ports, fmt.Sprintf("%d → 127.0.0.1:%d", port.Guest, port.Host))
	}
	if len(ports) > 0 {
		cardField(w, p, "ports", strings.Join(ports, ", "))
	}
	img := status.Record.Image
	if status.Behind {
		img += "  " + p.Paint(ui.Yellow, "behind: caspian.yaml names "+status.Current)
	}
	cardField(w, p, "image", img)
	system, work := instance.DiskUse(paths, id)
	cardField(w, p, "disks", fmt.Sprintf("system %s · work %s", humanBytes(system), humanBytes(work))+"  "+
		p.Paint(ui.Dim, "on this machine"))
	cardField(w, p, "project", project.org+"."+project.name+"  "+p.Paint(ui.Dim, home.Short(project.dir)))
	cardField(w, p, "files", p.Paint(ui.Dim, home.Short(instance.DirsOf(paths, id).State)))
	if !status.Record.Created.IsZero() {
		cardField(w, p, "created", status.Record.Created.Local().Format(time.DateOnly))
	}
	if !status.Ready {
		return nil
	}
	m, _, err := findInstanceWith(g, id.String(), io.Discard, lookup{tolerant: true})
	if err != nil {
		return err
	}
	list, err := m.Processes(id)
	if err != nil {
		return errors.Join(errors.New("its processes"), err)
	}
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "  "+p.Paint(ui.Dim, "processes"))
	table := ui.Table{Header: []string{"PID", "USER", "MEMORY", "CPU TIME", "COMMAND"},
		Right: map[int]bool{0: true, 2: true}, Indent: "  "}
	for _, proc := range list {
		table.Add(ui.Cell{Text: strconv.Itoa(proc.PID)}, ui.Cell{Text: proc.User},
			ui.Cell{Text: humanBytes(proc.RSS)},
			ui.Cell{Text: (time.Duration(proc.CPU) * time.Millisecond).Round(time.Second).String()},
			ui.Cell{Text: proc.Command})
	}
	p.Write(table)
	return nil
}
