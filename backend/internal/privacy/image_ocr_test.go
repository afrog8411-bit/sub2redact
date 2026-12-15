package privacy

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func ocrFixture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 12, 12))))
	return b.Bytes()
}

func TestImageOCRConcurrency(t *testing.T) {
	raw := ocrFixture(t)
	ctx, cancel := context.WithCancel(WithImageOCR(t.Context()))
	defer cancel()
	e := NewEngine(nil)
	started := make(chan struct{}, 10)
	result := make(chan error, 10)
	for i := 0; i < 10; i++ {
		p, err := e.newScanner(ctx, "chat", 0, 1, int64(i+1), "standard", 1)
		require.NoError(t, err)
		p.ocr.run = func(ctx context.Context, _ string, _ []byte, _ func(string) ([]magpie.ImageSpan, error)) ([]byte, string, error) {
			started <- struct{}{}
			<-ctx.Done()
			return nil, "", ctx.Err()
		}
		go func() { _, _, err := p.protectImage(raw, "image/png"); result <- err }()
	}
	for i := 0; i < 10; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("missing image reader")
		}
	}
	p, err := e.newScanner(ctx, "chat", 0, 1, 12, "standard", 1)
	require.NoError(t, err)
	_, _, err = p.protectImage(raw, "image/png")
	require.ErrorIs(t, err, ErrOCRBusy)
	_, err = e.PrepareContext(ctx, "chat", []byte(`{"model":"m","messages":[{"role":"user","content":"hello"}]}`), 1, 12)
	require.NoError(t, err)
	cancel()
	for i := 0; i < 10; i++ {
		require.ErrorIs(t, <-result, ErrUnavailable)
	}
	require.Empty(t, ocrRunning)
	require.Zero(t, ocrPixels.Load())
}

func TestImageOCRScopeAndMemo(t *testing.T) {
	raw := ocrFixture(t)
	b64 := base64.StdEncoding.EncodeToString(raw)
	e := NewEngine(nil)
	const mail = "private@outlook.com"
	var first string
	for _, id := range []int64{10, 11} {
		p, err := e.newScanner(WithImageOCR(t.Context()), "chat", 100, 1, id, "standard", 1)
		require.NoError(t, err)
		calls := 0
		var tag string
		p.ocr.run = func(_ context.Context, media string, b []byte, scan func(string) ([]magpie.ImageSpan, error)) ([]byte, string, error) {
			calls++
			spans, err := scan("联系 " + mail)
			require.NoError(t, err)
			require.Len(t, spans, 1)
			tag = spans[0].Tag
			require.Equal(t, mail, ("联系 " + mail)[spans[0].Start:spans[0].End])
			return b, media, nil
		}
		part := fmt.Sprintf(`{"type":"image_url","image_url":{"url":"data:image/png;base64,%s"}}`, b64)
		err = p.native("chat", []byte(`{"model":"m","messages":[{"role":"user","content":[`+part+","+part+`]}]}`))
		require.NoError(t, err)
		require.Equal(t, 1, calls)
		require.Equal(t, mail, p.x.Restore(tag))
		require.NotEqual(t, first, tag)
		if first != "" {
			require.Equal(t, first, p.x.Restore(first))
		}
		first = tag
		p.x.Close()
	}
}

func TestImageOCRIntegrationShapes(t *testing.T) {
	raw := ocrFixture(t)
	b64 := base64.StdEncoding.EncodeToString(raw)
	e := NewEngine(nil)
	ctx := WithImageOCR(t.Context())
	for _, tc := range []struct{ protocol, body, path string }{
		{"messages", `{"model":"m","max_tokens":8,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"%s"}}]}]}`, "messages.0.content.0.source.data"},
		{"gemini", `{"contents":[{"parts":[{"inlineData":{"mimeType":"image/png","data":"%s"}}]}]}`, "contents.0.parts.0.inlineData.data"},
		{"responses", `{"model":"m","input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,%s"}]}]}`, "input.0.content.0.image_url"},
	} {
		p, err := e.newScanner(ctx, tc.protocol, 100, 1, 2, "standard", 1)
		require.NoError(t, err)
		replacement := append(append([]byte{}, raw...), 1)
		p.ocr.run = func(context.Context, string, []byte, func(string) ([]magpie.ImageSpan, error)) ([]byte, string, error) {
			return replacement, "image/png", nil
		}
		require.NoError(t, p.native(tc.protocol, []byte(fmt.Sprintf(tc.body, b64))))
		require.True(t, strings.HasSuffix(gjson.GetBytes(p.x.Body, tc.path).String(), base64.StdEncoding.EncodeToString(replacement)))
	}
	p, err := e.newScanner(ctx, "image_edit", 100, 1, 2, "standard", 1)
	require.NoError(t, err)
	_, err = p.imageSpans("API_KEY=sk-" + strings.Repeat("Sample12", 5))
	require.ErrorIs(t, err, ErrBlocked)
	_, _, _, err = e.PrepareImageContext(ctx, []byte(`{"prompt":"test","image":"https://example.org/a.png"}`), "application/json", "image_edit", 1, 2, "standard", 1)
	require.ErrorIs(t, err, ErrImageUnread)
}
