//go:build unit

package routes

import (
	"database/sql/driver"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Custom relay URLs select the local estimator before any request is built.
// Intercept the normal provider request at the HTTPUpstream boundary, verify
// its exact destination and send only a clone to the local fixture.
type inputTokensLoopback struct{ countTokensLoopback }

func (u inputTokensLoopback) Do(req *http.Request, proxy string, id int64, n int) (*http.Response, error) {
	if req.URL.String() != "https://api.openai.com/v1/responses/input_tokens" || proxy != "" {
		return nil, fmt.Errorf("unexpected input_tokens destination")
	}
	local := req.Clone(req.Context())
	local.URL.Scheme, local.URL.Host = "http", u.server.Listener.Addr().String()
	local.Host = local.URL.Host
	return u.countTokensLoopback.Do(local, proxy, id, n)
}

func (u inputTokensLoopback) DoWithTLS(req *http.Request, proxy string, id int64, n int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, n)
}

type inputTokensStats struct{}

func (inputTokensStats) Match(value driver.Value) bool {
	data, ok := value.(string)
	if !ok || strings.Contains(data, "outlook.com") || strings.Contains(data, "[[SR:") || privacyMarker.MatchString(data) {
		return false
	}
	rows := gjson.Parse(data).Array()
	for _, row := range rows {
		if row.Get("protocol").Str != "responses" || row.Get("checked").Int() <= 0 {
			return false
		}
	}
	return len(rows) > 0
}

func newPrivacyInputTokensRouter(t *testing.T, server *httptest.Server, billing *countTokensBilling, local bool) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Gateway.ChatPrivacyPilot = true
	cfg.Gateway.MaxBodySize = 1 << 20
	group := allowlistGroup(service.PlatformOpenAI, true, "gpt-4.1")
	group.ID, group.Status = attemptPolicyGroupID, service.StatusActive
	account := newAttemptPolicyAccount(1, service.PlatformOpenAI, 1, nil)
	if !local {
		delete(account.Credentials, "base_url")
	}
	repo := &compositeDispatchAccountRepo{accounts: []service.Account{account}}
	cache := service.NewBillingCacheService(billing, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(cache.Stop)
	concurrency := service.NewConcurrencyService(&compositeDispatchConcurrencyCache{})
	gateway := service.NewOpenAIGatewayService(
		repo, billing, billing, nil, nil, nil, newAttemptPolicyStickyCache(), cfg, nil, concurrency,
		nil, nil, cache, inputTokensLoopback{countTokensLoopback{server}}, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil,
	)
	h := &handler.Handlers{
		Gateway:       &handler.GatewayHandler{},
		OpenAIGateway: handler.NewOpenAIGatewayHandler(gateway, concurrency, cache, &service.APIKeyService{}, nil, nil, nil, nil, cfg),
		AsyncImage:    handler.NewAsyncImageHandler(nil, nil),
	}
	router := gin.New()
	RegisterGatewayRoutes(router, h, func(c *gin.Context) {
		var userID, keyID int64
		switch c.GetHeader("Authorization") {
		case "Bearer fixture":
			userID, keyID = 17, 11
		case "Bearer unfunded":
			userID, keyID = 18, 12
		default:
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{
			ID: keyID, UserID: userID, Group: group, GroupID: &group.ID,
			User: &service.User{ID: userID, Status: service.StatusActive},
		})
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID, Concurrency: 1})
		c.Next()
	}, nil, nil, nil, nil, nil, cfg)
	return router
}

func TestPrivacyInputTokensLoopback(t *testing.T) {
	for _, mode := range []string{"upstream", "upstream_404", "local"} {
		t.Run(mode, func(t *testing.T) { testPrivacyInputTokens(t, mode) })
	}
}

func testPrivacyInputTokens(t *testing.T, mode string) {
	const body = `{"model":"gpt-4.1","instructions":"probe@outlook.com",
		"input":[{"role":"developer","content":"probe@outlook.com"},
			{"role":"user","content":[{"type":"input_text","text":"probe@outlook.com"}]},
			{"type":"function_call","call_id":"call_x","name":"find","arguments":"{\"query\":\"probe\\u0040outlook.com\"}"},
			{"type":"function_call_output","call_id":"call_x","output":"probe@outlook.com"}],
		"tools":[{"type":"function","name":"find","description":"probe@outlook.com","parameters":{"type":"object"}}],
		"tool_choice":{"type":"function","name":"find"}}`
	const reply = `{"object":"response.input_tokens","input_tokens":61}`
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		data, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || r.URL.RequestURI() != "/v1/responses/input_tokens" ||
			r.Header.Get("Authorization") != "Bearer test-key-openai" || strings.Contains(string(data), "outlook.com") {
			t.Error("incorrect input_tokens provider request or exposed input")
		}
		doc := gjson.ParseBytes(data)
		marker := doc.Get("instructions").Str
		if !exactEmailMarker.MatchString(marker) || doc.Get("model").Str != "gpt-4.1" || len(doc.Map()) != 5 ||
			doc.Get("input.2.call_id").Str != "call_x" || doc.Get("input.3.call_id").Str != "call_x" ||
			gjson.Get(doc.Get("input.2.arguments").Str, "query").Str != marker || doc.Get("tool_choice.name").Str != "find" {
			t.Error("incorrect field selection, tool linkage, or masking")
		}
		for _, field := range []string{"input.0.content", "input.1.content.0.text", "input.3.output", "tools.0.description"} {
			if doc.Get(field).Str != marker {
				t.Errorf("unmasked or missing %s", field)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if mode == "upstream_404" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"message":"input_tokens unsupported"}}`)
			return
		}
		_, _ = io.WriteString(w, reply)
	}))
	defer server.Close()
	billing := &countTokensBilling{}
	router := newPrivacyInputTokensRouter(t, server, billing, mode == "local")
	post := func(path, payload, key string, status int, code string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+key)
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		require.Equal(t, status, out.Code, "%s %s", path, out.Body.String())
		require.NotContains(t, out.Body.String(), "outlook.com")
		if code != "" {
			require.Contains(t, out.Body.String(), code)
		} else if status == http.StatusOK {
			if mode != "upstream" {
				doc := gjson.ParseBytes(out.Body.Bytes())
				require.Equal(t, "response.input_tokens", doc.Get("object").Str)
				require.Greater(t, doc.Get("input_tokens").Int(), int64(1))
			} else {
				require.JSONEq(t, reply, out.Body.String())
			}
		}
	}
	paths := []string{"/v1/responses/input_tokens", "/responses/input_tokens", "/backend-api/codex/responses/input_tokens"}
	for _, path := range paths {
		post(path, body, "invalid", 401, "")
		post(path, body, "fixture", 503, "privacy_unavailable")
		post(strings.TrimSuffix(path, "input_tokens")+"compact", body, "fixture", 422, "privacy_unsupported")
		post(path+"/extra", body, "fixture", 422, "privacy_unsupported")
	}
	require.Zero(t, requests.Load())
	require.Zero(t, billing.checks.Load())
	policies := expectPrivacyPolicies(t, len(paths)*4)
	policies.ExpectExec("INSERT INTO privacy_daily_stats").WithArgs(inputTokensStats{}).WillReturnResult(sqlmock.NewResult(0, 2))
	for range paths {
		policies.ExpectQuery("SELECT COALESCE").WithArgs(int64(18), int64(12)).WillReturnRows(sqlmock.NewRows([]string{"mode", "version", "image_ocr"}).AddRow("standard", 0, false))
	}
	for _, path := range paths {
		post(path, `{"model":"gpt-4.1","input":"hello","previous_response_id":"resp_x"}`, "fixture", 422, "privacy_unsupported")
		post(path, strings.Replace(body, "probe@outlook.com", "API_KEY=sk-"+strings.Repeat("xy7q29Qz", 5), 1), "fixture", 403, "privacy_blocked")
		post(path, strings.Replace(body, "gpt-4.1", "forbidden", 1), "fixture", 404, "")
	}
	require.Zero(t, requests.Load())
	require.Zero(t, billing.checks.Load())
	for _, path := range paths {
		post(path, body, "unfunded", 403, "billing_error")
	}
	require.Zero(t, requests.Load())
	require.EqualValues(t, len(paths), billing.checks.Load())
	for _, path := range paths {
		post(path, body, "fixture", 200, "")
	}
	if mode == "local" {
		require.Zero(t, requests.Load())
	} else {
		require.EqualValues(t, len(paths), requests.Load())
	}
	require.EqualValues(t, len(paths)*2, billing.checks.Load())
	require.Zero(t, billing.deductions.Load())
	require.Zero(t, billing.usage.Load())
	require.Zero(t, billing.charges.Load())
	require.Empty(t, billing.incrSnapshot())
}

func TestPrivacyInputTokensUnsupportedPlatform(t *testing.T) {
	// An Anthropic group must never get a billable generation when the
	// native Responses counting endpoint is unavailable for the group.
	r := newGatewayWithPrivacy(allowlistGroup(service.PlatformAnthropic, true, "gpt-4.1"), true)
	policies := expectPrivacyPolicies(t, 3)
	policies.ExpectExec("INSERT INTO privacy_daily_stats").WithArgs(inputTokensStats{}).WillReturnResult(sqlmock.NewResult(0, 1))
	for _, path := range []string{"/v1/responses/input_tokens", "/responses/input_tokens", "/backend-api/codex/responses/input_tokens"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"gpt-4.1","input":"probe@outlook.com"}`))
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		r.ServeHTTP(out, req)
		require.Equal(t, http.StatusNotFound, out.Code, path)
		require.Contains(t, out.Body.String(), "input_tokens is not supported")
	}
}
