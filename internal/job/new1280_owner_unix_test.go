//go:build !windows

package job

import (
	"os"
	"syscall"
	"testing"
)

// checkOwnedByTheUser: a published file belongs to the user running the
// Companion, not to whoever owned the directory it was read from.
func checkOwnedByTheUser(t *testing.T, path string, info os.FileInfo) {
	t.Helper()
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != os.Getuid() {
		t.Errorf("%s is owned by uid %d, not the user running the Companion (%d)", path, stat.Uid, os.Getuid())
	}
}
