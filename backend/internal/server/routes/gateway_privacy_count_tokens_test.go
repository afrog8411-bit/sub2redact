//go:build unit

package routes

import (
	"context"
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

// Exercise the real router, billing gate, account selection and request
// serializer. Reject any attempt to reach a host outside the test server.
type countTokensLoopback struct {
	server *httptest.Server
}

func (u countTokensLoopback) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	if req.URL.Scheme+"://"+req.URL.Host != u.server.URL {
		return nil, fmt.Errorf("unexpected count_tokens destination")
	}
	return u.server.Client().Do(req)
}

func (u countTokensLoopback) DoWithTLS(req *http.Request, proxy string, id int64, n int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, n)
}

type countTokensBilling struct {
	attemptPolicyQuotaCache
	service.UsageLogRepository
	service.UsageBillingRepository
	checks, deductions, usage, charges atomic.Int32
}

// Record decisions under the existing protocol constraint, independently of
// usage billing. The recorder can split batches on its one-second tick.
type countTokensStats struct{}

func (countTokensStats) Match(value driver.Value) bool {
	data, ok := value.(string)
	if !ok || strings.Contains(data, "outlook.com") || strings.Contains(data, "[[SR:") || privacyMarker.MatchString(data) {
		return false
	}
	rows := gjson.Parse(data).Array()
	for _, row := range rows {
		user := row.Get("user_id").Int()
		if (user != 17 && user != 18) || row.Get("protocol").Str != "messages" || row.Get("checked").Int() <= 0 {
			return false
		}
	}
	return len(rows) > 0
}

func (b *countTokensBilling) GetUserBalance(_ context.Context, userID int64) (float64, error) {
	b.checks.Add(1)
	if userID == 17 {
		return 10, nil
	}
	return 0, nil
}

func (b *countTokensBilling) DeductUserBalance(context.Context, int64, float64) error {
	b.deductions.Add(1)
	return nil
}

func (b *countTokensBilling) Create(context.Context, *service.UsageLog) (bool, error) {
	b.usage.Add(1)
	return true, nil
}

func (b *countTokensBilling) Apply(context.Context, *service.UsageBillingCommand) (*service.UsageBillingApplyResult, error) {
	b.charges.Add(1)
	return &service.UsageBillingApplyResult{}, nil
}

func newPrivacyCountTokensRouter(t *testing.T, platform string, server *httptest.Server, billing *countTokensBilling) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Gateway.ChatPrivacyPilot = true
	cfg.Gateway.MaxBodySize = 1 << 20
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	group := allowlistGroup(platform, true, "claude-sonnet-4-5")
	group.ID, group.Status = attemptPolicyGroupID, service.StatusActive
	group.AllowMessagesDispatch = true
	account := newAttemptPolicyAccount(1, platform, 1, nil)
	account.Credentials["base_url"] = server.URL
	if platform == service.PlatformOpenAI {
		group.MessagesDispatchModelConfig.SonnetMappedModel = "gpt-4.1"
	}
	repo := &compositeDispatchAccountRepo{accounts: []service.Account{account}}
	cache := service.NewBillingCacheService(billing, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(cache.Stop)
	gateway := service.NewGatewayService(
		repo, &compositeDispatchGroupRepo{group: group}, billing, billing, nil, nil, nil, newAttemptPolicyStickyCache(),
		cfg, nil, nil, nil, nil, cache, nil, countTokensLoopback{server}, &service.DeferredService{},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	h := &handler.Handlers{
		Gateway:       handler.NewGatewayHandler(gateway, nil, nil, nil, nil, nil, cache, nil, nil, nil, nil, nil, nil, cfg, nil),
		OpenAIGateway: &handler.OpenAIGatewayHandler{},
		AsyncImage:    handler.NewAsyncImageHandler(nil, nil),
	}
	if platform == service.PlatformOpenAI {
		concurrency := service.NewConcurrencyService(&compositeDispatchConcurrencyCache{})
		bridge := service.NewOpenAIGatewayService(
			repo, billing, billing, nil, nil, nil, newAttemptPolicyStickyCache(), cfg, nil, concurrency,
			nil, nil, cache, countTokensLoopback{server}, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil,
		)
		h.OpenAIGateway = handler.NewOpenAIGatewayHandler(bridge, concurrency, cache, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
	}
	router := gin.New()
	RegisterGatewayRoutes(router, h, func(c *gin.Context) {
		var userID, keyID int64
		switch c.GetHeader("X-API-Key") {
		case "client-fixture":
			userID, keyID = 17, 11
		case "zero-balance":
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

func TestPrivacyCountTokensLoopback(t *testing.T) {
	for _, platform := range []string{service.PlatformAnthropic, service.PlatformOpenAI} {
		t.Run(platform, func(t *testing.T) { testPrivacyCountTokensProvider(t, platform) })
	}
}

func testPrivacyCountTokensProvider(t *testing.T, platform string) {
	const email = "fixture-count@outlook.com"
	const body = `{"model":"claude-sonnet-4-5","system":"` + email + `",
		"metadata":{"user_id":"external-user@outlook.com"},
		"messages":[{"role":"user","content":"` + email + `"},
		{"role":"assistant","content":[{"type":"tool_use","name":"find","id":"toolu_x","input":{"email":"` + email + `"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_x","content":"` + email + `"}]}],
		"tools":[{"name":"find","description":"` + email + `","input_schema":{"type":"object"}}]}`
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		data, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || strings.Contains(string(data), "outlook.com") || r.Header.Get("X-API-Key") == "client-fixture" {
			t.Error("unexpected count_tokens request or unmasked input")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		doc := gjson.ParseBytes(data)
		marker := doc.Get("system").Str
		fields := []string{"messages.0.content", "messages.1.content.0.input.email", "messages.2.content.0.content", "tools.0.description"}
		if platform == service.PlatformOpenAI {
			marker = doc.Get("input.0.content.0.text").Str
			fields = []string{"input.1.content.0.text", "input.3.output", "tools.0.description"}
			if r.URL.RequestURI() != "/v1/responses/input_tokens" || r.Header.Get("Authorization") != "Bearer test-key-openai" ||
				doc.Get("model").Str != "gpt-4.1" || doc.Get("input.0.role").Str != "developer" ||
				gjson.Get(doc.Get("input.2.arguments").Str, "email").Str != marker ||
				doc.Get("input.2.call_id").Str == "" || doc.Get("input.2.call_id").Str != doc.Get("input.3.call_id").Str {
				t.Error("unexpected OpenAI count_tokens bridge request")
			}
		} else if r.URL.RequestURI() != "/v1/messages/count_tokens?beta=true" || r.Header.Get("X-API-Key") != "test-key-anthropic" ||
			doc.Get("model").Str != "claude-sonnet-4-5" || doc.Get("messages.1.content.0.id").Str != "toolu_x" {
			t.Error("unexpected Anthropic count_tokens request")
		}
		if !exactEmailMarker.MatchString(marker) || doc.Get("max_tokens").Exists() || doc.Get("metadata").Exists() {
			t.Error("missing marker or unexpected protocol fields")
		}
		for _, field := range fields {
			if doc.Get(field).Str != marker {
				t.Errorf("unmasked or missing %s", field)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"input_tokens":73}`)
	}))
	defer server.Close()
	billing := &countTokensBilling{}
	router := newPrivacyCountTokensRouter(t, platform, server, billing)
	post := func(path, payload, key string, status int, code string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", key)
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		require.Equal(t, status, out.Code, "%s %s", path, out.Body.String())
		require.NotContains(t, out.Body.String(), email)
		if code != "" {
			require.Contains(t, out.Body.String(), code)
		} else if status == http.StatusOK {
			require.JSONEq(t, `{"input_tokens":73}`, out.Body.String())
		}
	}

	paths := []string{"/v1/messages/count_tokens", "/messages/count_tokens"}
	for _, path := range paths {
		post(path, body, "", 401, "")
		post(path, body, "client-fixture", 503, "privacy_unavailable")
	}
	require.Zero(t, requests.Load())
	require.Zero(t, billing.checks.Load())

	policies := expectPrivacyPolicies(t, len(paths)*4)
	policies.ExpectExec("INSERT INTO privacy_daily_stats").WithArgs(countTokensStats{}).WillReturnResult(sqlmock.NewResult(0, 2))
	for range paths {
		policies.ExpectQuery("SELECT COALESCE").WithArgs(int64(18), int64(12)).WillReturnRows(sqlmock.NewRows([]string{"mode", "version", "image_ocr"}).AddRow("standard", 0, false))
	}
	for _, path := range paths {
		post(path, `{"model":"allowed"}`, "client-fixture", 422, "privacy_unsupported")
		post(path+"?beta=true&extra=1", body, "client-fixture", 422, "privacy_unsupported")
		post(path, strings.Replace(body, email, "API_KEY=sk-"+strings.Repeat("xy7q29Qz", 5), 1), "client-fixture", 403, "privacy_blocked")
		post(path, strings.Replace(body, "claude-sonnet-4-5", "forbidden", 1), "client-fixture", 404, "")
	}
	require.Zero(t, requests.Load())
	require.Zero(t, billing.checks.Load())
	for _, path := range paths {
		// Supplied metadata cannot select the funded account or its policy.
		post(path, strings.Replace(body, "external-user@outlook.com", "17", 1), "zero-balance", 403, "billing_error")
	}
	require.Zero(t, requests.Load())
	require.EqualValues(t, 2, billing.checks.Load())

	for i, path := range paths {
		if i == 1 {
			path += "?beta=true"
		}
		post(path, body, "client-fixture", 200, "")
	}
	require.EqualValues(t, 2, requests.Load())
	require.EqualValues(t, 4, billing.checks.Load())
	require.Zero(t, billing.deductions.Load())
	require.Zero(t, billing.usage.Load())
	require.Zero(t, billing.charges.Load())
	require.Empty(t, billing.incrSnapshot())
}

func TestPrivacyCountTokensLocalEstimate(t *testing.T) {
	router := newGatewayWithPrivacy(allowlistGroup(service.PlatformGrok, true, "grok"), true)
	policies := expectPrivacyPolicies(t, 2)
	policies.ExpectExec("INSERT INTO privacy_daily_stats").WithArgs(countTokensStats{}).WillReturnResult(sqlmock.NewResult(0, 1))
	for _, path := range []string{"/v1/messages/count_tokens", "/messages/count_tokens"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"grok","messages":[{"role":"user","content":"probe@outlook.com"}]}`))
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		require.Equal(t, http.StatusOK, out.Code)
		require.Positive(t, gjson.GetBytes(out.Body.Bytes(), "input_tokens").Int())
	}
}
