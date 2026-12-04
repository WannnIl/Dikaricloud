//go:build !windows

package storage

import "os"

func openMovableFile(path string) (*os.File, error) { return os.Open(path) }
