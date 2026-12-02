package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"

	"dikaricloud/backend/internal/pkg/streamblock"
)

// Verify each aligned block before handing its requested bytes to Windows.
func (s *streamCatalog) readBlocks(ctx context.Context, r record, off, length int64, emit func(int64, []byte) error) (bool, error) {
	end := off + length
	last := (end - 1) / streamblock.Size
	buf := make([]byte, streamblock.Size)
	first := off / streamblock.Size
	for block := first; block <= last; {
		count := min(last-block+1, int64(streamblock.MaxRequest), streamblock.PerPage-block%streamblock.PerPage)
		route := fmt.Sprintf("/nodes/%s/sync-blocks?revision=%s&start=%d&count=%d", url.PathEscape(r.ID), r.Hash, block, count)
		res, err := s.client.request(ctx, "GET", route, nil, "", 0)
		if err != nil {
			var api *apiError
			if block == first && errors.As(err, &api) && api.status == 404 {
				return false, nil
			}
			return true, err
		}
		err = func() error {
			defer res.Body.Close()
			wanted := min(r.Size-block*streamblock.Size, count*streamblock.Size) + count*sha256.Size
			if res.StatusCode != 200 || res.Header.Get("ETag") != strconv.Quote(r.Hash) || res.ContentLength != wanted {
				return errors.New("revisi atau ukuran blok berbeda")
			}
			if res.Header.Get("X-Dikaricloud-Indexing") != "1" {
				cloudProgress(ctx, max(int64(0), block*streamblock.Size-off), length)
			}
			for i := int64(0); i < count; i++ {
				start := (block + i) * streamblock.Size
				data := buf[:min(r.Size-start, int64(len(buf)))]
				var expected [sha256.Size]byte
				if _, err := io.ReadFull(res.Body, expected[:]); err != nil {
					return err
				}
				if _, err := io.ReadFull(res.Body, data); err != nil {
					return err
				}
				sum := sha256.Sum256(data)
				if !bytes.Equal(sum[:], expected[:]) {
					return errors.New("verifikasi SHA-256 blok gagal")
				}
				a, b := max(off, start), min(end, start+int64(len(data)))
				if err := emit(a, data[a-start:b-start]); err != nil {
					return err
				}
				cloudProgress(ctx, b-off, length)
			}
			return nil
		}()
		if err != nil {
			return true, err
		}
		block += count
	}
	return true, nil
}
