// Orgs and new projects: `caspian org ls`, `org add` and `init`.
//
// An org is a folder in ~/.caspian/orgs with its org.yaml, AGENTS.md, modules/ and a private
// secrets/ folder.
//
// Key responsibilities:
//
//   - Orgs: lists orgs, checks their names, creates an org's skeleton, and the personal org on
//     first use.
//   - New projects: `caspian init` writes a commented caspian.yaml and a .gitignore, and in the
//     caspian folder image/Containerfile and an AGENTS.md with examples, and never replaces a file but
//     AGENTS.md, which it keeps.
//   - Templates: the files both write live in templates/, as they are laid out there, and are
//     filled in with text/template.
//   - Secret references: every $secret.<name> and $secret.<name>.placeholder the configuration
//     uses ([Config.SecretReferences]).

package config

import (
	"cmp"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"caspian/internal/state"
	"caspian/internal/ui"
)

// orgName is what an org's or project's name may contain, as the schema says.
var orgName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Orgs returns the names of the orgs, sorted.
func Orgs(home state.Home) ([]string, error) {
	entries, err := os.ReadDir(home.Orgs())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var orgs []string
	for _, entry := range entries {
		if entry.IsDir() {
			orgs = append(orgs, entry.Name())
		}
	}
	slices.Sort(orgs)
	return orgs, nil
}

// templates holds the files that `caspian org add` and `caspian init` write,
// under org/ and project/ as they are laid out there (see render).
//
//go:embed templates
var templates embed.FS

// templateData is what the templates fill in.
type templateData struct {
	// Generated is the "Generated with" line.
	Generated string
	// Org is the org of a new project.
	Org string
	// Project is a new project's name, which also names its image.
	Project string
	// Memory is host.yaml's limits.memory.
	Memory string
}

// render fills in the template at path under templates/.
func render(path string, data templateData) (string, error) {
	t, err := template.ParseFS(templates, "templates/"+path)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err := t.Execute(&b, data); err != nil {
		return "", err
	}
	return b.String(), nil
}

// CheckOrgName refuses a name that cannot be an org's.
func CheckOrgName(name string) error {
	if !orgName.MatchString(name) {
		return fmt.Errorf("org name %q: use lower-case letters, digits, - and _", name)
	}
	return nil
}

// AddOrg creates an org's folder with a skeleton: org.yaml, AGENTS.md, an
// empty modules/ folder and a private secrets/ folder. An existing org is
// refused.
func AddOrg(home state.Home, name string) error {
	if !orgName.MatchString(name) {
		return fmt.Errorf("org name %q: use lower-case letters, digits, - and _", name)
	}
	dir := home.Org(name)
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("org %s already exists in %s", name, home.Short(dir))
	}
	return createOrg(home, name)
}

// createOrg writes an org's skeleton, and the schemas that its org.yaml names.
func createOrg(home state.Home, name string) error {
	if err := WriteSchemas(home); err != nil {
		return err
	}
	dir := home.Org(name)
	if err := os.MkdirAll(filepath.Join(dir, "modules"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(home.OrgSecrets(name), 0o700); err != nil {
		return err
	}
	data := templateData{Generated: GeneratedLine()}
	for _, file := range []string{"org.yaml", "AGENTS.md"} {
		content, err := render("org/"+file, data)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// EnsureOrg checks that an org exists. The personal org is created on first
// use; any other org must have been added.
func EnsureOrg(home state.Home, name string) error {
	if _, err := os.Stat(home.Org(name)); err == nil {
		return nil
	}
	if name == personalOrg {
		return createOrg(home, name)
	}
	return ui.WithHelp(fmt.Errorf("there is no org %s", name), fmt.Sprintf("`caspian org add %s` creates it", name))
}

// The files that `caspian init` writes besides caspian.yaml and .gitignore, relative to the setup
// repository: in its caspian folder, which no VM may share. The Containerfile is in a folder of its
// own, since the build reads the whole folder.
var (
	initContainerfile = filepath.Join(CaspianFolder, "image", "Containerfile")
	initAgents        = filepath.Join(CaspianFolder, "AGENTS.md")
)

// UnknownOrg is the error for a name that is no org, with the orgs that exist: the name is more
// often a mistake, such as a key where a target goes, than an org to create.
func UnknownOrg(home state.Home, name string) error {
	orgs, err := Orgs(home)
	if err != nil || len(orgs) == 0 {
		return ui.WithHelp(fmt.Errorf("there is no org %s", name), "`caspian org ls` lists the orgs")
	}
	return ui.WithHelp(fmt.Errorf("there is no org %s", name), "the orgs are "+strings.Join(orgs, ", "))
}

// Init writes a commented caspian.yaml and a .gitignore in dir, the project's setup repository,
// and in its caspian folder a default image/Containerfile and an AGENTS.md with examples, and
// returns their paths. It refuses to replace any of them but AGENTS.md, which it keeps when it exists.
// The project is named after the folder, without a "-caspian" suffix; org is the --org option, and
// the personal org when it is "".
func Init(home state.Home, dir, org string) ([]string, error) {
	org = cmp.Or(org, personalOrg)
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(dir)), "-caspian")
	if !orgName.MatchString(name) {
		return nil, fmt.Errorf("the folder name %q does not make a project name; use lower-case letters, "+
			"digits, - and _", filepath.Base(dir))
	}
	data := templateData{
		Generated: GeneratedLine(),
		Org:       org,
		Project:   name,
	}
	// The templates have the files' paths, but .gitignore's is named gitignore, since Go does not
	// embed a file whose name starts with a dot.
	order := []string{"caspian.yaml", initContainerfile, initAgents, ".gitignore"}
	files := map[string]string{}
	for _, file := range order {
		content, err := render("project/"+filepath.ToSlash(strings.Replace(file, ".gitignore", "gitignore", 1)), data)
		if err != nil {
			return nil, err
		}
		files[file] = content
	}
	// Lstat, so that a link counts as a file, even one that leads nowhere:
	// writing through it would write where it leads.
	for _, file := range []string{"caspian.yaml", initContainerfile, ".gitignore"} {
		if _, err := os.Lstat(filepath.Join(dir, file)); err == nil {
			return nil, fmt.Errorf("%s already exists", home.Short(filepath.Join(dir, file)))
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, initAgents)); err == nil {
		delete(files, initAgents)
	}
	if err := EnsureOrg(home, org); err != nil {
		return nil, err
	}
	var written []string
	for _, file := range order {
		if _, ok := files[file]; !ok {
			continue
		}
		path := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return written, err
		}
		if err := os.WriteFile(path, []byte(files[file]), 0o644); err != nil {
			return written, err
		}
		written = append(written, path)
	}
	return written, nil
}

// SecretReferences returns every reference to a secret in the
// configuration, as written: the services' tokens, the placeholders that
// their git sections name, and any in the variables (env).
func (c Config) SecretReferences() []string {
	var refs []string
	for _, s := range c.Services {
		refs = append(refs, s.Token)
		if s.Git != nil {
			refs = append(refs, s.Git.Placeholder)
		}
	}
	for _, v := range c.Env {
		refs = append(refs, secretReference.FindAllString(v.Value, -1)...)
	}
	return refs
}

// secretReference finds $secret.<name> and $secret.<name>.placeholder
// references in a value.
var secretReference = regexp.MustCompile(`\$secret\.[A-Za-z0-9_-]+(\.placeholder)?`)

// placeholderSuffix ends a reference to a secret's placeholder.
const placeholderSuffix = ".placeholder"
