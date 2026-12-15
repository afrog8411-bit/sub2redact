package routes

import (
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func privacyInventory(router *gin.Engine) []string {
	var paths []string
	for _, route := range router.Routes() {
		paths = append(paths, route.Method+" "+route.Path)
	}
	slices.Sort(paths)
	return paths
}

func TestPrivacyReviewedRoutes(t *testing.T) {
	router := newGatewayWithPrivacy(allowlistGroup(service.PlatformOpenAI, true, "allowed"), true)
	paths := privacyInventory(router)
	b, err := os.ReadFile("testdata/privacy_routes.txt")
	require.NoError(t, err)
	reviewed := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")), "\n")
	require.Equal(t, reviewed, paths, "check ingress protection and retention for every route change")
	expectPrivacyPolicies(t, 4)
	blocked := 0
	for _, route := range reviewed {
		switch route {
		case "POST /chat/completions", "POST /v1/chat/completions", "POST /responses", "POST /v1/responses", "POST /backend-api/codex/responses", "POST /v1/messages":
			continue
		case "POST /messages/count_tokens", "POST /v1/messages/count_tokens":
			continue
		case "GET /v1beta/models", "GET /v1beta/models/:model", "GET /antigravity/v1beta/models", "GET /antigravity/v1beta/models/:model":
			continue
		case "GET /responses", "GET /v1/responses", "GET /backend-api/codex/responses", "GET /backend-api/codex/models", "GET /models", "GET /v1/models", "GET /v1/usage", "GET /v1/sub2api/billing":
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		parts := strings.Split(path, "/")
		for i, seg := range parts {
			if strings.HasPrefix(seg, ":") || strings.HasPrefix(seg, "*") {
				parts[i] = "fixture"
			}
		}
		req := httptest.NewRequest(method, strings.Join(parts, "/"), strings.NewReader(`{"model":"allowed"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, 422, w.Code, route)
		require.Contains(t, w.Body.String(), "privacy_unsupported", route)
		blocked++
	}
	t.Logf("registered=%d denied=%d", len(paths), blocked)
	router.POST("/v1/fixture-unreviewed", func(*gin.Context) {})
	require.NotEqual(t, reviewed, privacyInventory(router))
}
