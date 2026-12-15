//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestContentModerationPrivacyCheck(t *testing.T) {
	var logOutput bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logOutput, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	for _, tc := range []struct {
		name, mode, action string
		fail, block        bool
	}{
		{"pre-block", ContentModerationModePreBlock, ContentModerationActionBlock, false, true},
		{"observe", ContentModerationModeObserve, ContentModerationActionAllow, false, false},
		{"pre-block error", ContentModerationModePreBlock, ContentModerationActionError, true, false},
		{"observe error", ContentModerationModeObserve, ContentModerationActionError, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var auditCalls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload moderationAPIRequest
				if json.NewDecoder(r.Body).Decode(&payload) == nil && payload.Input == "private-sample-prompt" {
					auditCalls.Add(1)
				}
				if tc.fail {
					http.Error(w, "private-sample-error sk-client-testvalue", http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(moderationAPIResponse{
					Model: "private-sample-output",
					Results: []moderationAPIResult{{
						CategoryScores: map[string]float64{"hate": 0.9, "private-sample-category": 1},
					}},
				})
			}))
			t.Cleanup(server.Close)
			cfg := defaultContentModerationConfig()
			cfg.Enabled, cfg.RecordNonHits, cfg.PreHashCheckEnabled = true, true, true
			cfg.Mode, cfg.BaseURL, cfg.APIKeys = tc.mode, server.URL, []string{"sk-local-audit"}
			svc, repo := newContentModerationModelFilterTestService(t, cfg)
			ctx := WithPrivacyProtection(context.Background())
			input := ContentModerationCheckInput{
				UserID: 3, APIKeyID: 5, APIKeyName: "private-sample-key-name",
				Protocol: ContentModerationProtocolOpenAIChat,
				Body:     []byte(`{"messages":[{"role":"user","content":"private-sample-prompt"}]}`),
			}
			decision, err := svc.Check(ctx, input)
			require.NoError(t, err)
			require.Equal(t, tc.block, decision.Blocked)
			require.Equal(t, !tc.block, decision.Allowed)
			log := requireContentModerationLogCount(t, repo, 1)[0]
			require.EqualValues(t, 1, auditCalls.Load())
			require.Equal(t, tc.action, log.Action)
			require.Equal(t, !tc.fail, log.Flagged)
			require.Equal(t, input.APIKeyID, *log.APIKeyID)
			raw, err := json.Marshal(log)
			require.NoError(t, err)
			require.NotContains(t, string(raw), "private-sample")
			require.NotContains(t, string(raw), "sk-client")
			require.Empty(t, log.InputExcerpt)
			if tc.fail {
				status := svc.apiKeyStatuses(cfg.APIKeys)[0]
				require.Equal(t, "error", status.Status)
				require.Equal(t, http.StatusBadRequest, status.LastHTTPStatus)
				require.NotContains(t, status.LastError, "private-sample")
				require.NotContains(t, status.LastError, "sk-client")
				return
			}
			require.Equal(t, 1, log.ViolationCount)
			require.Equal(t, 0.9, log.CategoryScores["hate"])
			cache := svc.hashCache.(*contentModerationTestHashCache)
			hash := (ContentModerationInput{Text: "private-sample-prompt"}).Hash()
			require.Equal(t, []string{hash}, cache.snapshotRecorded())
			decision, err = svc.Check(ctx, input)
			require.NoError(t, err)
			require.True(t, decision.Blocked)
			require.Equal(t, ContentModerationActionHashBlock, decision.Action)
			require.Empty(t, decision.InputHash)
			require.NotContains(t, decision.Message, hash)
			hashLog := requireContentModerationLogCount(t, repo, 2)[1]
			require.Empty(t, hashLog.InputExcerpt)
			require.EqualValues(t, 1, auditCalls.Load())
		})
	}
	require.Contains(t, logOutput.String(), "content_moderation.hash_block")
	require.NotContains(t, logOutput.String(), (ContentModerationInput{Text: "private-sample-prompt"}).Hash())
}

func TestContentModerationPrivacyKeyword(t *testing.T) {
	var eventLog bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&eventLog, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	cfg := defaultContentModerationModelFilterTestConfig()
	cfg.BlockedKeywords = []string{"private-sample-keyword"}
	svc, repo := newContentModerationModelFilterTestService(t, cfg)
	decision, err := svc.Check(WithPrivacyProtection(context.Background()), ContentModerationCheckInput{
		UserID: 3, Protocol: ContentModerationProtocolOpenAIChat,
		Body: []byte(`{"messages":[{"role":"user","content":"contains private-sample-keyword"}]}`),
	})
	require.NoError(t, err)
	require.True(t, decision.Blocked)
	require.Equal(t, ContentModerationActionKeywordBlock, decision.Action)
	log := requireContentModerationLogCount(t, repo, 1)[0]
	require.Equal(t, 1, log.ViolationCount)
	require.Empty(t, log.InputExcerpt)
	require.Empty(t, log.MatchedKeyword)
	require.NotContains(t, eventLog.String(), "private-sample")
}

func TestContentModerationPrivacyPostUpstream(t *testing.T) {
	cfg := defaultContentModerationConfig()
	svc, repo := newContentModerationModelFilterTestService(t, cfg)
	ctx := WithPrivacyProtection(context.Background())
	svc.RecordCyberPolicyEvent(ctx, CyberPolicyRecordInput{
		UserID: 8, APIKeyID: 9, APIKeyName: "private-sample-key",
		UpstreamMessage: "private-sample-message", UpstreamBody: "private-sample-output",
		UpstreamInTok: 23, UpstreamOutTok: 17,
	})
	svc.RecordImageSafetyEvent(ctx, ImageSafetyRecordInput{
		UserID: 8, APIKeyID: 9, APIKeyName: "private-sample-key",
		Prompt: "private-sample-input", UpstreamMessage: "private-sample-error",
		UpstreamCode: "private-sample-code", UpstreamRequestID: "private-sample-header",
	})
	logs := repo.snapshotLogs()
	require.Len(t, logs, 2)
	require.Equal(t, ContentModerationActionCyberPolicy, logs[0].Action)
	require.Equal(t, 1, logs[0].ViolationCount)
	require.Equal(t, ContentModerationActionImageSafety, logs[1].Action)
	require.Equal(t, ContentModerationModeRiskControlLogOnly, logs[1].Mode)
	require.Zero(t, logs[1].ViolationCount)
	raw, err := json.Marshal(logs)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private-sample")
	require.NotContains(t, buildCyberPolicyNoticeEmailBody("site", &logs[0]), "private-sample")
}
