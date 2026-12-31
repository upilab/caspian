// Tests for help in Caspian's style.
//
// These tests need no VM. They check how descriptions wrap.
package cli

import (
	"strings"
	"testing"
)

func TestWrap(t *testing.T) {
	text := "Remove old component versions, unused images and the folders of orgs"
	if got := wrap(text, 0); len(got) != 1 || got[0] != text {
		t.Errorf("no width keeps one line: %q", got)
	}
	got := wrap(text, 30)
	want := []string{"Remove old component versions,", "unused images and the folders", "of orgs"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("wrap at 30: %q", got)
	}
	if got := wrap("a reallylongwordthatdoesnotfit b", 8); len(got) != 3 || got[1] != "reallylongwordthatdoesnotfit" {
		t.Errorf("a long word gets a line of its own: %q", got)
	}
}
