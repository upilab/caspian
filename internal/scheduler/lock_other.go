//go:build !unix

// The admission lock outside Unix.
//
// No sandbox runs outside Unix, so admission needs no lock and lockRun takes none.
//
// Key responsibilities:
//
//   - Lock: lockRun takes no lock and returns a release function that does nothing.

package scheduler

// lockRun takes no lock.
func lockRun(string) (func(), error) { return func() {}, nil }
