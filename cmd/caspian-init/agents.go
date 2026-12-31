//go:build linux

// The generated agent instructions inside the VM.
//
// /work/AGENTS.md is written on every boot from what the host sends, owned by root so agents read
// it but do not change it. Where each tool looks for it, such as links for Codex, OpenCode and pi
// or Claude Code's settings, belongs to the image: caspian-guest sets it up with each tool it
// installs.
//
// Key responsibilities:
//
//   - Instructions: writes the host's text to /work/AGENTS.md with mode 0644; with no text, it
//     writes nothing.
//   - Atomic writes: writes a temporary file and renames it, so a reader never sees half of the
//     file; config.yaml and the work disk's layout file are written this way too.

package main

import (
	"fmt"
	"os"
)

// agentsPath is where every agent finds the generated instructions.
const agentsPath = "/work/AGENTS.md"

// writeAgentInstructions writes the generated AGENTS.md, owned by root so
// that agents read it but do not change it.
func writeAgentInstructions(text string) error {
	if text == "" {
		return nil
	}
	if err := writeFileAtomic(agentsPath, []byte(text), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", agentsPath, err)
	}
	return nil
}

// writeFileAtomic writes a file through a temporary file, so a reader never
// sees half of it.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".caspian-tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
