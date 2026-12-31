// Tests for the order of versions.
package selfupdate

import "testing"

func TestOlderVersion(t *testing.T) {
	// Each version is older than all that follow it.
	order := []string{"0.1.0-phase1.4", "0.1.0", "0.1.1", "0.2.0-local.9", "0.2.0-local.31", "0.2.0-rc", "0.2.0-rc.1",
		"0.2.0-rc.1.1", "0.2.0-rc.beta", "0.2.0", "0.10.0", "1.0.0"}
	for i, a := range order {
		for j, b := range order {
			if got := olderVersion(a, b); got != (i < j) {
				t.Errorf("olderVersion(%q, %q) = %v, want %v", a, b, got, i < j)
			}
		}
	}
	for _, other := range []string{"dev", "", "1.0", "v2.0.0", "2.0.0 "} {
		if olderVersion("1.0.0", other) || olderVersion(other, "1.0.0") {
			t.Errorf("%q is no version, so it has no place in the order", other)
		}
	}
}
