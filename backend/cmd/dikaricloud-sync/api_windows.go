package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"time"
)

type client struct {
	base, token    string
	http           *http.Client
	completionHTTP *http.Client
	pendingUploads map[string]pendingUpload
	manifestMu     sync.Mutex
	manifest       manifestSnapshot
}

type uploadCondition struct {
	ExpectedPath   string `json:"expectedPath"`
	SHA256         string `json:"sha256"`
	ExpectedNodeID string `json:"expectedNodeId,omitempty"`
	ExpectedSHA256 string `json:"expectedSha256,omitempty"`
}

type pendingUpload struct {
	condition uploadCondition
	id        string
	started   time.Time
}

type manifestSnapshot struct {
	folder, token, rootPath, revision string
	items                             map[string]node
}
type node struct {
	ID, RelPath, Type, SHA256 string
	SizeBytes                 int64
}
type apiError struct {
	status int
	code   string
}

func (e *apiError) Error() string { return fmt.Sprintf("HTTP %d (%s)", e.status, e.code) }
func newClient(address string) (*client, error) {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("alamat server tidak valid")
	}
	local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return nil, errors.New("gunakan HTTPS atau HTTP pada loopback lokal")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 45 * time.Second
	completion := tr.Clone()
	// Completion rereads the entire staged file before it can send headers.
	completion.ResponseHeaderTimeout = 0
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client{
		base:           strings.TrimRight(u.String(), "/"),
		http:           &http.Client{Transport: tr, CheckRedirect: noRedirect},
		completionHTTP: &http.Client{Transport: completion, CheckRedirect: noRedirect},
		pendingUploads: make(map[string]pendingUpload),
	}, nil
}
func (c *client) request(ctx context.Context, method, route string, body io.Reader, contentType string, length int64) (*http.Response, error) {
	return c.requestUsing(ctx, c.http, method, route, body, contentType, length)
}
func (c *client) requestUsing(ctx context.Context, transport *http.Client, method, route string, body io.Reader, contentType string, length int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api/v1"+route, body)
	if err != nil {
		return nil, err
	}
	if length >= 0 {
		req.ContentLength = length
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("User-Agent", "Dikaricloud Sync PC/1 (Windows)")
	req.Header.Set("X-Requested-With", "DikaricloudSync")
	req.Header.Set("X-Dikaricloud-Client", "sync-desktop")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := transport.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		defer res.Body.Close()
		var env struct{ Error struct{ Code string } }
		_ = json.NewDecoder(io.LimitReader(res.Body, 8192)).Decode(&env)
		return nil, &apiError{res.StatusCode, env.Error.Code}
	}
	return res, nil
}
func (c *client) json(ctx context.Context, method, route string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return c.jsonUsing(ctx, c.http, method, route, in, out)
}
func (c *client) jsonUsing(ctx context.Context, transport *http.Client, method, route string, in, out any) error {
	var b []byte
	var err error
	if in != nil {
		b, err = json.Marshal(in)
		if err != nil {
			return err
		}
	}
	res, err := c.requestUsing(ctx, transport, method, route, bytes.NewReader(b), "application/json", int64(len(b)))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		_, err = io.Copy(io.Discard, res.Body)
		return err
	}
	env := struct{ Data json.RawMessage }{}
	if err = json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&env); err != nil {
		return err
	}
	return json.Unmarshal(env.Data, out)
}
func (c *client) inventory(ctx context.Context, folder string) (map[string]node, string, error) {
	c.manifestMu.Lock()
	defer c.manifestMu.Unlock()

	var knownRevision string
	if c.manifest.folder == folder && c.manifest.token == c.token {
		knownRevision = c.manifest.revision
	}
	files := map[string]node{}
	var cursor, rootPath, revision string
	for {
		q := url.Values{"limit": {"500"}}
		if folder != "" {
			q.Set("folderId", folder)
		}
		if cursor != "" {
			q.Set("after", cursor)
		} else if knownRevision != "" {
			q.Set("knownRevision", knownRevision)
		}
		var page struct {
			Items                          []node
			RootPath, NextCursor, Revision string
			Unchanged                      bool
		}
		if err := c.json(ctx, "GET", "/nodes/sync-manifest?"+q.Encode(), nil, &page); err != nil {
			return nil, "", err
		}
		if page.Items == nil || (cursor != "" && (page.RootPath != rootPath || page.Revision != revision)) {
			return nil, "", errors.New("manifest folder tidak konsisten")
		}
		if page.Unchanged {
			if cursor != "" || knownRevision == "" || page.Revision != knownRevision ||
				page.RootPath != c.manifest.rootPath || page.NextCursor != "" || len(page.Items) != 0 {
				return nil, "", errors.New("konfirmasi revisi manifest tidak valid")
			}
			return maps.Clone(c.manifest.items), c.manifest.rootPath, nil
		}
		rootPath, revision = page.RootPath, page.Revision
		for _, n := range page.Items {
			rel := n.RelPath
			if rootPath != "" {
				var ok bool
				rel, ok = strings.CutPrefix(n.RelPath, rootPath+"/")
				if !ok {
					return nil, "", errors.New("item di luar folder sinkronisasi")
				}
			}
			if n.ID == "" || strings.ContainsAny(n.ID, "/?#\\") || n.ID == "." || n.ID == ".." || (n.Type != "FILE" && n.Type != "FOLDER") || n.SizeBytes < 0 {
				return nil, "", errors.New("metadata Drive tidak valid")
			}
			if _, dup := files[rel]; dup {
				return nil, "", fmt.Errorf("jalur duplikat %q", rel)
			}
			files[rel] = n
		}
		if page.NextCursor == "" {
			c.manifest = manifestSnapshot{}
			if revision != "" {
				// Keep a separate copy because both sync modes edit their working map.
				c.manifest = manifestSnapshot{
					folder: folder, token: c.token, rootPath: rootPath, revision: revision,
					items: maps.Clone(files),
				}
			}
			return files, rootPath, nil
		}
		if page.NextCursor <= cursor {
			return nil, "", errors.New("kursor manifest tidak valid")
		}
		cursor = page.NextCursor
	}
}
func validHash(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size && s == strings.ToLower(s)
}
func (c *client) upload(ctx context.Context, f *os.File, size int64, hash, fullPath, parent string, prior node) (node, error) {
	check := uploadCondition{ExpectedPath: fullPath, SHA256: hash, ExpectedNodeID: prior.ID, ExpectedSHA256: prior.SHA256}
	if pending, ok := c.pendingUploads[fullPath]; ok {
		if pending.condition == check {
			return c.finishUpload(ctx, pending, size)
		}
		delete(c.pendingUploads, fullPath)
		c.cancelUpload("/uploads/" + url.PathEscape(pending.id))
	}
	var session struct {
		UploadID    string
		ChunkSize   int64
		TotalChunks int
	}
	in := map[string]any{"fileName": path.Base(fullPath), "parentId": parent, "totalSize": size, "chunkSize": 4 << 20, "resume": false}
	if prior.ID != "" {
		in["replacement"] = check
	}
	err := c.json(ctx, "POST", "/uploads/init", in, &session)
	var api *apiError
	if prior.ID != "" && errors.As(err, &api) && api.status == 400 && api.code == "INVALID_JSON" {
		// Older servers validate the condition at completion only.
		delete(in, "replacement")
		err = c.json(ctx, "POST", "/uploads/init", in, &session)
	}
	if err != nil {
		return node{}, err
	}
	route := "/uploads/" + url.PathEscape(session.UploadID)
	finalizing := false
	defer func() {
		if !finalizing && session.UploadID != "" {
			c.cancelUpload(route)
		}
	}()
	if session.ChunkSize <= 0 || session.ChunkSize > 64<<20 || session.UploadID == "" || int64(session.TotalChunks) != (size+session.ChunkSize-1)/session.ChunkSize {
		return node{}, errors.New("ukuran sesi unggah tidak valid")
	}
	for i := 0; i < session.TotalChunks; i++ {
		off := int64(i) * session.ChunkSize
		n := min(session.ChunkSize, size-off)
		chunkCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		res, err := c.request(chunkCtx, "PUT", fmt.Sprintf("%s/chunks/%d?ack=compact", route, i), io.NewSectionReader(f, off, n), "application/octet-stream", n)
		if err == nil {
			_, err = io.Copy(io.Discard, res.Body)
			res.Body.Close()
		}
		cancel()
		if err != nil {
			return node{}, err
		}
	}
	finalizing = true
	pending := pendingUpload{condition: check, id: session.UploadID, started: time.Now()}
	if len(c.pendingUploads) >= 256 {
		var oldest pendingUpload
		for _, attempt := range c.pendingUploads {
			if oldest.started.IsZero() || attempt.started.Before(oldest.started) {
				oldest = attempt
			}
		}
		delete(c.pendingUploads, oldest.condition.ExpectedPath)
		c.cancelUpload("/uploads/" + url.PathEscape(oldest.id))
	}
	c.pendingUploads[fullPath] = pending
	return c.finishUpload(ctx, pending, size)
}

func (c *client) cancelUpload(route string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = c.json(ctx, "DELETE", route, nil, nil)
}

func (c *client) finishUpload(ctx context.Context, pending pendingUpload, size int64) (node, error) {
	route := "/uploads/" + url.PathEscape(pending.id)
	// Allow slower disks time to hash large files while keeping a bounded wait.
	const baseWait, maxWait = 2 * time.Minute, 6 * time.Hour
	extraSeconds := min(size>>20, int64((maxWait-baseWait)/time.Second))
	wait := baseWait + time.Duration(extraSeconds)*time.Second
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	var result node
	err := c.jsonUsing(ctx, c.completionHTTP, "POST", route+"/sync-complete", pending.condition, &result)
	fullPath := pending.condition.ExpectedPath
	if err != nil {
		var problem *apiError
		if errors.As(err, &problem) && problem.status < 500 && problem.status != http.StatusRequestTimeout && problem.status != http.StatusTooManyRequests {
			delete(c.pendingUploads, fullPath)
			if problem.status != http.StatusUnauthorized && problem.status != http.StatusNotFound {
				c.cancelUpload(route)
			}
		}
		return node{}, err
	}
	delete(c.pendingUploads, fullPath)
	if result.SHA256 != pending.condition.SHA256 || result.RelPath != fullPath || result.ID == "" {
		return node{}, errors.New("isi atau lokasi unggahan berubah; pindai ulang")
	}
	return result, nil
}
