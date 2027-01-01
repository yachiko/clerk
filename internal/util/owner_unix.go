//go:build !windows

package util

import (
	"os"
	"syscall"
)

// ownedByCurrentUser reports whether the file belongs to the user clerk runs as.
func ownedByCurrentUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid()
}
