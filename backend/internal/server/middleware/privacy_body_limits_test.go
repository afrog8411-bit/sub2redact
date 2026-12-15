package middleware

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/privacy"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func privacyWireBody(t *testing.T, encoding string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	var encoder io.WriteCloser
	switch encoding {
	case "chunked":
		return payload
	case "gzip":
		encoder = gzip.NewWriter(&buf)
	case "deflate":
		encoder = zlib.NewWriter(&buf)
	case "zstd":
		var err error
		encoder, err = zstd.NewWriter(&buf, zstd.WithEncoderConcurrency(1))
		require.NoError(t, err)
	default:
		t.Fatalf("unknown encoding %s", encoding)
	}
	_, err := encoder.Write(payload)
	require.NoError(t, err)
	require.NoError(t, encoder.Close())
	return buf.Bytes()
}

func TestPrivacyBoundedRequestBody(t *testing.T) {
	const path = "/v1/chat/completions"
	oversized := bytes.Repeat([]byte{'x'}, 2*privacy.MaxChatBytes)
	for _, encoding := range []string{"chunked", "gzip", "deflate", "zstd"} {
		t.Run(encoding, func(t *testing.T) {
			// Enough for the permitted bytes and the overflow probe, but not
			// for buffering the rest of the body or copying it on failure.
			budget := int64(privacy.MaxChatBytes + 64<<10)
			if encoding == "zstd" {
				budget += 8 << 20 // The decoder window has a separate reservation.
			}
			router := gin.New()
			calls := 0
			router.POST(path, PrivacyResponse(), RequestBodyLimit(8<<20, httputil.NewBodyMemoryBudget(budget)), PrivacyRequest(), func(c *gin.Context) {
				calls++
				require.Empty(t, c.GetHeader("Content-Encoding"))
				require.Empty(t, c.Request.TransferEncoding)
				c.Status(http.StatusNoContent)
			})
			post := func(payload []byte, status int) int {
				wire := privacyWireBody(t, encoding, payload)
				reader := bytes.NewReader(wire)
				req := httptest.NewRequest(http.MethodPost, path, reader)
				req.Header.Set("Content-Type", "application/json")
				if encoding == "chunked" {
					req.ContentLength = -1
					req.TransferEncoding = []string{"chunked"}
				} else {
					req.Header.Set("Content-Encoding", encoding)
				}
				res := httptest.NewRecorder()
				router.ServeHTTP(res, req)
				require.Equal(t, status, res.Code, res.Body.String())
				return len(wire) - reader.Len()
			}
			n := post(oversized, http.StatusRequestEntityTooLarge)
			require.Zero(t, calls)
			if encoding == "chunked" {
				require.Equal(t, privacy.MaxChatBytes+1, n)
			}
			// A valid request using the same budget still reaches the relay.
			post([]byte(`{"model":"fixture","messages":[{"role":"user","content":"hello"}]}`), http.StatusNoContent)
			require.Equal(t, 1, calls)
		})
	}
}

func TestPrivacyRejectsRepeatedContentEncoding(t *testing.T) {
	const path = "/v1/messages"
	router := gin.New()
	router.POST(path, PrivacyResponse(), PrivacyRequest(), func(*gin.Context) {
		t.Fatal("ambiguous encoding reached upstream")
	})
	for _, encodings := range [][]string{{"gzip", "gzip"}, {"identity, gzip"}} {
		reader := bytes.NewReader([]byte(`{"model":"fixture","messages":[]}`))
		req := httptest.NewRequest(http.MethodPost, path, reader)
		req.Header.Set("Content-Type", "application/json")
		req.Header["Content-Encoding"] = encodings
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		require.Contains(t, []int{http.StatusBadRequest, http.StatusUnprocessableEntity}, res.Code)
		require.Equal(t, reader.Size(), int64(reader.Len()))
	}
}
