//go:build linux

package storage

import "syscall"

type DiskUsage struct {
	TotalBytes uint64 `json:"totalBytes"`
	FreeBytes  uint64 `json:"freeBytes"`
	UsedBytes  uint64 `json:"usedBytes"`
}

func GetDiskUsage(path string) (DiskUsage, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return DiskUsage{}, err
	}
	var unit uint64
	if st.Frsize > 0 {
		unit = uint64(st.Frsize)
	} else if st.Bsize > 0 {
		unit = uint64(st.Bsize)
	}
	total := uint64(st.Blocks) * unit
	free := uint64(st.Bavail) * unit
	var used uint64
	if total >= free {
		used = total - free
	}
	return DiskUsage{
		TotalBytes: total,
		FreeBytes:  free,
		UsedBytes:  used,
	}, nil
}
