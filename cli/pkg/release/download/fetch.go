package download

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

var client = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
	TLSHandshakeTimeout:   10 * time.Second,
	ResponseHeaderTimeout: 30 * time.Second,
	IdleConnTimeout:       90 * time.Second,
}}

type partial struct {
	Source [32]byte
	ETag   string
	Size   int64
}

func resumeOffset(path string, expected [32]byte) (partial, int64) {
	var p partial
	data, err := os.ReadFile(path + ".meta")
	if err != nil || json.Unmarshal(data, &p) != nil || p.Source != expected || !strongETag(p.ETag) {
		return partial{}, 0
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() >= p.Size {
		return partial{}, 0
	}
	return p, info.Size()
}

func strongETag(tag string) bool {
	return len(tag) >= 2 && strings.HasPrefix(tag, `"`) && strings.HasSuffix(tag, `"`)
}

// Fetch performs one attempt. The caller owns retries and the overall deadline.
// Incomplete files are never visible at the destination. Only resume the same
// URL and representation, even when a retry connects to a different CDN edge.
func Fetch(ctx context.Context, url, dest string, progress func(int64, int64)) error {
	return fetch(ctx, url, dest, progress, time.Minute)
}

func fetch(ctx context.Context, url, dest string, progress func(int64, int64), idle time.Duration) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept-Encoding", "identity")
	part := dest + ".part"
	source := sha256.Sum256([]byte(url))
	p, offset := resumeOffset(part, source)
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		req.Header.Set("If-Range", p.ETag)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	var file *os.File
	switch resp.StatusCode {
	case http.StatusOK:
		// A changed validator or a server ignoring Range returns a full body.
		offset = 0
		p = partial{source, resp.Header.Get("ETag"), resp.ContentLength}
		if err := os.Remove(part); err != nil && !os.IsNotExist(err) {
			return err
		}
		meta, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if err := writeMetadata(part+".meta", meta); err != nil {
			return err
		}
		file, err = os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
	case http.StatusPartialContent:
		want := fmt.Sprintf("bytes %d-%d/%d", offset, p.Size-1, p.Size)
		if offset == 0 || resp.Header.Get("Content-Range") != want || resp.Header.Get("ETag") != p.ETag ||
			(resp.ContentLength >= 0 && resp.ContentLength != p.Size-offset) {
			os.Remove(part + ".meta")
			return errors.New("invalid resume response, retry from the beginning")
		}
		file, err = os.OpenFile(part, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return err
		}
	default:
		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
			os.Remove(part + ".meta")
		}
		return fmt.Errorf("download: %s", resp.Status)
	}

	// A response that keeps delivering data can take arbitrarily long.
	timer := time.AfterFunc(idle, func() { cancel(fmt.Errorf("no download progress for %s", idle)) })
	defer timer.Stop()
	written, err := io.Copy(file, &progressReader{resp.Body, timer, idle, offset, p.Size, progress})
	timer.Stop()
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err != nil {
		return err
	}
	if p.Size >= 0 && offset+written != p.Size {
		return fmt.Errorf("expected %d bytes, received %d", p.Size, offset+written)
	}
	if err := os.Rename(part, dest); err != nil {
		return err
	}
	os.Remove(part + ".meta")
	return nil
}

type progressReader struct {
	io.Reader
	timer           *time.Timer
	idle            time.Duration
	received, total int64
	progress        func(int64, int64)
}

func (r *progressReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if n > 0 {
		r.timer.Reset(r.idle)
		r.received += int64(n)
		if r.progress != nil {
			r.progress(r.received, r.total)
		}
	}
	return n, err
}
