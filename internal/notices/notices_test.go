// Tests for structured JSON notice storage (Add, Set, Delete, Read, Write).
package notices

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreAddSetDelete(t *testing.T) {
	store := Store{Path: filepath.Join(t.TempDir(), "caspian", "notices.json")}
	t1 := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 4, 10, 5, 0, 0, time.UTC)

	// Add fills default severity and timestamp when omitted, and ignores empty messages.
	if err := store.Add(Notice{Key: "empty", Message: "   "}); err != nil {
		t.Fatal(err)
	}
	if got := store.Read(); len(got) != 0 {
		t.Fatalf("empty message should not be stored: %+v", got)
	}
	if err := store.Add(Notice{Key: "timezone", Severity: SeverityWarning, Message: "first", Timestamp: t1}); err != nil {
		t.Fatal(err)
	}
	if err := store.Add(Notice{Key: "update", Message: "new version"}); err != nil {
		t.Fatal(err)
	}
	got := store.Read()
	if len(got) != 2 || got[0].Key != "timezone" || got[0].Severity != SeverityWarning || got[0].Message != "first" ||
		!got[0].Timestamp.Equal(t1) || got[1].Severity != SeverityInfo || got[1].Timestamp.IsZero() {
		t.Fatalf("after Add: %+v", got)
	}

	// Set replaces the existing notice with the same key in place.
	if err := store.Set(Notice{Key: "timezone", Severity: SeverityError, Message: "replaced", Timestamp: t2}); err != nil {
		t.Fatal(err)
	}
	got = store.Read()
	if len(got) != 2 || got[0].Key != "timezone" || got[0].Severity != SeverityError || got[0].Message != "replaced" ||
		!got[0].Timestamp.Equal(t2) || got[1].Key != "update" {
		t.Fatalf("after Set replace: %+v", got)
	}

	// Set appends when the key is new.
	oom := Notice{Key: "oom", Severity: SeverityError, Message: "process killed", Timestamp: t2}
	if err := store.Set(oom); err != nil {
		t.Fatal(err)
	}
	if got := store.Read(); len(got) != 3 || got[2].Key != "oom" {
		t.Fatalf("after Set append: %+v", got)
	}

	// Delete removes matching key; deleting the last remaining notices removes the file.
	if err := store.Delete("timezone"); err != nil {
		t.Fatal(err)
	}
	got = store.Read()
	if len(got) != 2 || got[0].Key != "update" || got[1].Key != "oom" {
		t.Fatalf("after Delete(timezone): %+v", got)
	}
	if err := store.Delete("update"); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("oom"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.Path); !os.IsNotExist(err) {
		t.Errorf("empty store should remove %s (%v)", store.Path, err)
	}
	if got := store.Read(); len(got) != 0 {
		t.Errorf("Read(missing) = %+v, want empty", got)
	}
}
