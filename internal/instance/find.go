// Finding instances by name.
//
// A name is the full name org.project.name, or a shorter one, project.name, name or project,
// which means every instance it matches on the machine.
//
// Key responsibilities:
//
//   - Listing: [All] returns every instance on the machine that has a record, sorted by full
//     name.
//   - Matching: [Find] returns the instances a name matches, and refuses a name with more than
//     three parts or with a part that is not a valid name.

package instance

import (
	"path/filepath"
	"slices"
	"strings"

	"caspian/internal/state"
)

// All returns every instance on the machine, sorted by full name.
func All(paths state.Paths) ([]ID, error) {
	files, err := filepath.Glob(filepath.Join(paths.State, "*", "*", "*", recordFile))
	if err != nil {
		return nil, err
	}
	var ids []ID
	for _, file := range files {
		dir := filepath.Dir(file)
		ids = append(ids, ID{Org: filepath.Base(filepath.Dir(filepath.Dir(dir))),
			Project: filepath.Base(filepath.Dir(dir)), Name: filepath.Base(dir)})
	}
	slices.SortFunc(ids, func(a, b ID) int { return strings.Compare(a.String(), b.String()) })
	return ids, nil
}

// Find returns the instances a name matches: org.project.name that one;
// project.name the instances of that project and name in any org; a single
// word the instances of that name and those of projects of that name; ""
// every instance. The caller uses the one match, or lists several.
func Find(paths state.Paths, name string) ([]ID, error) {
	all, err := All(paths)
	if err != nil || name == "" {
		return all, err
	}
	parts := strings.Split(name, ".")
	if len(parts) > 3 {
		return nil, checkNameParts(name, []string{""})
	}
	if err := checkNameParts(name, parts); err != nil {
		return nil, err
	}
	var found []ID
	for _, id := range all {
		var match bool
		switch len(parts) {
		case 1:
			match = id.Name == parts[0] || id.Project == parts[0]
		case 2:
			match = id.Project == parts[0] && id.Name == parts[1]
		case 3:
			match = id == ID{Org: parts[0], Project: parts[1], Name: parts[2]}
		}
		if match {
			found = append(found, id)
		}
	}
	return found, nil
}
