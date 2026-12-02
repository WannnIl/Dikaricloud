package server

import (
	"net/http"
	"os"

	"dikaricloud/backend/internal/pkg/response"
)

// The installer supplies this binary under the service working directory.
func servePCClient(w http.ResponseWriter, r *http.Request) {
	file, err := os.Open("clients/dikaricloud-sync.exe")
	if err != nil {
		response.NotFound(w, "Klien Windows belum tersedia di server ini.")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		response.NotFound(w, "Klien Windows belum tersedia di server ini.")
		return
	}
	w.Header().Set("Content-Disposition", "attachment; filename=dikaricloud-sync.exe")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}
