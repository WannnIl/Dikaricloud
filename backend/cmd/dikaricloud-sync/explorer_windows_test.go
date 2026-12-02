package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"
)

// Register first so a partially successful WinRT call is also cleaned up.
func TestExplorerStreamRegistration(t *testing.T) {
	if os.Getenv("DIKARI_TEST_CLOUD_FILES") != "1" {
		t.Skip("requires an interactive Windows user with Cloud Files enabled")
	}
	root := filepath.Join(t.TempDir(), "Dikaricloud")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := removeExplorerStreamRoot(root); err != nil {
			t.Error(err)
		}
	})
	if err := ensureExplorerStreamRoot(root); err != nil {
		t.Fatal(err)
	}
	if err := ensureExplorerStreamRoot(root); err != nil {
		t.Fatal(err)
	}
	// Verify the kernel registration too, including the opaque identity used by the worker.
	ptr, _ := windows.UTF16PtrFromString(root)
	buf := make([]byte, 32768)
	var length uint32
	query := windows.NewLazySystemDLL("cldapi.dll").NewProc("CfGetSyncRootInfoByPath")
	result, _, _ := query.Call(uintptr(unsafe.Pointer(ptr)), 1, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&length)))
	want := fmt.Sprintf("Dikaricloud:stream:v1:%x", sha256.Sum256([]byte(strings.ToUpper(filepath.Clean(root)))))
	if int32(result) < 0 || length > uint32(len(buf)) || !bytes.Contains(buf[:length], []byte(want)) {
		t.Fatalf("Cloud Files registration missing provider identity: HRESULT 0x%x, bytes %d", uint32(result), length)
	}
}
