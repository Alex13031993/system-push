package referencebackend

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDurableBoundedEventDedupeAndReopen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	path := filepath.Join(dir, "events.json")
	inbox, e := OpenInbox(path, 2)
	if e != nil {
		t.Fatal(e)
	}
	fresh, e := inbox.Record("event_one", []byte("stable"))
	if e != nil || !fresh {
		t.Fatal(fresh, e)
	}
	fresh, e = inbox.Record("event_one", []byte("stable"))
	if e != nil || fresh {
		t.Fatal("duplicate", fresh, e)
	}
	if _, e = inbox.Record("event_one", []byte("different")); e == nil {
		t.Fatal("identity conflict ignored")
	}
	reopened, e := OpenInbox(path, 2)
	if e != nil {
		t.Fatal(e)
	}
	fresh, e = reopened.Record("event_one", []byte("stable"))
	if e != nil || fresh {
		t.Fatal("durable dedup lost")
	}
	if _, e = reopened.Record("event_two", []byte("two")); e != nil {
		t.Fatal(e)
	}
	if _, e = reopened.Record("event_three", []byte("three")); !errors.Is(e, ErrFull) {
		t.Fatal("unbounded inbox", e)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("insecure inbox")
	}
	if e = os.WriteFile(path, []byte("corrupt"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = OpenInbox(path, 2); e == nil {
		t.Fatal("corrupt journal reset")
	}
}
