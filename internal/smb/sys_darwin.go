package smb

import (
	"os"
	"syscall"
	"time"
)

// systemInfo is what the system knows of a file beyond what os.FileInfo has:
// when it was made, read and changed, and the number it has on its disk.
func systemInfo(info os.FileInfo) (created, accessed, changed time.Time, id uint64) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return info.ModTime(), info.ModTime(), info.ModTime(), 0
	}
	at := func(t syscall.Timespec) time.Time { return time.Unix(t.Sec, t.Nsec) }
	return at(st.Birthtimespec), at(st.Atimespec), at(st.Ctimespec), st.Ino
}
