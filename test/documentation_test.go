// Tests of the user documentation: README.md and the folder doc. They need no KVM.
//
// They check what a reviewer overlooks: every YAML example loads, every link finds its page, the
// first line of every page is its navigation line, every diagram uses the same colors, and the
// release carries every page.

package test

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"caspian"
	"caspian/internal/config"
	"caspian/internal/state"
)

// homePage is the first page of the user documentation, and docFolder has all the others.
const (
	homePage  = "README.md"
	docFolder = "doc"
)

// notForUsers is the folder with the documents for Caspian's developers. An export of the source
// does not have it.
const notForUsers = docFolder + "/knowledge"

// longPages are the pages that a reader needs a contents list for.
var longPages = []string{"doc/getting_started.md", "doc/cli.md", "doc/troubleshooting.md"}

// palette holds the colors of every diagram: the background, the texts and arrows, and the fill and
// line of each meaning.
var palette = []string{"#2b384c", "#ffffff", "#d5deea", "#e2e8f0",
	"#36465e", "#8fa1ba", // the machine
	"#445672", "#f1f5f9", // the VM
	"#b9c6d8",            // the user, with the fill of the VM
	"#33435a",            // a part of something, with the line of the machine
	"#0e7490", "#67e8f9", // Caspian
	"#80640f", "#fde047", // a secret
	"#1f7046", "#86efac", // allowed
	"#8f3535", "#ff6b6b", // blocked
}

var (
	codeBlock  = regexp.MustCompile("(?ms)^(?:[ >]*<!-- caspian-test: ([^\\n]+) -->\n)?[ >]*```(\\w*)\n(.*?)^[ >]*```")
	quoteMark  = regexp.MustCompile(`(?m)^> ?`)
	inlineCode = regexp.MustCompile("`[^`\n]+`")
	// inlineYAML is an example in YAML's short form, as the tables have them.
	inlineYAML = regexp.MustCompile("`((?:services|resources|system|mounts|instances): \\{[^`]*\\})`")
	topLevel   = regexp.MustCompile(`^(services|resources|system|mounts|instances|agents|project|user|build):`)
	hostLevel  = regexp.MustCompile(`^(limits|paths):`)
	link       = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	heading    = regexp.MustCompile(`(?m)^#+ (.+)$`)
	embedded   = regexp.MustCompile(`image=data:image/svg\+xml,([A-Za-z0-9+/=]+)`)
	numbered   = regexp.MustCompile(`(?m)^(#{2,3}) (.+)$`)
	hexColor   = regexp.MustCompile(`#[0-9a-fA-F]{6}\b`)
	rgbColor   = regexp.MustCompile(`rgba?\(([^)]*)\)`)
)

// userFiles returns the files of the user documentation with an ending, by their path in the
// repository.
func userFiles(t *testing.T, ending string) map[string]string {
	t.Helper()
	files := map[string]string{}
	repo := os.DirFS("..")
	add := func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case path == notForUsers:
			return fs.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, ending):
			return nil
		}
		content, err := fs.ReadFile(repo, path)
		files[path] = string(content)
		return err
	}
	for _, start := range []string{homePage, docFolder} {
		if err := fs.WalkDir(repo, start, add); err != nil {
			t.Fatal(err)
		}
	}
	if len(files) == 0 {
		t.Fatalf("the documentation has no %s files", ending)
	}
	return files
}

// TestDocumentationIsInTheRelease finds a new folder of pages that the release does not carry.
func TestDocumentationIsInTheRelease(t *testing.T) {
	for _, ending := range []string{".md", ".png", ".svg"} {
		for path, content := range userFiles(t, ending) {
			if released, err := caspian.Documentation.ReadFile(path); err != nil || string(released) != content {
				t.Errorf("the release does not have %s; name its folder in documentation.go: %v", path, err)
			}
		}
	}
	if _, err := caspian.Documentation.Open(notForUsers); err == nil {
		t.Errorf("the release has %s, which is not for users", notForUsers)
	}
}

// title returns the title of a page.
func title(page string) string {
	if m := heading.FindStringSubmatch(codeBlock.ReplaceAllString(page, "")); m != nil {
		return m[1]
	}
	return ""
}

// TestDocumentationHasTheReleaseKey checks that Getting started, where a new user checks the first
// download, has the key that Caspian has built in.
func TestDocumentationHasTheReleaseKey(t *testing.T) {
	key, err := os.ReadFile("../internal/selfupdate/release-key.pub")
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile("../doc/getting_started.md")
	if err != nil {
		t.Fatal(err)
	}
	// The text before the key says that it is an Ed25519 key: 12 bytes, so the two can follow each other.
	if want := "MCowBQYDK2VwAyEA" + strings.TrimSpace(string(key)); !strings.Contains(string(page), want) {
		t.Errorf("getting_started.md lacks the release key %s", want)
	}
}

func TestDocumentationNavigation(t *testing.T) {
	pages := userFiles(t, ".md")
	for path, page := range pages {
		if path == homePage {
			continue
		}
		// From the page up to Home, then written the other way around.
		parts := []string{title(page)}
		folder := filepath.Dir(path)
		for dir := folder; ; dir = filepath.Dir(dir) {
			parent, name := homePage, "Home"
			if dir != docFolder {
				parent = dir + ".md"
				name = title(pages[parent])
			}
			if name == "" {
				t.Errorf("%s has no section page at %s", dir, parent)
			}
			if parent != path {
				to, err := filepath.Rel(folder, parent)
				if err != nil {
					t.Fatal(err)
				}
				parts = append(parts, "["+name+"]("+to+")")
			}
			if dir == docFolder {
				break
			}
		}
		slices.Reverse(parts)
		want := strings.Join(parts, " > ")
		if got, _, _ := strings.Cut(page, "\n"); got != want {
			t.Errorf("%s must start with its navigation line:\n%s\nnot with:\n%s", path, want, got)
		}
	}
}

// TestDocumentationNumbers checks the numbers of the headings, "## 1. Title" and "### 1.1 Title",
// which help a reader to follow a page. The README is the only page without them.
func TestDocumentationNumbers(t *testing.T) {
	for path, page := range userFiles(t, ".md") {
		if path == homePage {
			continue
		}
		var count [3]int // of the headings with two, three and four marks
		for _, line := range strings.Split(codeBlock.ReplaceAllString(page, ""), "\n") {
			marks, text, _ := strings.Cut(line, " ")
			level := len(marks) - 2
			if strings.Trim(marks, "#") != "" || level < 0 || level >= len(count) {
				continue
			}
			count[level]++
			clear(count[level+1:])
			want := fmt.Sprintf("%d.", count[0])
			for i := 1; i <= level; i++ {
				want = strings.TrimSuffix(want, ".") + fmt.Sprintf(".%d", count[i])
			}
			if !strings.HasPrefix(text, want+" ") {
				t.Errorf("%s: the heading %q must start with %q", path, line, marks+" "+want)
			}
		}
	}
}

// TestDocumentationContents compares the contents list of a long page with its headings.
func TestDocumentationContents(t *testing.T) {
	const title = "**Contents:**\n\n"
	for path, page := range userFiles(t, ".md") {
		_, list, ok := strings.Cut(page, title)
		if !ok {
			if slices.Contains(longPages, path) {
				t.Errorf("%s has no contents list: write %q", path, title)
			}
			continue
		}
		var want strings.Builder
		for _, m := range numbered.FindAllStringSubmatch(codeBlock.ReplaceAllString(page, ""), -1) {
			indent := strings.Repeat("  ", len(m[1])-2)
			fmt.Fprintf(&want, "%s- [%s](#%s)\n", indent, m[2], anchors("# " + m[2])[0])
		}
		if !strings.HasPrefix(list, want.String()+"\n") {
			t.Errorf("%s: the contents list must be:\n\n%s%s", path, title, want.String())
		}
	}
}

// TestDocumentationLinks also refuses a link out of the user documentation: the pages must work
// alone, without the rest of the repository.
func TestDocumentationLinks(t *testing.T) {
	pages, images := userFiles(t, ".md"), userFiles(t, ".png")
	linked := map[string]bool{homePage: true}
	for path, page := range pages {
		for _, l := range links(path, page) {
			content := pages[l.file]
			if _, err := fs.Stat(caspian.Documentation, l.file); err != nil {
				t.Errorf("%s links to %s, which is not in the user documentation", path, l.text)
			}
			if l.heading != "" && !slices.Contains(anchors(content), l.heading) {
				t.Errorf("%s links to %s, and that page has no such heading", path, l.text)
			}
			// A page's own navigation line leads up, so it does not count.
			if path != l.file && l.file != filepath.Dir(path)+".md" {
				linked[l.file] = true
			}
		}
	}
	for path := range pages {
		if !linked[path] {
			t.Errorf("no page links to %s", path)
		}
	}
	for path := range images {
		if !linked[path] {
			t.Errorf("no page shows %s", path)
		}
	}
}

// TestLinksForContributors checks the links of the two pages at the top that are not for users.
func TestLinksForContributors(t *testing.T) {
	for _, name := range []string{"CONTRIBUTING.md", "SECURITY.md"} {
		page, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range links(name, string(page)) {
			content, err := os.ReadFile(filepath.Join("..", l.file))
			if err != nil {
				t.Errorf("%s links to %s, which does not exist", name, l.text)
			} else if l.heading != "" && !slices.Contains(anchors(string(content)), l.heading) {
				t.Errorf("%s links to %s, and that page has no such heading", name, l.text)
			}
		}
	}
}

// pageLink is a link of a page to a file of the repository.
type pageLink struct {
	text    string // as the page has it
	file    string // the file, from the top of the repository
	heading string // the heading in it, or nothing
}

// links returns the links of the page at path, without those to websites.
func links(path, page string) []pageLink {
	var found []pageLink
	text := inlineCode.ReplaceAllString(codeBlock.ReplaceAllString(page, ""), "")
	for _, m := range link.FindAllStringSubmatch(text, -1) {
		if strings.HasPrefix(m[1], "https://") {
			continue
		}
		file, part, _ := strings.Cut(m[1], "#")
		target := path // a heading of the same page
		if file != "" {
			target = filepath.Join(filepath.Dir(path), file)
		}
		found = append(found, pageLink{text: m[1], file: target, heading: part})
	}
	return found
}

// anchors returns the names that GitLab gives the headings of a page.
func anchors(page string) []string {
	var names []string
	for _, m := range heading.FindAllStringSubmatch(codeBlock.ReplaceAllString(page, ""), -1) {
		name := regexp.MustCompile(`[^\w\- ]`).ReplaceAllString(strings.ToLower(m[1]), "")
		names = append(names, strings.ReplaceAll(name, " ", "-"))
	}
	return names
}

func TestDocumentationExamples(t *testing.T) {
	count := 0
	for path, page := range userFiles(t, ".md") {
		check := func(example, destination string) {
			count++
			if err := loadExample(t, example, destination); err != nil {
				t.Errorf("%s: this example does not load: %v\n%s", path, err, example)
			}
		}
		for _, m := range codeBlock.FindAllStringSubmatch(page, -1) {
			if m[2] == "yaml" {
				check(unindent(m[3]), m[1])
			}
		}
		for _, m := range inlineYAML.FindAllStringSubmatch(page, -1) {
			check(m[1], "")
		}
	}
	if count == 0 {
		t.Error("the pages have no YAML examples")
	}
}

// unindent takes the quote marks and the first line's indentation off a block's lines.
func unindent(block string) string {
	block = quoteMark.ReplaceAllString(block, "")
	indent := block[:len(block)-len(strings.TrimLeft(block, " "))]
	return strings.TrimPrefix(strings.ReplaceAll(block, "\n"+indent, "\n"), indent)
}

// loadExample loads an example in a project that `caspian init` just made: as its caspian.yaml when
// it names the org, as its caspian.local.yaml, or in the file that its first key belongs to,
// host.yaml or a modules file of the org. Lines without a key of the first level are entries of services.
// An org.yaml annotation adds the fragment to the org that init made.
func loadExample(t *testing.T, example, destination string) error {
	t.Helper()
	user := t.TempDir()
	home := state.Home{User: user, Dir: filepath.Join(user, ".caspian")}
	repo := filepath.Join(user, "hello")
	// The folder that the examples share with the VM.
	if err := os.MkdirAll(filepath.Join(repo, "shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Init(home, repo, ""); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(repo, "caspian.local.yaml")
	switch {
	case destination == "org.yaml":
		file = filepath.Join(home.Org("personal"), destination)
		org, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		example = string(org) + "\n" + example
	case destination != "":
		return fmt.Errorf("unknown caspian-test destination %q", destination)
	case strings.HasPrefix(example, "project:\n  org:"):
		file = filepath.Join(repo, "caspian.yaml")
	case hostLevel.MatchString(example):
		file = filepath.Join(home.Dir, "host.yaml")
	case strings.HasPrefix(example, "modules:"):
		file = filepath.Join(home.Dir, "orgs", "personal", "modules", "example.yaml")
	case !topLevel.MatchString(example):
		example = "services:\n  " + strings.ReplaceAll(strings.TrimRight(example, "\n"), "\n", "\n  ") + "\n"
	}
	if err := os.WriteFile(file, []byte(example), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := config.LoadAll(config.Options{Dir: repo, Home: home})
	return err
}

func TestDocumentationPictures(t *testing.T) {
	for path, page := range userFiles(t, ".md") {
		if strings.Contains(page, "```mermaid") {
			t.Errorf("%s has a Mermaid chart, which does not match our pictures: draw it in draw.io", path)
		}
	}
	for path, content := range userFiles(t, ".png") {
		if !strings.HasSuffix(path, ".drawio.png") {
			t.Errorf("%s: a picture is a .drawio.png, which draw.io can open and change", path)
			continue
		}
		diagram, err := pictureDiagram([]byte(content))
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for _, color := range otherColors(diagram) {
			t.Errorf("%s uses the color %s, which has no meaning in our diagrams", path, color)
		}
	}
}

// TestDocumentationIcons keeps one icon for each thing in every picture: a picture has no icon that
// is not in doc/images/icons. The color may differ.
func TestDocumentationIcons(t *testing.T) {
	plain := func(svg string) string { return hexColor.ReplaceAllString(svg, "#") }
	names, used := map[string]string{}, map[string]bool{}
	for path, svg := range userFiles(t, ".svg") {
		if strings.HasPrefix(path, "doc/images/icons/") {
			names[plain(svg)] = path
		}
	}
	for path, content := range userFiles(t, ".png") {
		diagram, err := pictureDiagram([]byte(content))
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for _, m := range embedded.FindAllStringSubmatch(diagram, -1) {
			svg, err := base64.StdEncoding.DecodeString(m[1])
			if err != nil {
				t.Fatal(err)
			}
			name, ok := names[plain(string(svg))]
			if !ok {
				t.Errorf("%s has an icon that is not in doc/images/icons: %s", path, svg)
			}
			used[name] = true
		}
	}
	for _, name := range names {
		if !used[name] {
			t.Errorf("no picture uses %s", name)
		}
	}
}

// otherColors returns the colors of a diagram that are not in the palette.
func otherColors(diagram string) []string {
	var others []string
	for _, color := range hexColor.FindAllString(diagram, -1) {
		if !slices.Contains(palette, strings.ToLower(color)) {
			others = append(others, color)
		}
	}
	for _, m := range rgbColor.FindAllStringSubmatch(diagram, -1) {
		var r, g, b int
		// A color with a fourth number is transparent, so it looks different on every page.
		n, _ := fmt.Sscanf(strings.ReplaceAll(m[1], " ", ""), "%d,%d,%d", &r, &g, &b)
		if n != 3 || strings.Count(m[1], ",") != 2 || !slices.Contains(palette, fmt.Sprintf("#%02x%02x%02x", r, g, b)) {
			others = append(others, m[0])
		}
	}
	return others
}

// pictureDiagram returns the diagram that draw.io keeps in a PNG: a compressed text chunk with
// percent-encoded XML.
func pictureDiagram(png []byte) (string, error) {
	const signature = 8
	for rest := png[min(signature, len(png)):]; len(rest) >= 12; {
		size := int(binary.BigEndian.Uint32(rest))
		if size > len(rest)-12 {
			break
		}
		kind, data := string(rest[4:8]), rest[8:8+size]
		rest = rest[12+size:]
		_, compressed, ok := bytes.Cut(data, []byte("\x00\x00"))
		if kind != "zTXt" || !ok {
			continue
		}
		reader, err := zlib.NewReader(bytes.NewReader(compressed))
		if err != nil {
			return "", err
		}
		text, err := io.ReadAll(reader)
		if err != nil {
			return "", err
		}
		diagram, err := url.PathUnescape(string(text))
		if err != nil {
			return "", err
		}
		if strings.Contains(diagram, "<mxGraphModel") {
			return diagram, nil
		}
	}
	return "", errors.New("the PNG holds no diagram: export it from draw.io with a copy of the diagram, uncompressed")
}
