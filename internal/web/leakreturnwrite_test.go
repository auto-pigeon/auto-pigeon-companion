package web

import (
	"bytes"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/fsshare"
)

// #60: the page asks for a build's return record while the delivery is
// rewriting it, and must read the old record or the new one, never part of one
// (on Windows CI it read part of one and answered 404).
func TestAReturnRecordBeingRewrittenIsAlwaysReadWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), leakReturnFile)
	old := bytes.Repeat([]byte("a"), 64<<10)
	replacement := bytes.Repeat([]byte("b"), 64<<10)
	if err := writeLeakReturnFile(path, old); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 400; i++ {
			next := old
			if i%2 == 0 {
				next = replacement
			}
			if err := writeLeakReturnFile(path, next); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for {
		raw, err := fsshare.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		if err != nil || (!bytes.Equal(raw, old) && !bytes.Equal(raw, replacement)) {
			t.Fatalf("read %d bytes of a record being rewritten (%v)", len(raw), err)
		}
		// Windows refuses the rename while a handle is open, so the reader
		// leaves the writer a gap.
		time.Sleep(100 * time.Microsecond)
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return
		default:
		}
	}
}
