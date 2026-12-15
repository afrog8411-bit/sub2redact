package httputil

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func TestReadRequestBodyWithLimitsStopsAtOverflow(t *testing.T) {
	const limit = 1536 // hits a chunk boundary
	payload := bytes.Repeat([]byte{'x'}, limit*4)
	for _, tc := range []struct {
		name         string
		encoding     string
		declared     int64
		raw, decoded int64
		wantRead     int
	}{
		{"declared", "gzip", limit + 1, limit, 2 * limit, 0},
		{"chunked", "", -1, limit, 2 * limit, limit + 1},
		{"underreported", "identity", 1, 2 * limit, limit, limit + 1},
		{"compressed input", "gzip", -1, limit, 2 * limit, limit + 1},
		{"zero", "", -1, 0, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const prior = 37
			budget := NewBodyMemoryBudget(prior + limit + 1)
			ctx, release := WithRequestBodyMemoryBudget(context.Background(), budget)
			defer release()
			require.NoError(t, ReserveRequestBodyMemory(ctx, prior))
			req := newRequestWithBody(t, payload, tc.encoding).WithContext(ctx)
			reader := bytes.NewReader(payload)
			req.Body = io.NopCloser(reader)
			req.ContentLength = tc.declared
			got, err := ReadRequestBodyWithLimits(req, tc.raw, tc.decoded)
			var tooLarge *http.MaxBytesError
			require.ErrorAs(t, err, &tooLarge)
			require.Equal(t, min(tc.raw, tc.decoded), tooLarge.Limit)
			require.Nil(t, got)
			require.Equal(t, tc.wantRead, len(payload)-reader.Len())
			require.EqualValues(t, prior, requestBodyBudgetUsed(budget))
		})
	}
}

func TestReadRequestBodyWithLimitsDecodedBoundaryAndOwnership(t *testing.T) {
	payload := bytes.Repeat([]byte{'x'}, 2048)
	var compressed bytes.Buffer
	// Each gzip member fits by itself. Their combined output must also fit.
	for range 2 {
		w := gzip.NewWriter(&compressed)
		_, err := w.Write(payload)
		require.NoError(t, err)
		require.NoError(t, w.Close())
	}
	raw := compressed.Bytes()
	rawLimit, decodedLimit := int64(len(raw)), int64(2*len(payload))
	for _, preread := range []bool{false, true} {
		for _, tc := range []struct {
			raw, decoded int64
			wantLimit    int64
		}{
			{rawLimit - 1, decodedLimit, rawLimit - 1},
			{rawLimit, decodedLimit - 1, decodedLimit - 1},
			{rawLimit, decodedLimit, 0},
		} {
			budget := NewBodyMemoryBudget(32 << 10)
			ctx, release := WithRequestBodyMemoryBudget(context.Background(), budget)
			req := newRequestWithBody(t, raw, "x-gzip").WithContext(ctx)
			if preread {
				require.NoError(t, ReserveRequestBodyMemory(ctx, rawLimit))
				req.Body = NewPrereadBody(raw)
				_, err := io.Copy(io.Discard, req.Body)
				require.NoError(t, err)
			}
			prior := requestBodyBudgetUsed(budget)
			got, err := ReadRequestBodyWithLimits(req, tc.raw, tc.decoded)
			if tc.wantLimit != 0 {
				var tooLarge *http.MaxBytesError
				require.ErrorAs(t, err, &tooLarge)
				require.Equal(t, tc.wantLimit, tooLarge.Limit)
				require.Nil(t, got)
				require.Equal(t, "x-gzip", req.Header.Get("Content-Encoding"))
				require.Equal(t, rawLimit, req.ContentLength)
			} else {
				require.NoError(t, err)
				require.Equal(t, bytes.Repeat(payload, 2), got)
				require.Empty(t, req.Header.Get("Content-Encoding"))
				require.Equal(t, decodedLimit, req.ContentLength)
			}
			require.Equal(t, prior+int64(cap(got)), requestBodyBudgetUsed(budget))
			release()
			require.Zero(t, requestBodyBudgetUsed(budget))
		}
	}
}

func TestReadRequestBodyWithLimitsPrereadIdentity(t *testing.T) {
	payload := []byte(samplePayload)
	size := int64(len(payload))
	req := newRequestWithBody(t, payload, "identity")
	req.ContentLength = -1
	req.Body = NewPrereadBody(payload)
	_, err := io.Copy(io.Discard, req.Body)
	require.NoError(t, err)
	got, err := ReadRequestBodyWithLimits(req, size, size-1)
	var tooLarge *http.MaxBytesError
	require.ErrorAs(t, err, &tooLarge)
	require.Equal(t, size-1, tooLarge.Limit)
	require.Nil(t, got)
	got, err = ReadRequestBodyWithLimits(req, size, size)
	require.NoError(t, err)
	require.Same(t, &payload[0], &got[0])
}

func TestReadRequestBodyWithLimitsRejectsAmbiguousEncoding(t *testing.T) {
	for _, encodings := range [][]string{{"identity", "gzip"}, {"gzip, gzip"}} {
		req := newRequestWithBody(t, []byte(samplePayload), "")
		req.Header["Content-Encoding"] = encodings
		got, err := ReadRequestBodyWithLimits(req, 1024, 1024)
		require.Error(t, err)
		require.Nil(t, got)
		require.Equal(t, RequestBodyReadErrorUnsupportedContentEncoding, DescribeRequestBodyReadFailure(req, err).Kind)
		rest, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.Equal(t, samplePayload, string(rest))
	}
}

func TestReadRequestBodyWithLimitsOversizedZstdFrame(t *testing.T) {
	// A single-segment frame whose declared decoded size exceeds the window.
	// The decoder rejects its header before returning any output.
	frame := []byte{0x28, 0xb5, 0x2f, 0xfd, 0xa0, 1, 0, 0x80, 0}
	var header zstd.Header
	require.NoError(t, header.Decode(frame))
	require.EqualValues(t, maxRequestZstdWindowSize+1, header.FrameContentSize)
	budget := NewBodyMemoryBudget(maxRequestZstdWindowSize + 4096)
	ctx, release := WithRequestBodyMemoryBudget(context.Background(), budget)
	defer release()
	req := newRequestWithBody(t, frame, "zstd").WithContext(ctx)
	got, err := ReadRequestBodyWithLimits(req, 1024, 1024)
	var tooLarge *http.MaxBytesError
	require.ErrorAs(t, err, &tooLarge)
	require.EqualValues(t, 1024, tooLarge.Limit)
	require.Nil(t, got)
	require.Zero(t, requestBodyBudgetUsed(budget))
}
