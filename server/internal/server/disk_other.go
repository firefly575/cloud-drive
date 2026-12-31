//go:build !windows

package server

import "syscall"

func diskUsageOS(path string) (total, used, free uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, 0, err
	}
	total = st.Blocks * uint64(st.Bsize)
	free = st.Bavail * uint64(st.Bsize)
	return total, total - st.Bfree*uint64(st.Bsize), free, nil
}
