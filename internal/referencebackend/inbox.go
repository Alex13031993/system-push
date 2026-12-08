package referencebackend

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
)

var ErrFull = errors.New("webhook inbox quota")

// EventInbox is the single-instance reference backend's bounded durable dedup store,
// not the Android system inbox and not an exactly-once side-effect mechanism.
type EventInbox struct {
	mu      sync.Mutex
	path    string
	entries map[string]string
	limit   int
}

func OpenInbox(path string, limit int) (*EventInbox, error) {
	if !filepath.IsAbs(path) || limit < 1 || limit > 4096 {
		return nil, errors.New("absolute private inbox path and bound1..4096 required")
	}
	dir := filepath.Dir(path)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	info, e := os.Stat(dir)
	if e != nil || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("private inbox directory required")
	}
	store := &EventInbox{path: path, limit: limit, entries: map[string]string{}}
	info, e = os.Lstat(path)
	if os.IsNotExist(e) {
		return store, nil
	}
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("private regular inbox file required")
	}
	if info.Size() > 1048576 {
		return nil, ErrFull
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	if json.Unmarshal(raw, &store.entries) != nil || len(store.entries) > limit {
		return nil, errors.New("invalid existing inbox; no reset")
	}
	return store, nil
}
func syncPath(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func (s *EventInbox) Record(id string, raw []byte) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(id) < 1 || len(id) > 128 || len(raw) > 65536 {
		return false, errors.New("event bound")
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	if old, ok := s.entries[id]; ok {
		if old != digest {
			return false, errors.New("event identity conflict")
		}
		if e := syncPath(s.path); e != nil {
			return false, e
		}
		return false, syncPath(filepath.Dir(s.path))
	}
	if len(s.entries) >= s.limit {
		return false, ErrFull
	}
	next := make(map[string]string, len(s.entries)+1)
	for k, v := range s.entries {
		next[k] = v
	}
	next[id] = digest
	body, _ := json.Marshal(next)
	if len(body) > 1048576 {
		return false, ErrFull
	}
	tmp, e := os.CreateTemp(filepath.Dir(s.path), ".event-inbox-")
	if e != nil {
		return false, e
	}
	defer os.Remove(tmp.Name())
	if _, e = tmp.Write(body); e == nil {
		e = tmp.Sync()
	}
	closeErr := tmp.Close()
	if e == nil {
		e = closeErr
	}
	if e != nil {
		return false, e
	}
	if e = os.Rename(tmp.Name(), s.path); e != nil {
		return false, e
	}
	s.entries = next
	if e = syncPath(filepath.Dir(s.path)); e != nil {
		return false, e
	}
	return true, nil
}
func boundedRead(in io.Reader, max int64) ([]byte, error) {
	raw, e := io.ReadAll(io.LimitReader(in, max+1))
	if e != nil || int64(len(raw)) > max {
		return nil, errors.New("body bound")
	}
	return raw, nil
}
