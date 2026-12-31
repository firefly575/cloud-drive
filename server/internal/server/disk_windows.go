//go:build windows

package server

import "golang.org/x/sys/windows"

func diskUsageOS(path string) (total, used, free uint64, err error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, 0, err
	}
	var freeBytesAvailable, totalBytes, totalFreeBytes uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeBytesAvailable, &totalBytes, &totalFreeBytes); err != nil {
		return 0, 0, 0, err
	}
	return totalBytes, totalBytes - totalFreeBytes, freeBytesAvailable, nil
}
