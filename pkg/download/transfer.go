package download

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (m *Manager) install(ctx context.Context, s snapshot) error {
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return err
	}
	stage := filepath.Join(m.dir, s.staging())
	if err := os.Mkdir(stage, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if info, err := os.Lstat(stage); err != nil || !info.IsDir() {
		return errors.New("invalid partial download folder")
	}
	if err := m.stage(ctx, s, stage); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := m.checkDestination(s.id()); err != nil {
		return err
	}
	// The scanner ignores dot directories. Publish the verified tree in one step.
	return os.Rename(stage, filepath.Join(m.dir, s.id()))
}

func (m *Manager) stage(ctx context.Context, s snapshot, stage string) error {
	root, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer root.Close()

	for _, f := range s.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := m.fetch(ctx, root, f, s.fileURL(m.baseURL, f.path)); err != nil {
			return fmt.Errorf("%s: %w", f.path, err)
		}
	}
	return nil
}

func (s snapshot) fileURL(baseURL, name string) string {
	// Chatterbox ships its Perth watermark separately from the HF snapshot.
	// Pin the same revision as wingman-engine and verify it like every shard.
	if s.repo == "ResembleAI/chatterbox-turbo" && name == "perth_net_250000.pth.tar" {
		return "https://raw.githubusercontent.com/resemble-ai/Perth/ff1c8ac55a976971245cdd53c18d6131ca00d993/src/perth/perth_net/pretrained/implicit/" + name
	}
	return baseURL + "/" + s.repo + "/resolve/" + s.revision + "/" + name
}

func (m *Manager) fetch(ctx context.Context, root *os.Root, f file, target string) (err error) {
	name := filepath.FromSlash(f.name)
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	if info, err := root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return errors.New("invalid partial file")
	}
	out, err := root.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()

	// Include previously downloaded bytes in the digest. Check cancellation
	// during this pass too, since a single shard can be tens of gigabytes.
	digest := sha256.New()
	offset, err := io.Copy(digest, contextReader{ctx, out})
	if err != nil {
		return err
	}
	if offset < f.size {
		if err := m.transfer(ctx, target, out, digest, offset, f.size); err != nil {
			return err
		}
	}
	if offset > f.size || !strings.EqualFold(fmt.Sprintf("%x", digest.Sum(nil)), f.sha) {
		if err := out.Truncate(0); err != nil {
			return err
		}
		return errors.New("SHA-256 mismatch. Retry to download this file again")
	}
	return nil
}

func (m *Manager) transfer(ctx context.Context, target string, out *os.File, digest hash.Hash, offset, size int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusPartialContent:
		want := fmt.Sprintf("bytes %d-%d/%d", offset, size-1, size)
		if resp.Header.Get("Content-Range") != want || (resp.ContentLength >= 0 && resp.ContentLength != size-offset) {
			return errors.New("unexpected download range")
		}
	case http.StatusOK:
		if resp.ContentLength >= 0 && resp.ContentLength != size {
			return errors.New("unexpected download size")
		}
		if offset > 0 {
			// The host ignored the range. Never append a full response.
			if err := out.Truncate(0); err != nil {
				return err
			}
			if _, err := out.Seek(0, io.SeekStart); err != nil {
				return err
			}
			offset = 0
			digest.Reset()
		}
	default:
		return fmt.Errorf("%s returned %s", req.URL.Hostname(), resp.Status)
	}
	n, err := io.Copy(io.MultiWriter(out, digest), io.LimitReader(resp.Body, size-offset))
	if err != nil {
		return err
	}
	if n != size-offset {
		return io.ErrUnexpectedEOF
	}
	return nil
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
