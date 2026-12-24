package smb

import (
	"os"
	"syscall"
	"time"
)

// systemInfo is what the system knows of a file beyond what os.FileInfo has:
// when it was read and changed, and the number it has on its disk. When it was
// made is not among it, so that is when its content last changed.
func systemInfo(info os.FileInfo) (created, accessed, changed time.Time, id uint64) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return info.ModTime(), info.ModTime(), info.ModTime(), 0
	}
	return info.ModTime(), time.Unix(st.Atim.Unix()), time.Unix(st.Ctim.Unix()), st.Ino
}
