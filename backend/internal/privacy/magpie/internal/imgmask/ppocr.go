// Adapted from github.com/yetone/magpie/internal/imgmask and internal/pii.
// Copyright (c) 2026 yetone. MIT license, see ../../LICENSE.

package imgmask

import (
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie/internal/ppocr"
)

func ppDir() string { return os.Getenv("SUB2REDACT_PPOCR_DIR") }

// Pin the same PP-OCRv6 small weights and dictionary as Magpie v0.1.6578.
// Verify the actual bytes passed to New, independently of the availability probe.
var ppManifest = [...]struct {
	name   string
	size   int64
	digest string
}{
	{"det.onnx", 9880512, "d73e0058b7a8086bbd57f3d10b8bcd4ff95363f67e06e2762b5e814fe9c9410e"},
	{"rec.onnx", 21159378, "5435fd747c9e0efe15a96d0b378d5bd157e9492ed8fd80edf08f30d02fa24634"},
	{"rec.yml", 150579, "ab078671bb49f06228eadccd34f1bb501e157f7a047095ffb943ba81512c77d1"},
}

func ppFiles(ctx context.Context, dir string) (bs [3][]byte, err error) {
	for i, m := range ppManifest {
		if err := ctx.Err(); err != nil {
			return bs, err
		}
		path := filepath.Join(dir, m.name)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() != m.size {
			return bs, fmt.Errorf("PP-OCRv6: missing or invalid %s", m.name)
		}
		f, err := os.Open(path)
		if err != nil {
			return bs, err
		}
		buf := make([]byte, m.size+1)
		n, err := io.ReadFull(f, buf)
		f.Close()
		if err != io.ErrUnexpectedEOF || int64(n) != m.size || fmt.Sprintf("%x", sha256.Sum256(buf[:n])) != m.digest {
			return bs, fmt.Errorf("PP-OCRv6: invalid %s", m.name)
		}
		bs[i] = buf[:n]
	}
	return bs, ctx.Err()
}

const ppIdle = 5 * time.Minute

// Serialize cold loads, allowing waiting requests to cancel. Reads share
// the immutable reader and use the gateway's existing admission pool.
type ppCache struct {
	gate chan struct{}
	dir  string
	r    *ppocr.Reader
	idle *time.Timer
}

var pp = ppCache{gate: make(chan struct{}, 1)}

func (c *ppCache) load(ctx context.Context, dir string, idle time.Duration) (*ppocr.Reader, error) {
	select {
	case c.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-c.gate }()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.r == nil || c.dir != dir {
		bs, err := ppFiles(ctx, dir)
		if err != nil {
			return nil, err
		}
		r, err := ppocr.New(bs[0], bs[1], bs[2])
		if err != nil {
			return nil, fmt.Errorf("loading PP-OCRv6: %w", err)
		}
		c.r, c.dir = r, dir
	}
	if c.idle != nil {
		c.idle.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(idle, func() {
		c.gate <- struct{}{}
		if c.idle == timer {
			c.r, c.idle, c.dir = nil, nil, ""
		}
		<-c.gate
	})
	c.idle = timer
	return c.r, ctx.Err()
}

func ppRead(ctx context.Context, dir string, img *image.RGBA) ([]Line, error) {
	r, err := pp.load(ctx, dir, ppIdle)
	if err != nil {
		return nil, err
	}
	got, err := r.Read(ctx, img)
	if err != nil {
		return nil, err
	}
	lines := make([]Line, 0, len(got))
	for _, l := range got {
		line := make(Line, len(l))
		for i, w := range l {
			line[i] = Word{Text: w.Text, Box: w.Box, Space: w.Space, Edges: w.Edges}
		}
		lines = append(lines, line)
	}
	return lines, ctx.Err()
}
