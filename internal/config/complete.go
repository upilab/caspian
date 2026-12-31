// Completion and checks of a merged configuration.
//
// This file turns the built configuration into [Config], the typed values the rest of Caspian
// uses, and checks what only the whole configuration shows. build.go gathers the general values
// and the built entries into the tree it reads (see completionTree); the entries' own rules are
// checked before, in services.go.
//
// Key responsibilities:
//
//   - Types: [Config] and its parts; sizes such as "4GB" ([ParseSize]), ports and names for
//     machines read into Go types.
//   - Defaults: paths and each service's built-in headers, for what no file set.
//   - Mounts: expands $cache, $state, $project_cache and $project_state, orders the mounts so a
//     folder comes before the folders inside it, and refuses folders the host trusts.
//   - Whole-configuration checks: the project's keys and the reserved name images, names for
//     machines, the time zone, the user's name and email, and secrets in variables.

package config

import (
	"fmt"
	"net/netip"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	// Embed the IANA time zone database so Caspian validates the time zone even
	// on hosts without /usr/share/zoneinfo.
	_ "time/tzdata"

	httpservice "caspian/internal/services/http"
	"caspian/internal/state"
	"caspian/internal/tools"
	"caspian/internal/ui"
)

// Config is a merged configuration in Go types. Sizes are in bytes.
type Config struct {
	// Org is the org the project belongs to.
	Org string
	// Timezone is system.timezone, the VM's IANA time zone (such as
	// "Europe/Lisbon"), or empty to use the host's when the instance starts.
	Timezone string
	// User is the developer's name and email, which Git in the VM commits
	// with.
	User User
	// Project names the project, its image and the Containerfile that builds it.
	Project Project
	// Limits are this machine's limits; zero when host.yaml sets none.
	Limits Limits
	// Paths are the folders for state, caches and runtime files.
	Paths state.Paths
	// Resources are an instance's vCPUs, memory and disk.
	Resources Resources
	// Mounts are the shared folders, with their variables expanded.
	Mounts []Mount
	// Ports map ports in the VM to 127.0.0.1 on the host.
	Ports []Port
	// SecretFolders are the secrets folders, the org's own first.
	SecretFolders []string
	// Hosts are the entries' names for machines (network.hosts), in the
	// order of the entries.
	Hosts []Host
	// NetworkAllow holds every entry's network.allow rules.
	NetworkAllow []string
	// Build is the builder VM's vCPUs, memory and network.
	Build Build
	// Services are the entries' HTTP services, in the order of the entries.
	Services []HTTPService
	// Env holds the entries' variables, in order.
	Env []EnvVar
	// Instructions are the agents.instructions files, in merge order.
	Instructions []string
	// Tools are the entries' tools, in the order of the entries, with their
	// options, which caspian-guest installs.
	Tools []tools.Tool
}

// Host is a name for a machine on the local network, and its address.
type Host struct {
	Name    string
	Address netip.Addr
}

// HostAddrs returns the names for machines, in lower case, with their
// addresses; no two names differ only in case (see checkTogether).
func (c Config) HostAddrs() map[string]netip.Addr {
	addrs := map[string]netip.Addr{}
	for _, h := range c.Hosts {
		addrs[strings.ToLower(h.Name)] = h.Address
	}
	return addrs
}

// User is the user section: the developer's name and email. Each is empty
// when no file sets it.
type User struct {
	Name  string
	Email string
}

// Project is the project section: its name, its image and the Containerfile.
type Project struct {
	Name          string
	Image         string
	Containerfile string
}

// Limits are the limits of host.yaml.
type Limits struct {
	CPU    int
	Memory int64
}

// Build is the build section: the builder VM, which runs image builds, gets
// its own vCPUs and memory, and reaches only the destinations of Allow.
type Build struct {
	CPU int
	// Memory is the builder VM's recommended memory, and MemoryMin its minimum (see [Resources]).
	Memory    int64
	MemoryMin int64
	Allow     []string
}

// Resources is the resources section; a size is zero when no file sets it.
type Resources struct {
	CPU int
	// Memory is the recommended memory: the size the VM boots with and never passes.
	Memory int64
	// MemoryMin is the minimum memory, which the VM never runs with less than. When no file sets
	// memory_min, it is [defaultMemoryMin], or Memory when that is smaller.
	MemoryMin int64
	// Disk is the size of work.img: /work and the home, which last.
	Disk int64
	// SystemDisk is the size of overlay.img: the changes to the system (/),
	// which caspian recreate discards.
	SystemDisk int64
}

// Mount is one shared folder.
type Mount struct {
	// Host is the host folder, absolute and with its variable expanded.
	Host string
	// Written is the host side as the file wrote it when it starts with a
	// variable ($cache/downloads), for messages; otherwise it is Host.
	Written string
	Guest   string
}

// Port maps a port in the VM to a host port; HostPort 0 means "auto".
type Port struct {
	Guest    int
	HostPort int
}

// HTTPService is an entry's http, with its defaults applied, and its git,
// which hands the placeholder to Git; tools that read a variable get it from
// the entry's env.
type HTTPService struct {
	Name    string
	Hosts   []string
	Token   string // a $secret.<name> reference, never a value; its placeholder is the service's
	Headers []string
	Allow   []string   // requests that may carry the token; empty disables injection
	Block   []string   // requests that must never carry the token
	Git     *GitAccess // from the entry's git; nil when Git does not get the placeholder
}

// GitAccess is an entry's git: Git in the VM gets the placeholder of the
// service's token from /etc/caspian/git-credentials.
type GitAccess struct {
	Username    string
	Placeholder string // $secret.<name>.placeholder, naming the service's token
	// User is the entry's git.user: the author of commits in the repositories
	// whose remote is on the service's hosts. What it leaves empty comes
	// from [Config.User].
	User User
}

// EnvVar is one environment variable for the VM.
type EnvVar struct {
	Name  string
	Value string
}

// mountVariables are the variables a mount's host side may start with.
var mountVariables = []string{"$project_cache", "$project_state", "$cache", "$state"}

// complete applies the defaults, expands the mount variables, checks the
// whole configuration and fills m.Config.
func (m *Merged) complete(org string, home state.Home) error {
	t := m.tree
	project := t.stringAt("project", "name")
	for _, key := range []string{"name", "image", "containerfile"} {
		if t.lookup("project", key) == nil {
			return fmt.Errorf("%s: project needs %s", m.files[len(m.files)-1].title, key)
		}
	}
	// The org's state folder holds its projects and, in images/, its images.
	if project == "images" {
		return fmt.Errorf("%s: the project name images is reserved for the image store", m.title(
			t.lookup("project", "name").origin))
	}
	defaults := state.DefaultPaths(home)
	paths := t.subtable("paths")
	for key, path := range map[string]string{"state": defaults.State, "cache": defaults.Cache, "run": defaults.Run} {
		if paths.get(key) == nil {
			paths.set(key, &value{data: path, origin: "defaults"})
		}
	}
	m.Config = Config{
		Org: org,
		Project: Project{
			Name:          project,
			Image:         t.stringAt("project", "image"),
			Containerfile: t.stringAt("project", "containerfile"),
		},
		Paths: state.Paths{
			State: paths.stringAt("state"),
			Cache: paths.stringAt("cache"),
			Run:   paths.stringAt("run"),
		},
		SecretFolders: t.stringsAt("secrets", "folders"),
		NetworkAllow:  t.stringsAt("network", "allow"),
		Build:         Build{Allow: t.stringsAt("build", "allow")},
		Instructions:  t.stringsAt("agents", "instructions"),
	}
	steps := []func() error{
		m.completeSizes, m.completeTimezone, m.completeUser, m.completeMounts, m.completePorts, m.completeHosts,
		m.completeServices, m.warnNoAuthor, m.completeEnv, m.completeTools,
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// completeSizes converts the sizes of limits, resources and build into
// numbers.
func (m *Merged) completeSizes() error {
	t := m.tree
	var err error
	size := func(path ...string) int64 {
		v := t.lookup(path...)
		if v == nil || err != nil {
			return 0
		}
		var n int64
		n, err = ParseSize(v.data.(string))
		return n
	}
	m.Config.Limits = Limits{CPU: int(t.intAt("limits", "cpu")), Memory: size("limits", "memory")}
	m.Config.Resources = Resources{
		CPU:    int(t.intAt("resources", "cpu")),
		Memory: size("resources", "memory"),
		Disk:   size("resources", "disk"),
		// The system disk is smaller by default, so an agent whose /work is
		// full finds little room elsewhere, where recreate would discard it.
		SystemDisk: size("resources", "system_disk"),
	}
	m.Config.Build.CPU = int(t.intAt("build", "cpu"))
	m.Config.Build.Memory = size("build", "memory")
	if err != nil {
		return err
	}
	if m.Config.Resources.MemoryMin, err = m.memoryMin("resources", m.Config.Resources.Memory); err != nil {
		return err
	}
	m.Config.Build.MemoryMin, err = m.memoryMin("build", m.Config.Build.Memory)
	return err
}

// defaultMemoryMin is a sandbox's minimum memory when no file sets memory_min.
const defaultMemoryMin = 1 << 30

// memoryMin returns the minimum memory of a section, resources or build, whose recommended memory
// is memory. A minimum above the recommended memory is refused, and one below 1 GB gets a warning,
// unless the sandbox's memory is itself below 1 GB.
func (m *Merged) memoryMin(section string, memory int64) (int64, error) {
	v := m.tree.lookup(section, "memory_min")
	if v == nil {
		return min(defaultMemoryMin, memory), nil
	}
	written := v.data.(string)
	minimum, err := ParseSize(written)
	if err != nil {
		return 0, err
	}
	key := section + ".memory_min"
	if section == "build" {
		key = "build.resources.memory_min"
	}
	if minimum > memory {
		return 0, fmt.Errorf("%s: %s (%s) is above the memory (%s): the minimum is at most the recommended memory",
			m.title(v.origin), key, written, m.tree.stringAt(section, "memory"))
	}
	if tooSmall(minimum, memory) {
		m.Warnings = append(m.Warnings, fmt.Sprintf("%s: %s (%s) is below 1GB, which is too little for a VM that "+
			"runs an agent", m.title(v.origin), key, written))
	}
	return minimum, nil
}

// tooSmall reports whether a minimum memory deserves a warning: less than 1 GB is too little for
// a VM that runs an agent. A sandbox whose memory is itself below 1 GB cannot have more, so its
// minimum gets none.
func tooSmall(minimum, memory int64) bool {
	return minimum < defaultMemoryMin && memory >= defaultMemoryMin
}

// ParseSize reads a size such as "512MB", "4GB" or "1TB", in powers of 1024.
func ParseSize(text string) (int64, error) {
	units := map[string]int64{"MB": 1 << 20, "GB": 1 << 30, "TB": 1 << 40}
	for unit, factor := range units {
		if digits, ok := strings.CutSuffix(text, unit); ok {
			n, err := strconv.ParseInt(digits, 10, 64)
			if err != nil || n <= 0 || n > (1<<62)/factor {
				break
			}
			return n * factor, nil
		}
	}
	return 0, fmt.Errorf("size %q: write a whole number of MB, GB or TB, such as 8GB", text)
}

// completeMounts expands the variables of the mounts' host sides and checks
// that no two mounts share a guest path.
func (m *Merged) completeMounts() error {
	v := m.tree.get("mounts")
	if v == nil {
		return nil
	}
	c := &m.Config
	values := map[string]string{
		"$cache":         c.Paths.OrgCache(c.Org),
		"$project_cache": c.Paths.ProjectCache(c.Org, c.Project.Name),
		"$state":         c.Paths.OrgState(c.Org),
		"$project_state": c.Paths.ProjectState(c.Org, c.Project.Name),
	}
	guests := map[string]bool{}
	for _, item := range v.data.(*list).items {
		written := item.data.(string)
		host, guest, _ := strings.Cut(written, ":")
		hostWritten := host
		if strings.HasPrefix(host, "$") {
			expanded, ok := expandVariable(host, values)
			if !ok {
				return fmt.Errorf("%s: mount %q: unknown variable; use one of %s", m.title(item.origin), written,
					strings.Join(mountVariables, ", "))
			}
			item.data = expanded + ":" + guest
			item.note = "(" + host + ")"
			host = expanded
		}
		if reason := m.protectedMount(host); reason != "" {
			shown := written // as written with a variable; otherwise from the home, as other messages
			if !strings.HasPrefix(written, "$") {
				shown = m.home.Short(host) + ":" + guest
			}
			return fmt.Errorf("%s: mount %q: %s", m.title(item.origin), shown, reason)
		}
		if guests[guest] {
			return fmt.Errorf("%s: two mounts use %s in the VM", m.title(item.origin), guest)
		}
		guests[guest] = true
		c.Mounts = append(c.Mounts, Mount{Host: host, Written: hostWritten, Guest: guest})
	}
	// The VM mounts them in this order, so a folder comes before the folders
	// inside it: mounted after them, it would hide them. Otherwise the
	// order stays as written.
	slices.SortStableFunc(c.Mounts, func(a, b Mount) int {
		return strings.Count(path.Clean(a.Guest), "/") - strings.Count(path.Clean(b.Guest), "/")
	})
	return nil
}

// protectedMount says why a host folder may not be shared, or returns "".
// The VM may write anything into a shared folder, symbolic links included,
// so no mount may hold files the host trusts: ~/.caspian (secrets and keys),
// paths.state and paths.run (disks, records, sockets), the secrets folders,
// the files of the configuration and the modules folders, which the next
// start reads, an org's cache folder (its build cache), the image's folder,
// which holds the Containerfile and is what the next build reads, and the setup
// repository as a whole, its caspian folder, with the project's image, its
// agents' instructions and schema for editors, and its .git, whose settings Git on the host obeys
// (a core.fsmonitor or core.pager there runs on the host with `git diff`).
// Other folders inside the setup repository are fine, as is a subfolder of
// an org's cache, such as $cache/downloads. So no mount is ever part of the
// build context.
func (m *Merged) protectedMount(host string) string {
	c := &m.Config
	host = realPath(host)
	type trusted struct{ path, what string }
	folders := []trusted{
		{m.home.Dir, "Caspian's folder with every org's secrets"},
		{c.Paths.State, "Caspian's state (the instances' disks and records)"},
		{c.Paths.Run, "Caspian's run folder"},
		{filepath.Dir(c.Project.Containerfile), "the image's folder, which holds the Containerfile and is what the " +
			"next build reads (keep the Containerfile in a folder of its own, such as ./caspian/image)"},
	}
	for _, f := range c.SecretFolders {
		folders = append(folders, trusted{f, "the secrets folder " + m.home.Short(f)})
	}
	for _, f := range m.Files() {
		if filepath.IsAbs(f) {
			folders = append(folders, trusted{f, "the configuration file " + m.home.Short(f)})
		}
	}
	for _, f := range m.moduleFolders {
		folders = append(folders, trusted{f, "the modules folder " + m.home.Short(f)})
	}
	if m.setupDir != "" {
		if within(realPath(m.setupDir), host) {
			return "it would share the setup repository, whose configuration files, image and .git this " +
				"computer trusts; share a folder inside it instead, such as ./work"
		}
		folders = append(folders, trusted{filepath.Join(m.setupDir, ".git"), "the setup repository's .git, " +
			"whose settings Git obeys on this computer"})
		folders = append(folders, trusted{filepath.Join(m.setupDir, CaspianFolder), "the setup repository's " +
			CaspianFolder + " folder, with the project's image, its agents' instructions and the schema that " +
			"editors trust"})
	}
	for _, p := range folders {
		if p.path == "" {
			continue
		}
		if path := realPath(p.path); within(host, path) || within(path, host) {
			return "it would share " + p.what + "; share a folder outside it"
		}
	}
	// The cache folder, its parents and each org's folder in it hold build
	// caches; folders below an org's cache folder are fine.
	if cache := realPath(c.Paths.Cache); within(cache, host) ||
		within(host, cache) && strings.Count(strings.TrimPrefix(host, cache), string(filepath.Separator)) <= 1 {
		return "it would share an org's build cache; share a subfolder, such as $cache/downloads"
	}
	return ""
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// realPath returns a path with its symbolic links resolved, as far as it
// exists.
func realPath(path string) string {
	path = filepath.Clean(path)
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	if parent := filepath.Dir(path); parent != path {
		return filepath.Join(realPath(parent), filepath.Base(path))
	}
	return path
}

// expandVariable replaces the variable a host path starts with.
func expandVariable(host string, values map[string]string) (string, bool) {
	for _, name := range mountVariables {
		rest, ok := strings.CutPrefix(host, name)
		if ok && (rest == "" || strings.HasPrefix(rest, "/")) {
			return filepath.Join(values[name], rest), true
		}
	}
	return "", false
}

// completePorts reads the entries' ports. The schema checks that each is a
// port.
func (m *Merged) completePorts() error {
	ports := m.tree.lookup("ports")
	if ports == nil {
		return nil
	}
	t := ports.data.(*table)
	for _, key := range t.keys {
		guest, err := strconv.Atoi(key)
		if err != nil || guest > 65535 {
			return fmt.Errorf("%s: network.ports: %s is not a port", m.title(t.values[key].origin), key)
		}
		host, _ := t.values[key].data.(int64)
		m.Config.Ports = append(m.Config.Ports, Port{Guest: guest, HostPort: int(host)})
	}
	return nil
}

// completeHosts reads the entries' names for machines. The schema checks the
// shape of each name and address, and checkTogether that no two entries give
// one name; this checks what they cannot: a real IPv4 address, and a name
// that does not take over localhost.
func (m *Merged) completeHosts() error {
	hosts := m.tree.lookup("hosts")
	if hosts == nil {
		return nil
	}
	t := hosts.data.(*table)
	for _, key := range t.keys {
		origin := m.title(t.values[key].origin)
		addr, err := netip.ParseAddr(t.values[key].data.(string))
		if err != nil || !addr.Is4() {
			return fmt.Errorf("%s: network.hosts: %s: %q is not an IPv4 address", origin, key, t.values[key].data)
		}
		if strings.EqualFold(key, "localhost") {
			return fmt.Errorf("%s: network.hosts: localhost is the VM itself and cannot be renamed", origin)
		}
		m.Config.Hosts = append(m.Config.Hosts, Host{Name: key, Address: addr})
	}
	return nil
}

// completeServices applies each service's defaults. checkEntry and
// checkTogether have checked the services: each has hosts, a token and an allow list, its
// git names its placeholder, and a secret serves one service.
func (m *Merged) completeServices() error {
	services, ok := m.tree.lookup("services", "http").dataTable()
	if !ok {
		return nil
	}
	for _, name := range services.keys {
		s := services.values[name].data.(*table)
		setDefault(s, "headers", &list{items: []*value{{data: "Authorization", origin: "defaults"}}})
		service := HTTPService{
			Name:    name,
			Hosts:   s.stringsAt("hosts"),
			Token:   s.stringAt("token"),
			Headers: s.stringsAt("headers"),
			Allow:   s.stringsAt("allow"),
			Block:   s.stringsAt("block"),
		}
		for _, key := range []string{"allow", "block"} {
			rules, ok := s.get(key).listData()
			if !ok {
				continue
			}
			for _, item := range rules.items {
				text, _ := item.data.(string)
				if err := httpservice.ValidateRule(text); err != nil {
					return fmt.Errorf("%s: services.%s.http.%s: %w", m.title(item.origin), name, key, err)
				}
			}
		}
		if git, ok := m.tree.lookup("services", "git", name).dataTable(); ok {
			setDefault(git, "username", "oauth2")
			service.Git = &GitAccess{Username: git.stringAt("username"), Placeholder: git.stringAt("placeholder")}
			user, err := m.readUser(git, "services."+name+".git.user")
			if err != nil {
				return err
			}
			service.Git.User = user
		}
		m.Config.Services = append(m.Config.Services, service)
	}
	return nil
}

// setDefault gives a key its built-in default when no file set it.
func setDefault(t *table, key string, data any) {
	if t.get(key) == nil {
		t.set(key, &value{data: data, origin: "defaults"})
	}
}

// completeEnv reads the entries' variables, which hand the services'
// placeholders to the tools that read a variable. Two things only warn: a
// secret's value, which then enters the VM, because a variable is the
// developer's own choice; and a placeholder that no service replaces,
// because no service's token is that secret, so the tool sends it on as it
// is.
func (m *Merged) completeEnv() error {
	env := m.tree.lookup("env")
	if env == nil {
		return nil
	}
	replaced := map[string]bool{}
	for _, s := range m.Config.Services {
		replaced[s.Token+placeholderSuffix] = true
	}
	t := env.data.(*table)
	for _, key := range t.keys {
		text := t.values[key].data.(string)
		origin := m.title(t.values[key].origin)
		for _, ref := range secretReference.FindAllString(text, -1) {
			switch {
			case !strings.HasSuffix(ref, placeholderSuffix):
				m.Warnings = append(m.Warnings, fmt.Sprintf("%s: env: %s refers to a secret, whose value would "+
					"then enter the VM", origin, key))
			case !replaced[ref]:
				m.Warnings = append(m.Warnings, fmt.Sprintf("%s: env: %s holds %s, but no service has the token %s, "+
					"so no proxy replaces that placeholder", origin, key, ref, strings.TrimSuffix(ref, placeholderSuffix)))
			}
		}
		m.Config.Env = append(m.Config.Env, EnvVar{Name: key, Value: text})
	}
	return nil
}

// completeTools reads the entries' tools, with their options. The schema
// accepts only the tools that caspian-guest supports, and checkTogether
// refuses a tool that two entries name.
func (m *Merged) completeTools() error {
	v := m.tree.lookup("tools")
	if v == nil {
		return nil
	}
	for _, item := range v.data.(*list).items {
		name := item.data.(string)
		m.Config.Tools = append(m.Config.Tools, tools.Tool{Name: name, Version: m.tree.stringAt("tool", name, "version")})
	}
	return nil
}

// completeTimezone checks system.timezone when set: it must be a real IANA
// time zone name from Caspian's embedded tzdata database, never Go's special
// "Local" sentinel or a path traversal.
func (m *Merged) completeTimezone() error {
	v := m.tree.lookup("timezone")
	if v == nil {
		return nil
	}
	tz := v.data.(string)
	help := "use an IANA time zone such as Europe/Lisbon or UTC (run `timedatectl list-timezones` to see the list)"
	for _, part := range strings.Split(tz, "/") {
		if part == "." || part == ".." {
			return ui.WithHelp(fmt.Errorf("%s: system.timezone %q is not a valid IANA time zone", m.title(v.origin),
				tz), help)
		}
	}
	if tz == "Local" {
		return fmt.Errorf("%s: system.timezone %q is not an IANA time zone; omit it to use the host's",
			m.title(v.origin), tz)
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return ui.WithHelp(fmt.Errorf("%s: system.timezone %q is not a known IANA time zone", m.title(v.origin),
			tz), help)
	}
	m.Config.Timezone = tz
	return nil
}

// completeUser reads the user section.
func (m *Merged) completeUser() error {
	var err error
	m.Config.User, err = m.readUser(m.tree, "user")
	return err
}

// readUser reads the name and email of the user section of t, which the
// files write as path, and refuses a text that cannot be an author of Git's
// commits.
func (m *Merged) readUser(t *table, path string) (User, error) {
	var user User
	for _, part := range []struct {
		key   string
		field *string
	}{{"name", &user.Name}, {"email", &user.Email}} {
		v := t.lookup("user", part.key)
		if v == nil {
			continue
		}
		text := v.data.(string)
		if problem := authorProblem(text); problem != "" {
			return User{}, fmt.Errorf("%s: %s.%s %s", m.title(v.origin), path, part.key, problem)
		}
		*part.field = text
	}
	return user, nil
}

// warnNoAuthor warns when Git in the VM would have no author for the
// repositories of a Git service: neither user nor the entry's git.user sets
// the name or the email. Git then refuses the first commit, and an agent
// left alone at that error chooses an author himself. A project without a
// Git service gets no warning.
func (m *Merged) warnNoAuthor() error {
	var missing []string
	for _, part := range []struct {
		key string
		of  func(User) string
	}{{"user.name", func(u User) string { return u.Name }}, {"user.email", func(u User) string { return u.Email }}} {
		if part.of(m.Config.User) != "" {
			continue
		}
		if slices.ContainsFunc(m.Config.Services, func(s HTTPService) bool {
			return s.Git != nil && part.of(s.Git.User) == ""
		}) {
			missing = append(missing, part.key)
		}
	}
	if len(missing) > 0 {
		m.Warnings = append(m.Warnings, fmt.Sprintf("Git in the VM has no author for its commits: run `caspian "+
			"setup`, which asks for your name and email, or set %s in %s", strings.Join(missing, " and "),
			m.home.Short(m.home.HostFile())))
	}
	return nil
}

// authorProblem says why text cannot be an author's name or email, or
// returns "". The guest writes the text into Git's configuration, where a
// line break would start another setting, and Git itself removes < and >
// from an author. Caspian does not check that an email is a real address,
// as Git does not.
func authorProblem(text string) string {
	switch {
	case strings.TrimSpace(text) == "":
		return "is empty"
	case strings.ContainsAny(text, "<>"):
		return "has < or >, which Git does not accept in an author"
	case strings.ContainsFunc(text, unicode.IsControl):
		return "has a control character, such as a line break"
	}
	return ""
}

// title returns the title of the file with the given origin, to name it in a
// message the way config show lists it.
func (m *Merged) title(origin string) string {
	for _, f := range m.files {
		if f.origin == origin {
			return f.title
		}
	}
	return origin
}
