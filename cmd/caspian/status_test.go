// Tests for `caspian status`.
//
// These tests need no VM. They check the tree of orgs, projects and instances and the cards,
// written plain as in a pipe.
package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"caspian/internal/config"
	"caspian/internal/instance"
	"caspian/internal/state"
	"caspian/internal/ui"
)

func TestStatusTree(t *testing.T) {
	instancesOnMachine(t)
	home, err := state.DefaultHome()
	if err != nil {
		t.Fatal(err)
	}
	paths, err := config.HostPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := printTree(&out, home, paths); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"organization1         ~/.caspian/orgs/organization1\n",
		"├─ project1           ~/project1  organization1/project1:1\n",
		"│  ├─ instance1       ○ stopped\n",
		"│  └─ main            ○ stopped\n",
		"└─ project2           ~/project2  organization1/project2:1\n",
		"   └─ main            ○ stopped\n",
		"1 org · 2 projects · 3 instances, 0 running",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the tree lacks %q:\n%s", want, out.String())
		}
	}
}

func TestStatusCards(t *testing.T) {
	_, elsewhere := instancesOnMachine(t)
	g := &globals{dir: elsewhere}
	card := func(name string) (string, error) {
		var out bytes.Buffer
		err := printCard(&out, g, name)
		return out.String(), err
	}
	for name, wants := range map[string][]string{
		"organization1": {"organization1  org\n", "  projects    project1, project2\n", "  base        Caspian's default"},
		"project1": {"organization1.project1  project\n", "  folder      ~/project1\n",
			"  image       organization1/project1:1  not built yet\n",
			"  base        Caspian's default", "  instances   instance1 ○ stopped, main ○ stopped\n"},
		"project2": {"organization1.project2  project\n"}, // a single word: the project, not its instance
		"instance1": {"organization1.project1.instance1  instance\n", "  state       ○ stopped",
			"  project     organization1.project1  ~/project1\n",
			"  ssh         project1.instance1.caspian\n"},
		"project2.main": {"organization1.project2.main  instance\n"},
	} {
		got, err := card(name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("the card of %s lacks %q:\n%s", name, want, got)
			}
		}
	}
	_, err := card("main")
	wantError(t, "several", err, "main means several things; say which one:\n"+
		"  organization1.project1.main (instance)\n  organization1.project2.main (instance)")
	_, err = card("nothing")
	wantError(t, "nothing", err, "there is no org, project or instance nothing")
}

func TestMemoryText(t *testing.T) {
	const gb = int64(1) << 30
	for want, s := range map[string]instance.Status{
		// A stopped instance shows its recommended memory.
		"8 GB": {Memory: 8 * gb},
		// A running one shows what it has now, with its recommended memory when that is more.
		"6 GB of 8 GB": {Running: true, Memory: 8 * gb, Has: 6 * gb, Given: 6 * gb},
		"4 GB":         {Running: true, Memory: 4 * gb, Has: 4 * gb, Given: 4 * gb},
		// One whose hypervisor does not answer shows its recommended memory.
		"2 GB": {Running: true, Memory: 2 * gb},
		// One that holds more than it was given shows both.
		"5.5 GB of 6 GB (given 4 GB)": {Running: true, Memory: 6 * gb, Has: 5632 << 20, Given: 4 * gb, Over: true},
	} {
		if got := memoryText(s); got != want {
			t.Errorf("memoryText(%+v) = %q, want %q", s, got, want)
		}
	}
}

func TestKeptText(t *testing.T) {
	for want, s := range map[string]instance.Status{
		"":      {},
		"bg":    {Background: true},
		"+1":    {Connections: []string{"shell"}},
		"bg +2": {Background: true, Connections: []string{"shell", "ssh"}},
		"+3":    {Connections: []string{"mount", "port", "ssh"}},
	} {
		if got := keptText(s); got != want {
			t.Errorf("keptText(%+v) = %q, want %q", s, got, want)
		}
	}
}

// TestInstanceSummary checks a running instance's line of the tree: the bars of its load and of
// what it occupies, under those of the other instances, and after them only what needs attention.
func TestInstanceSummary(t *testing.T) {
	const gb = int64(1) << 30
	p := ui.NewWithColor(io.Discard, false)
	statuses := map[string]instance.Status{
		"quiet": {Running: true, Ready: true, CPU: 8, Memory: 16 * gb, Has: 6 * gb, Given: 6 * gb,
			Connections: []string{"shell"}, Usage: true, Occupied: gb / 2, Load: [3]float64{1.9}},
		"busy": {Running: true, Ready: true, CPU: 2, Memory: 4 * gb, Has: 4 * gb, Given: 4 * gb, Background: true,
			Connections: []string{"shell", "ssh"}, Usage: true, Occupied: 3 * gb, Load: [3]float64{2.8}},
		"over": {Running: true, Ready: true, CPU: 16, Memory: 6 * gb, Has: 5632 << 20, Given: 4 * gb, Over: true,
			Background: true, Behind: true, Usage: true, Occupied: 5632 << 20, Load: [3]float64{4}},
		"silent": {Running: true, Ready: true, CPU: 4, Memory: 4 * gb, Has: 4 * gb, Given: 4 * gb, Background: true},
		// A guest that moved memory to its swap is marked.
		"swaps": {Running: true, Ready: true, CPU: 4, Memory: 8 * gb, Has: 4 * gb, Given: 4 * gb, Background: true,
			Usage: true, Occupied: 4 * gb, Swapped: gb, Load: [3]float64{4}},
		"booting": {Running: true, CPU: 2, Memory: 2 * gb, Connections: []string{"ssh"}},
	}
	var all []instance.Status
	for _, s := range statuses {
		all = append(all, s)
	}
	columns := columnsOf(all)
	for name, want := range map[string]string{
		"quiet":   "● running +1      8 CPU ━━╌╌╌╌╌╌ 24%      6 GB ━╌╌╌╌╌╌╌ 8%",
		"busy":    "● running bg +2   2 CPU ━━━━━━━━ 140%     4 GB ━━━━━━╌╌ 75%",
		"over":    "● running bg     16 CPU ━━╌╌╌╌╌╌ 25%    5.5 GB ━━━━━━━━ 100%   given 4 GB   behind",
		"silent":  "● running bg      4 CPU ········          4 GB ········",
		"swaps":   "● running bg      4 CPU ━━━━━━━━ 100%     4 GB ━━━━━━━━ 100%   swap",
		"booting": "◐ booting +1",
	} {
		if got := instanceSummary(p, statuses[name], columns); got != want {
			t.Errorf("the line of %s:\n%q, want\n%q", name, got, want)
		}
	}

	// With colors, the marker has the state's color, the word and the numbers of the vCPUs and
	// the memory are plain, and the percents are dimmed.
	c := ui.NewWithColor(io.Discard, true)
	want := c.Paint(ui.Green, "●") + " running " + c.Paint(ui.Dim, "+1   ") + "   8 CPU " + c.Bar(24, barCells) +
		" " + c.Paint(ui.Dim, "24% ") + "     6 GB " + c.Bar(8, barCells) + " " + c.Paint(ui.Dim, "8%  ")
	if got := instanceSummary(c, statuses["quiet"], columns); got != want {
		t.Errorf("the line of quiet with colors:\n%q, want\n%q", got, want)
	}
}
