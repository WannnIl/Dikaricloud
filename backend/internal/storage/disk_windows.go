//go:build windows

package storage

import (
	"syscall"
	"unsafe"
)

type DiskUsage struct {
	TotalBytes uint64 `json:"totalBytes"`
	FreeBytes  uint64 `json:"freeBytes"`
	UsedBytes  uint64 `json:"usedBytes"`
}

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	getDiskFreeSpaceExW = kernel32.NewProc("GetDiskFreeSpaceExW")
)

func GetDiskUsage(path string) (DiskUsage, error) {
	ptr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return DiskUsage{}, err
	}
	var freeBytesAvailable, totalBytes, totalFreeBytes uint64
	r1, _, callErr := getDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&freeBytesAvailable)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFreeBytes)),
	)
	if r1 == 0 {
		return DiskUsage{}, callErr
	}
	var used uint64
	if totalBytes >= freeBytesAvailable {
		used = totalBytes - freeBytesAvailable
	}
	return DiskUsage{
		TotalBytes: totalBytes,
		FreeBytes:  freeBytesAvailable,
		UsedBytes:  used,
	}, nil
}
