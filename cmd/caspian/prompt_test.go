// Tests for the yes or no question: the hint after it and how each answer reads.

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestAskYesNo(t *testing.T) {
	for _, tc := range []struct {
		answer     string
		defaultYes bool
		want       bool
		hint       string
	}{
		{"\n", false, false, "[y/N]"},
		{"\n", true, true, "[Y/n]"},
		{"y\n", false, true, "[y/N]"},
		{" YES \n", false, true, "[y/N]"},
		{"n\n", true, false, "[Y/n]"},
		{"maybe\n", true, false, "[Y/n]"},
		{"", true, true, "[Y/n]"}, // the input ended: the default
	} {
		var out bytes.Buffer
		got, err := askYesNo(context.Background(), strings.NewReader(tc.answer), &out, "Add it?", tc.defaultYes)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want || out.String() != "Add it? "+tc.hint+" " {
			t.Errorf("answer %q, default %v: got %v after %q, want %v after %q", tc.answer, tc.defaultYes, got,
				out.String(), tc.want, "Add it? "+tc.hint+" ")
		}
	}
}
