package shares

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

func (s *Service) SetUploadStagingReservation(reserve func(context.Context, string, int64) (int64, func(), error)) {
	s.reserveStaging = reserve
}

func (s *Service) reserveSharedUpload(ctx context.Context, ownerID string, maximum int64) (int64, func(), error) {
	if s.reserveStaging != nil {
		return s.reserveStaging(ctx, ownerID, maximum)
	}
	available, err := s.nodesSvc.AvailableUploadBytes(ctx, ownerID)
	if maximum >= 0 {
		available = min(available, maximum)
	}
	return available, func() {}, err
}

// Refresh the deadline while a multipart body makes progress.
type sharedUploadBody struct {
	io.ReadCloser
	response *http.ResponseController
}

func (b sharedUploadBody) Read(p []byte) (int, error) {
	if err := b.response.SetReadDeadline(time.Now().Add(time.Minute)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return 0, err
	}
	return b.ReadCloser.Read(p)
}
