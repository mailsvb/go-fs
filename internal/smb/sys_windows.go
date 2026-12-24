package smb

import (
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// systemInfo is what Windows knows of a file beyond what os.FileInfo has. The
// number it has on its disk would take opening it, so it is left out.
func systemInfo(info os.FileInfo) (created, accessed, changed time.Time, id uint64) {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return info.ModTime(), info.ModTime(), info.ModTime(), 0
	}
	at := func(t syscall.Filetime) time.Time { return time.Unix(0, t.Nanoseconds()) }
	return at(data.CreationTime), at(data.LastAccessTime), info.ModTime(), 0
}

// diskSpace is the size of the disk a folder is on and what is free of it, in
// bytes.
func diskSpace(folder string) (total, free uint64) {
	name, err := windows.UTF16PtrFromString(folder)
	if err != nil {
		return 0, 0
	}
	if err := windows.GetDiskFreeSpaceEx(name, &free, &total, nil); err != nil {
		return 0, 0
	}
	return total, free
}
