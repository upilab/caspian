// The generated AGENTS.md of an instance.
//
// On every start it is written to the instance's state folder from the configuration of now,
// with the instance's config.yaml, and sent to the guest, which writes it to /work/AGENTS.md.
//
// Key responsibilities:
//
//   - Instructions: AGENTS.md holds the base instructions, then the agents.instructions files
//     in merge order, each after a line that names where it comes from.
//   - Configuration: config.yaml holds what `caspian config show <name>` prints for the
//     instance, after a header that says how to change it.

package instance

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"caspian/internal/instructions"
)

// writeInstructions writes the instance's AGENTS.md to its state folder, the
// base instructions and the agents.instructions files in merge order, and
// its configuration file, what `caspian config show <name>` prints.
func (m Manager) writeInstructions(id ID) error {
	if m.Merged == nil {
		return nil
	}
	merged := *m.Merged
	merged.Instance = id.Name
	var show strings.Builder
	if err := merged.Show(&show); err != nil {
		return err
	}
	var files []instructions.File
	for _, path := range m.Config.Instructions {
		content, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("agents.instructions: %w", err)
		}
		files = append(files, instructions.File{Source: m.Home.Short(path), Content: string(content)})
	}
	state := m.dirs(id).State
	config := instructions.ConfigFile(id.String(), show.String())
	if err := os.WriteFile(filepath.Join(state, showFile), []byte(config), 0o644); err != nil {
		return err
	}
	text := instructions.Generate(id.String(), files)
	return os.WriteFile(filepath.Join(state, agentsFile), []byte(text), 0o644)
}
