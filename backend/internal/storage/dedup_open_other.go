//go:build !windows

package storage

import "os"

func openDedupCandidate(path string) (*os.File, error) { return os.Open(path) }
