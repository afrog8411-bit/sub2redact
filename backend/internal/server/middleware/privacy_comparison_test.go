package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/privacy"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	m0Path  = "/v1/chat/completions"
	m0Term  = "Project Dawn"
	m0Name  = "欧阳知微"
	m0Email = "stack-smoke-91f234bd@outlook.com"
)

var m0Marker = regexp.MustCompile(`\{\{(EMAIL|PHONE|PERSON|ADDRESS|TERM)_[a-z2-7]{8}\}\}`)

type m0Case struct {
	user int64
	text string
	kind string
}

// The same requests, in the same order, go to every comparison group.
func m0Cases() []m0Case {
	return []m0Case{
		{17, m0Email, "email"},
		{18, "guest@outlook.com", "email"},
		{18, m0Email, "email"},
		{17, m0Term, "term"},
		{18, m0Term, "term"},
		{17, "明早和" + m0Name + "一起去。", "name"},
		{17, "API_KEY=sk-" + strings.Repeat("Sample12", 5), "credential"},
		{17, strings.Repeat("page ", 1700), "limit"},
	}
}

func m0Body(text string) []byte {
	b, _ := json.Marshal(gin.H{
		"model":    "gpt-4.1-mini",
		"messages": []gin.H{{"role": "user", "content": text}},
	})
	return b
}

// Inspect what the destination socket actually received. Only copy the first
// request's marker, never its original, into the second user's response.
type m0Upstream struct {
	mu      sync.Mutex
	calls   int
	last    string
	foreign string
}

func (u *m0Upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	field := gjson.GetBytes(raw, "messages.0.content")
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls++
	// Reject duplicate, omitted or additional fields, even if the expected
	// message itself is masked. Both senders marshal this fixed JSON shape.
	if err != nil || r.Method != http.MethodPost || r.URL.RequestURI() != m0Path ||
		r.Header.Get("Authorization") != "" || field.Type != gjson.String ||
		!bytes.Equal(raw, m0Body(field.Str)) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	u.last = field.Str
	reply := u.last
	if u.calls == 1 && m0Marker.FindString(reply) == reply && reply != "" {
		u.foreign = reply
	}
	if u.calls == 2 && u.foreign != "" {
		reply += " | " + u.foreign
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(gin.H{"choices": []gin.H{{"message": gin.H{"role": "assistant", "content": reply}}}})
}

func (u *m0Upstream) snapshot() (int, string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls, u.last
}

func m0Auth(c *gin.Context) {
	var id int64
	switch c.GetHeader("Authorization") {
	case "Bearer fixture-owner":
		id = 17
	case "Bearer fixture-guest":
		id = 18
	default:
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	c.Set(string(ContextKeyAPIKey), &service.APIKey{ID: 100 + id, UserID: id})
}

func m0Relay(upstream *httptest.Server) gin.HandlerFunc {
	return func(c *gin.Context) {
		req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, upstream.URL+m0Path, c.Request.Body)
		if err != nil {
			c.AbortWithStatus(http.StatusBadGateway)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := upstream.Client().Do(req)
		if err != nil {
			c.AbortWithStatus(http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			c.AbortWithStatus(http.StatusBadGateway)
			return
		}
		c.Data(res.StatusCode, "application/json", b)
	}
}

type m0Mode struct {
	name   string
	policy string
	words  bool
}

func (m m0Mode) run(t *testing.T, engine *privacy.Engine, explicit bool) []string {
	t.Helper()
	var sink m0Upstream
	upstream := httptest.NewServer(&sink)
	defer upstream.Close()
	server := upstream
	var resolved atomic.Int32
	if engine != nil {
		guard := PrivacyWithEngine(engine)
		if explicit {
			guard = PrivacyWithPolicy(engine, func(_ context.Context, uid, kid int64) (string, int64, error) {
				if uid != 17 && uid != 18 || kid != 100+uid {
					return "", 0, errors.New("invalid fixture identity")
				}
				resolved.Add(1)
				// The implicit engine path also uses policy version zero.
				return m.policy, 0, nil
			})
		}
		router := gin.New()
		router.POST(m0Path, PrivacyResponse(), m0Auth, guard, m0Relay(upstream))
		server = httptest.NewServer(router)
		defer server.Close()
	}
	client := server.Client()
	client.Timeout = 15 * time.Second
	cases := m0Cases()
	wire := make([]string, len(cases))
	var sent, masked, blocked, unavailable, restored, isolated int
	for i, tc := range cases {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+m0Path, bytes.NewReader(m0Body(tc.text)))
		if err != nil {
			t.Fatal("fixture request creation failed")
		}
		req.Header.Set("Content-Type", "application/json")
		if engine != nil {
			auth := map[int64]string{17: "Bearer fixture-owner", 18: "Bearer fixture-guest"}
			req.Header.Set("Authorization", auth[tc.user])
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("case %d: loopback request failed", i)
		}
		b, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || !json.Valid(b) {
			t.Fatalf("case %d: invalid response", i)
		}
		count, text := sink.snapshot()
		wantStatus, wantError := http.StatusOK, ""
		switch {
		case engine != nil && tc.kind == "credential":
			wantStatus, wantError = http.StatusForbidden, "privacy_blocked"
			blocked++
		case m.policy == "enhanced" && tc.kind == "limit":
			wantStatus, wantError = http.StatusServiceUnavailable, "privacy_unavailable"
			unavailable++
		}
		if res.StatusCode != wantStatus {
			t.Fatalf("case %d: status %d, want %d", i, res.StatusCode, wantStatus)
		}
		if wantError != "" {
			if count != sent || gjson.GetBytes(b, "error.type").String() != wantError || bytes.Contains(b, []byte(tc.text)) {
				t.Fatalf("case %d: rejection missing or request forwarded", i)
			}
			continue
		}
		sent++
		if count != sent {
			t.Fatalf("case %d: upstream count %d, want %d", i, count, sent)
		}
		wire[i] = text
		wantMask := engine != nil && (tc.kind == "email" ||
			tc.kind == "term" && m.words && tc.user == 17 ||
			tc.kind == "name")
		if wantMask {
			target := tc.text
			if tc.kind == "name" {
				target = m0Name
			}
			// A partial replacement or an extra marker is not a hit.
			if m0Marker.ReplaceAllString(text, "#") != strings.Replace(tc.text, target, "#", 1) {
				t.Fatalf("case %d: expected exact outbound masking", i)
			}
			masked++
		} else if text != tc.text {
			t.Fatalf("case %d: expected observable plaintext", i)
		}
		expected := tc.text
		if engine != nil && i == 1 {
			expected += " | " + wire[0]
			isolated++
		}
		if gjson.GetBytes(b, "choices.0.message.content").String() != expected {
			t.Fatalf("case %d: incorrect response or cross-user restoration", i)
		}
		if wantMask {
			restored++
		}
	}
	if engine != nil && wire[0] == wire[2] {
		t.Fatal("same mailbox reused a marker across users")
	}
	if explicit && int(resolved.Load()) != len(cases) {
		t.Fatal("not every request passed through the test policy")
	}
	if count, _ := sink.snapshot(); count != sent || sent+blocked+unavailable != len(cases) {
		t.Fatal("incomplete upstream accounting")
	}
	t.Logf("requests=%d policies=%d forwarded=%d plaintext=%d masked=%d restored=%d isolated=%d blocked=%d unavailable=%d",
		len(cases), resolved.Load(), sent, sent-masked, masked, restored, isolated, blocked, unavailable)
	return wire
}

func TestPrivacyM0Comparison(t *testing.T) {
	for _, m := range []m0Mode{
		{"plaintext", "", false},
		{"rules", "standard", false},
		{"rules_model", "enhanced", false},
		{"rules_model_words", "enhanced", true},
	} {
		t.Run(m.name, func(t *testing.T) {
			if m.policy == "" {
				m.run(t, nil, false)
				return
			}
			var dir, file string
			if m.policy == "enhanced" {
				dir = os.Getenv("ASTRLINK_TEST_DIR")
				if dir == "" {
					t.Skip("requires local model in ASTRLINK_TEST_DIR")
				}
			}
			if m.words {
				file = filepath.Join(t.TempDir(), "words.json")
				data, _ := json.Marshal([]gin.H{{"user_id": 17, "words": []string{m0Term}}})
				if err := os.WriteFile(file, data, 0600); err != nil {
					t.Fatal("fixture dictionary creation failed")
				}
			}
			engine, err := privacy.NewGatewayEngine(dir, file)
			if err != nil || engine == nil {
				t.Fatal("declared engine could not be loaded")
			}
			// Both modes must protect the name. The 8 KiB limit must reject
			// silent fallback to rules. Compare markers across both paths.
			implicit := m.run(t, engine, false)
			explicit := m.run(t, engine, true)
			if !slices.Equal(implicit, explicit) {
				t.Fatal("default and declared policy disagree on egress")
			}
		})
	}
}
