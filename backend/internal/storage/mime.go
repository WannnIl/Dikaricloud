package storage

import (
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

var extMimeOverrides = map[string]string{
	".md":       "text/markdown",
	".markdown": "text/markdown",
	".txt":      "text/plain",
	".log":      "text/plain",
	".csv":      "text/csv",
	".tsv":      "text/tab-separated-values",
	".json":     "application/json",
	".yaml":     "application/yaml",
	".yml":      "application/yaml",
	".toml":     "application/toml",
	".ini":      "text/plain",
	".conf":     "text/plain",
	".env":      "text/plain",
	".sql":      "text/plain",
	".go":       "text/plain",
	".py":       "text/plain",
	".rs":       "text/plain",
	".java":     "text/plain",
	".c":        "text/plain",
	".cpp":      "text/plain",
	".h":        "text/plain",
	".sh":       "text/plain",
	".ps1":      "text/plain",
	".ts":       "text/plain",
	".tsx":      "text/plain",
	".jsx":      "text/plain",
	".js":       "text/javascript",
	".mjs":      "text/javascript",
	".css":      "text/css",
	".html":     "text/html",
	".htm":      "text/html",
	".svg":      "image/svg+xml",
	".xml":      "application/xml",
	".pdf":      "application/pdf",
	".mp4":      "video/mp4",
	".m4v":      "video/mp4",
	".webm":     "video/webm",
	".mkv":      "video/x-matroska",
	".mov":      "video/quicktime",
	".mp3":      "audio/mpeg",
	".wav":      "audio/wav",
	".ogg":      "audio/ogg",
	".flac":     "audio/flac",
	".m4a":      "audio/mp4",
	".aac":      "audio/aac",
	".webp":     "image/webp",
	".avif":     "image/avif",
	".png":      "image/png",
	".jpg":      "image/jpeg",
	".jpeg":     "image/jpeg",
	".gif":      "image/gif",
	".zip":      "application/zip",
}

// DangerousActiveExtensions must NEVER be rendered inline with their native Content-Type
// because browsers execute embedded scripts (Stored XSS).
var dangerousActiveExts = map[string]bool{
	".html":  true,
	".htm":   true,
	".xhtml": true,
	".shtml": true,
	".mhtml": true,
	".svg":   true,
	".svgz":  true,
	".xml":   true,
	".xsl":   true,
	".js":    true,
	".mjs":   true,
	".cjs":   true,
	".wasm":  true,
	".swf":   true,
}

func DetectMimeAndExt(diskPath, fileName string) (mimeType, ext string) {
	f, err := os.Open(diskPath)
	if err != nil {
		return DetectOpenFileMime(nil, fileName)
	}
	defer f.Close()
	return DetectOpenFileMime(f, fileName)
}

func DetectOpenFileMime(f *os.File, fileName string) (mimeType, ext string) {
	ext = strings.ToLower(filepath.Ext(fileName))
	var sniffed string
	if f != nil {
		var header [512]byte
		n, _ := f.ReadAt(header[:], 0)
		if n > 0 {
			sniffed = stripMimeParams(http.DetectContentType(header[:n]))
		}
	}

	// If sniffed detects HTML/XML/SVG disguised under a benign extension, record the real active type so stream blocks it!
	if sniffed == "text/html" || sniffed == "text/xml" || sniffed == "application/xml" {
		if ext == ".md" || ext == ".txt" || ext == ".csv" || ext == ".log" {
			return extMimeOverrides[ext], ext
		}
		return sniffed, ext
	}

	if override, ok := extMimeOverrides[ext]; ok {
		if sniffed == "" || sniffed == "application/octet-stream" || strings.HasPrefix(sniffed, "text/plain") {
			return override, ext
		}
		// Prefer specific video/audio/image overrides (e.g. .mkv, .mp4, .webp)
		if strings.HasPrefix(override, "video/") || strings.HasPrefix(override, "audio/") || strings.HasPrefix(override, "image/") {
			return override, ext
		}
	}

	if sniffed != "" && sniffed != "application/octet-stream" {
		return sniffed, ext
	}
	if byExt := stripMimeParams(mime.TypeByExtension(ext)); byExt != "" {
		return byExt, ext
	}
	return "application/octet-stream", ext
}

// IsSafeInlineStreamMime returns true ONLY for passive media & PDF safe for inline <video>, <audio>, <img>, or PDF viewer.
func IsSafeInlineStreamMime(mimeType, ext string) bool {
	ext = strings.ToLower(ext)
	if dangerousActiveExts[ext] {
		return false
	}
	mt := stripMimeParams(strings.ToLower(mimeType))
	switch mt {
	case "image/jpeg", "image/png", "image/webp", "image/gif", "image/avif", "image/bmp", "application/pdf":
		return true
	}
	if strings.HasPrefix(mt, "video/") || strings.HasPrefix(mt, "audio/") {
		return true
	}
	return false
}

// IsTextPreviewable returns true if the file can be read and served strictly as text/plain for code/markdown preview.
func IsTextPreviewable(mimeType, ext string) bool {
	ext = strings.ToLower(ext)
	if _, ok := extMimeOverrides[ext]; ok {
		mt := extMimeOverrides[ext]
		if strings.HasPrefix(mt, "text/") || mt == "application/json" || mt == "application/yaml" || mt == "application/toml" || mt == "application/xml" || mt == "image/svg+xml" {
			return true
		}
	}
	mt := stripMimeParams(strings.ToLower(mimeType))
	return strings.HasPrefix(mt, "text/") || mt == "application/json" || mt == "application/xml" || mt == "application/javascript"
}

func IsThumbnailSupported(mimeType, ext string, ffmpegEnabled bool) (kind string) {
	ext = strings.ToLower(ext)
	if dangerousActiveExts[ext] {
		return ""
	}
	mt := stripMimeParams(strings.ToLower(mimeType))
	switch mt {
	case "image/jpeg", "image/png", "image/webp", "image/gif", "image/bmp":
		return "image"
	}
	if ffmpegEnabled && strings.HasPrefix(mt, "video/") {
		return "video"
	}
	return ""
}

func stripMimeParams(m string) string {
	base, _, _ := strings.Cut(m, ";")
	return strings.TrimSpace(base)
}
