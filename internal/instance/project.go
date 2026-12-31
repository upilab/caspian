// Each project's setup repository.
//
// Caspian records it in project.json the first time it uses the project from there, so
// `caspian create org.project.name` and `caspian image build project` work from any folder.
//
// Key responsibilities:
//
//   - Record: writes and removes a project's record of its setup repository.
//   - Lookup: a project's setup repository, the projects of a folder, and the projects a name
//     means; for a project without a record, its instances say.

package instance

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"caspian/internal/state"
)

// projectFile, in a project's state folder, names its setup repository.
const projectFile = "project.json"

// project is what projectFile holds.
type project struct {
	// SetupDir is the project's setup repository.
	SetupDir string `json:"setup_dir"`
}

// RecordProject records a project's setup repository.
func RecordProject(paths state.Paths, org, name, setupDir string) error {
	dir := paths.ProjectState(org, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeJSON(filepath.Join(dir, projectFile), project{SetupDir: setupDir})
}

// ErrUnknownProject is returned for a project whose setup repository Caspian
// has not recorded.
var ErrUnknownProject = errors.New("unknown project")

// ProjectFolder returns a project's recorded setup repository; for a project
// without a record, as after an interrupted create, that of one of its instances.
func ProjectFolder(paths state.Paths, org, name string) (string, error) {
	var p project
	err := readJSON(filepath.Join(paths.ProjectState(org, name), projectFile), &p)
	if err == nil && p.SetupDir != "" {
		return p.SetupDir, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	records, err := List(paths, org, name)
	if err != nil {
		return "", err
	}
	for _, r := range records {
		if r.SetupDir != "" {
			return r.SetupDir, nil
		}
	}
	return "", fmt.Errorf("%w: Caspian does not know the setup repository of %s.%s yet: run the command there "+
		"once, or give it with -C", ErrUnknownProject, org, name)
}

// ProjectsAt returns the projects whose setup repository is dir, as
// [ProjectFolder] finds it.
func ProjectsAt(paths state.Paths, dir string) ([][2]string, error) {
	all, err := Projects(paths, "")
	if err != nil {
		return nil, err
	}
	var found [][2]string
	for _, p := range all {
		if folder, err := ProjectFolder(paths, p[0], p[1]); err == nil && folder == dir {
			found = append(found, p)
		}
	}
	return found, nil
}

// ForgetProject removes a project's record of its setup repository.
func ForgetProject(paths state.Paths, org, name string) error {
	err := os.Remove(filepath.Join(paths.ProjectState(org, name), projectFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Projects returns the org and name of the projects called name (or, with
// org.name, that one; "" for all) that Caspian knows: those with a recorded
// setup repository or an instance.
func Projects(paths state.Paths, name string) ([][2]string, error) {
	files, err := filepath.Glob(filepath.Join(paths.State, "*", "*", projectFile))
	if err != nil {
		return nil, err
	}
	instances, err := filepath.Glob(filepath.Join(paths.State, "*", "*", "*", recordFile))
	if err != nil {
		return nil, err
	}
	for _, file := range instances {
		files = append(files, filepath.Dir(file))
	}
	seen := map[[2]string]bool{}
	var found [][2]string
	for _, file := range files {
		dir := filepath.Dir(file)
		p := [2]string{filepath.Base(filepath.Dir(dir)), filepath.Base(dir)}
		if seen[p] || (name != "" && name != p[1] && name != p[0]+"."+p[1]) {
			continue
		}
		seen[p] = true
		found = append(found, p)
	}
	slices.SortFunc(found, func(a, b [2]string) int { return strings.Compare(a[0]+"."+a[1], b[0]+"."+b[1]) })
	return found, nil
}
