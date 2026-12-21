//go:build windows

package job

import (
	"os"
	"testing"
)

// checkOwnedByTheUser: Windows has no numeric owner to compare; the file's
// access rules are the operating system's.
func checkOwnedByTheUser(t *testing.T, path string, info os.FileInfo) { t.Helper() }
