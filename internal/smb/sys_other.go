//go:build !darwin && !linux && !windows

package smb

import (
	"os"
	"time"
)

func systemInfo(info os.FileInfo) (created, accessed, changed time.Time, id uint64) {
	return info.ModTime(), info.ModTime(), info.ModTime(), 0
}

// diskSpace has no answer here that holds for every system, so there is
// always room.
func diskSpace(string) (total, free uint64) { return 1 << 40, 1 << 39 }
