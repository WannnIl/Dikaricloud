package response

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

type PaginationMeta struct {
	Page       int `json:"page"`
	PageSize   int `json:"pageSize"`
	TotalItems int `json:"totalItems"`
	TotalPages int `json:"totalPages"`
}

type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

type envelope struct {
	Data any `json:"data"`
	Meta any `json:"meta,omitempty"`
}

type errorEnvelope struct {
	Error ErrorBody `json:"error"`
}

func JSON(w http.ResponseWriter, status int, data any) {
	writeJSON(w, status, envelope{Data: data})
}

func JSONWithMeta(w http.ResponseWriter, status int, data any, meta any) {
	writeJSON(w, status, envelope{Data: data, Meta: meta})
}

func Error(w http.ResponseWriter, status int, code, message string, details any) {
	writeJSON(w, status, errorEnvelope{
		Error: ErrorBody{
			Code:    code,
			Message: message,
			Details: details,
		},
	})
}

func BadRequest(w http.ResponseWriter, code, message string) {
	if code == "" {
		code = "BAD_REQUEST"
	}
	Error(w, http.StatusBadRequest, code, message, nil)
}

func ValidationError(w http.ResponseWriter, message string, details any) {
	Error(w, http.StatusUnprocessableEntity, "VALIDATION_ERROR", message, details)
}

func Unauthorized(w http.ResponseWriter, message string) {
	if message == "" {
		message = "Autentikasi diperlukan."
	}
	Error(w, http.StatusUnauthorized, "UNAUTHORIZED", message, nil)
}

func Forbidden(w http.ResponseWriter, code, message string) {
	if code == "" {
		code = "FORBIDDEN"
	}
	if message == "" {
		message = "Anda tidak memiliki akses ke resource ini."
	}
	Error(w, http.StatusForbidden, code, message, nil)
}

func NotFound(w http.ResponseWriter, message string) {
	if message == "" {
		message = "Data tidak ditemukan."
	}
	Error(w, http.StatusNotFound, "NOT_FOUND", message, nil)
}

func Conflict(w http.ResponseWriter, code, message string) {
	if code == "" {
		code = "CONFLICT"
	}
	Error(w, http.StatusConflict, code, message, nil)
}

func QuotaExceeded(w http.ResponseWriter, message string) {
	if message == "" {
		message = "Kuota penyimpanan Anda tidak mencukupi."
	}
	Error(w, http.StatusInsufficientStorage, "QUOTA_EXCEEDED", message, nil)
}

func TooManyRequests(w http.ResponseWriter, retryAfterSec int, message string) {
	if retryAfterSec > 0 {
		w.Header().Set("Retry-After", fmt.Sprintf("%d", retryAfterSec))
	}
	if message == "" {
		message = "Terlalu banyak percobaan. Silakan tunggu beberapa saat."
	}
	Error(w, http.StatusTooManyRequests, "RATE_LIMITED", message, nil)
}

func InternalError(w http.ResponseWriter) {
	Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Terjadi kesalahan internal pada server.", nil)
}

func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = 1 << 20 // 1 MiB default JSON body limit
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	defer r.Body.Close()

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return fmt.Errorf("ukuran payload JSON melebihi batas (%d bytes)", maxBytes)
		}
		if errors.Is(err, io.EOF) {
			return errors.New("body request JSON tidak boleh kosong")
		}
		return fmt.Errorf("format JSON tidak valid: %w", err)
	}
	// Ensure no trailing garbage JSON objects
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("body request hanya boleh berisi satu objek JSON")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
