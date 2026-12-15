package routes

import (
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/privstats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
)

func expectPrivacyPolicies(t *testing.T, count int) sqlmock.Sqlmock {
	t.Helper()
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	m.MatchExpectationsInOrder(false)
	m.ExpectExec("DELETE FROM privacy_daily_stats").WillReturnResult(sqlmock.NewResult(0, 0))
	for range count {
		m.ExpectQuery("SELECT COALESCE").WithArgs(int64(17), int64(11)).WillReturnRows(sqlmock.NewRows([]string{"mode", "version", "image_ocr"}).AddRow("standard", 0, false))
	}
	stop := privstats.Start(db)
	t.Cleanup(func() { stop(); require.NoError(t, m.ExpectationsWereMet()); db.Close() })
	return m
}
func TestPrivacyPolicyStoreUnavailable(t *testing.T) {
	r := newGatewayWithPrivacy(allowlistGroup(service.PlatformOpenAI, true, "allowed"), true)
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"forbidden","input":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	r.ServeHTTP(out, req)
	require.Equal(t, 503, out.Code)
	require.Contains(t, out.Body.String(), "privacy_unavailable")
}
func TestPrivacyRouteOrder(t *testing.T) {
	expectPrivacyPolicies(t, 6)
	router := newGatewayWithPrivacy(allowlistGroup(service.PlatformOpenAI, true, "only-allowed"), true)
	for _, path := range []string{"/v1/chat/completions", "/chat/completions"} {
		for _, item := range []struct {
			msg  string
			code int
		}{{`{"model":"forbidden","messages":[{"role":"user","content":"probe@outlook.com"}]}`, 404}, {`{"model":"forbidden","messages":[],"tools":[]}`, 422}, {`{"model":"forbidden","messages":[{"role":"user","content":"API_KEY=sk-` + strings.Repeat("xy"+"7q29Qz", 5) + `"}]}`, 403}} {
			req := httptest.NewRequest("POST", path, strings.NewReader(item.msg))
			req.Header.Set("Content-Type", "application/json")
			out := httptest.NewRecorder()
			router.ServeHTTP(out, req)
			require.Equal(t, item.code, out.Code, "%s %s", path, out.Body.String())
			require.NotContains(t, out.Body.String(), "probe@outlook.com")
		}
	}
}
func TestPrivacyRejectsOtherGatewayProtocols(t *testing.T) {
	expectPrivacyPolicies(t, 5)
	router := newGatewayWithPrivacy(allowlistGroup(service.PlatformOpenAI, true, "only-allowed"), true)
	for _, path := range []string{"/v1/messages", "/v1/messages/count_tokens", "/messages/count_tokens", "/responses", "/backend-api/codex/responses", "/v1beta/models/text:unsupported", "/antigravity/v1/messages"} {
		req := httptest.NewRequest("POST", path, strings.NewReader(`{"model":"forbidden"}`))
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		require.Equal(t, 422, out.Code, path)
		require.Contains(t, out.Body.String(), "privacy_unsupported")
	}
}
func TestPrivacyNativeRoutes(t *testing.T) {
	expectPrivacyPolicies(t, 4)
	r := newGatewayWithPrivacy(allowlistGroup(service.PlatformOpenAI, true, "allowed"), true)
	for _, path := range []string{"/v1/responses", "/responses", "/backend-api/codex/responses", "/v1/messages"} {
		b := `{"model":"forbidden","input":"probe@outlook.com"}`
		if path == "/v1/messages" {
			b = `{"model":"forbidden","max_tokens":10,"messages":[{"role":"user","content":"probe@outlook.com"}]}`
		}
		req := httptest.NewRequest("POST", path, strings.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		r.ServeHTTP(out, req)
		require.Equal(t, 404, out.Code, path)
	}
}

func TestPrivacyGeminiAuthentication(t *testing.T) {
	router := newGatewayWithPrivacy(allowlistGroup(service.PlatformGemini, true, "allowed"), true)
	for _, prefix := range []string{"/v1beta/models", "/antigravity/v1beta/models"} {
		for _, action := range []string{"", "/allowed", "/allowed:generateContent", "/allowed:streamGenerateContent", "/allowed:countTokens"} {
			method := "GET"
			if strings.Contains(action, ":") {
				method = "POST"
			}
			req := httptest.NewRequest(method, prefix+action, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			out := httptest.NewRecorder()
			router.ServeHTTP(out, req)
			require.Equal(t, 401, out.Code, prefix+action)
		}
	}
}
