//go:build !linux

// The wait for a shared folder's previous virtiofsd, on other systems.
//
// Caspian runs no virtiofsd outside Linux, so none can be left to wait for.
//
// Key responsibilities:
//
//   - Wait: waitForPrevious returns at once, with no error.

package cloudhypervisor

import (
	"context"

	"caspian/internal/vm"
)

// waitForPrevious has nothing to wait for outside Linux.
func waitForPrevious(context.Context, string, vm.Share) error { return nil }
