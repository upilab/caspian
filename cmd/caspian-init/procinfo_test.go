//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBalloonPages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vmstat")
	for text, want := range map[string]int64{
		"nr_free_pages 12\nnr_balloon_pages 524288\nballoon_inflate 1139968\n": 524288,
		"nr_free_pages 12\nballoon_inflate 1139968\n":                          0,
		"nr_balloon_pages -5\n":                                                0,
		"nr_balloon_pages many\n":                                              0,
	} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := balloonPages(path); got != want {
			t.Errorf("balloonPages of %q = %d, want %d", text, got, want)
		}
	}
	if got := balloonPages(filepath.Join(t.TempDir(), "missing")); got != 0 {
		t.Errorf("without the file: %d", got)
	}
}

func TestLoadAverages(t *testing.T) {
	for text, want := range map[string][3]float64{
		"0.42 1.50 12.07 3/154 20916\n": {0.42, 1.5, 12.07},
		"0.42 x -3 3/154 20916\n":       {0.42, 0, 0},
		"0.42\n":                        {0.42, 0, 0},
		"":                              {},
	} {
		path := filepath.Join(t.TempDir(), "loadavg")
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := loadAverages(path); got != want {
			t.Errorf("loadAverages of %q = %v, want %v", text, got, want)
		}
	}
	if got := loadAverages(filepath.Join(t.TempDir(), "missing")); got != [3]float64{} {
		t.Errorf("without the file: %v", got)
	}
}

func TestListens(t *testing.T) {
	table := filepath.Join(t.TempDir(), "tcp")
	// A connection on port 22, a socket that listens on 2222, and one that listens on 22.
	lines := "  sl  local_address rem_address   st tx_queue rx_queue\n" +
		"   0: 0100007F:0016 0100007F:C350 01 00000000:00000000\n" +
		"   1: 00000000:08AE 00000000:0000 0A 00000000:00000000\n"
	if err := os.WriteFile(table, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	if listens(table, 22) {
		t.Error("a connection on port 22 counts as a socket that listens")
	}
	if !listens(table, 2222) {
		t.Error("the socket that listens on 2222 is not found")
	}
	lines += "   2: 00000000:0016 00000000:0000 0A 00000000:00000000\n"
	if err := os.WriteFile(table, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	if !listens(table, 22) {
		t.Error("the socket that listens on 22 is not found")
	}
	if listens(filepath.Join(t.TempDir(), "missing"), 22) {
		t.Error("a table that cannot be read has a socket that listens")
	}
}
