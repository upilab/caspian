// Tests for time zone name validation.
package protocol

import (
	"strings"
	"testing"
)

func TestValidTimezone(t *testing.T) {
	cases := map[string]bool{
		"UTC":                            true,
		"Etc/UTC":                        true,
		"Etc/GMT+5":                      true,
		"Etc/GMT-5":                      true,
		"Europe/Lisbon":                  true,
		"America/Argentina/Buenos_Aires": true,
		"US/East-Indiana":                true,
		"":                               false,
		"Local":                          false,
		"/etc/passwd":                    false,
		"Europe/":                        false,
		"Europe//Lisbon":                 false,
		".":                              false,
		"..":                             false,
		"../etc/passwd":                  false,
		"Europe/../UTC":                  false,
		"Europe/Lisbon\n":                false,
		"Europe/Lisbon;id":               false,
		"Europe/Lisbon ":                 false,
		strings.Repeat("a", 129):         false,
	}
	for name, want := range cases {
		if got := ValidTimezone(name); got != want {
			t.Errorf("ValidTimezone(%q) = %v, want %v", name, got, want)
		}
	}
}
