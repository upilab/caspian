// The "Generated with" line at the top of every file Caspian writes for the developer to edit.
//
// [GeneratedLine] says which version wrote the file, from [Generator], which main sets, and when.
//
// Key responsibilities:
//
//   - Program: [Generator] names the program and its version, such as "caspian v0.1.0".
//   - Line: [GeneratedLine] returns the line, with the local date and time, for new org and
//     project files and the files of the default base image.

package config

import "time"

// Generator names the program that writes the files, such as
// "caspian v0.1.0"; main sets it from its version.
var Generator = "caspian"

// GeneratedLine returns "Generated with <Generator> (<local date and time>)".
func GeneratedLine() string {
	return "Generated with " + Generator + " (" + time.Now().Format("2006-01-02 15:04:05") + ")"
}
