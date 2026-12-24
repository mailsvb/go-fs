//go:build darwin || linux

package smb

import "golang.org/x/sys/unix"

// diskSpace is the size of the filesystem a folder is on and what is free of
// it, in bytes.
func diskSpace(folder string) (total, free uint64) {
	var st unix.Statfs_t
	if err := unix.Statfs(folder, &st); err != nil {
		return 0, 0
	}
	return st.Blocks * uint64(st.Bsize), st.Bavail * uint64(st.Bsize)
}
