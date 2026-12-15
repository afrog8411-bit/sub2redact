package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/privacy"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPrivacyPreview(t *testing.T) {
	rules := filepath.Join(t.TempDir(), "rules.json")
	require.NoError(t, os.WriteFile(rules, []byte(`[{"user_id":17,"words":["Nebula"],"rules":[{"prefix":"zzx_"}]}]`), 0600))
	engine, err := privacy.NewConfiguredEngine(nil, rules)
	require.NoError(t, err)
	key := service.APIKey{ID: 5, UserID: 17, Status: service.StatusActive}
	mode := "standard"
	calls := 0
	preview := PrivacyPreview(engine, func(_ context.Context, id int64) (*service.APIKey, error) {
		require.Equal(t, int64(5), id)
		return &key, nil
	}, func(_ context.Context, uid, id int64) (string, int64, error) {
		calls++
		require.Equal(t, int64(17), uid)
		require.Equal(t, int64(5), id)
		return mode, 2, nil
	})
	run := func(uid int64, input string, status int) previewResult {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		if uid > 0 {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: uid})
		}
		raw, err := json.Marshal(gin.H{"key_id": 5, "text": input})
		require.NoError(t, err)
		c.Request = httptest.NewRequest("POST", "/api/v1/privacy/preview", strings.NewReader(string(raw)))
		preview(c)
		require.Equal(t, status, w.Code, w.Body.String())
		var result struct{ Data previewResult }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		if status != 200 || result.Data.Action != "checked" {
			require.NotContains(t, w.Body.String(), input)
		}
		return result.Data
	}
	run(0, "private input", 401)
	run(18, "private input", 404)
	run(17, strings.Repeat("字", 1366), 400)
	key.Status = "disabled"
	run(17, "private input", 404)
	key.Status = service.StatusActive
	expired := time.Now().Add(-time.Minute)
	key.ExpiresAt = &expired
	run(17, "private input", 404)
	key.ExpiresAt = nil
	key.Quota, key.QuotaUsed = 1, 1
	run(17, "private input", 404)
	key.Quota = 0
	require.Zero(t, calls)
	input := strings.Repeat("字", 1365) + "!"
	require.Equal(t, previewResult{Action: "checked", Text: input}, run(17, input, 200))
	require.Equal(t, previewResult{Action: "blocked"}, run(17, "zzx_1234abcd", 200))
	masked := run(17, "Nebula", 200)
	require.Equal(t, "masked", masked.Action)
	require.Equal(t, 1, masked.Items)
	require.Contains(t, masked.Text, "{{TERM_")
	mode = "enhanced"
	run(17, "private input", 503)
	require.Equal(t, 4, calls)
}
