package privacy

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestMemoScopeEndToEnd(t *testing.T) {
	e := NewEngine(nil)
	calls := 0
	e.detect = memoizedGuard(func(ctx context.Context, s string) ([]string, error) {
		if len(s) >= 1024 {
			calls++
		}
		return nil, nil
	})
	turn := func(k, version int64, history, tail string) error {
		body := []byte(fmt.Sprintf(`{"model":"demo","messages":[{"role":"system","content":%q},{"role":"user","content":%q}]}`, history, tail))
		x, err := e.PreparePolicy("chat", body, 17, k, "enhanced", version)
		if x != nil {
			x.Close()
		}
		return err
	}
	history := strings.Repeat("abc ", 1024)
	require.NoError(t, turn(1, 1, history, "new question"))
	require.NoError(t, turn(1, 1, history, "another question"))
	require.Equal(t, 1, calls)
	require.NoError(t, turn(2, 1, history, "another question"))
	require.NoError(t, turn(1, 2, history, "another question"))
	require.Equal(t, 3, calls)
	require.ErrorIs(t, turn(1, 1, history, history+"long"), ErrUnavailable)
	require.ErrorIs(t, turn(1, 1, history, "Authorization: Bearer SyntheticSample12345"), ErrBlocked)
}

func TestDeploymentCacheScope(t *testing.T) {
	newInstance := func(key string) *Engine {
		e, err := NewEngine(nil).WithDeploymentKey(strings.Repeat(key, 32))
		require.NoError(t, err)
		return e
	}
	a, b := newInstance("ab"), newInstance("ab")
	const email = "synthetic-user@example.invalid"
	const raw = `{"model":"fixture","input":"synthetic-user@example.invalid","prompt_cache_key":"synthetic-user@example.invalid"}`
	prepare := func(e *Engine, uid, kid, v int64, body string) (string, string) {
		x, err := e.PreparePolicy("responses", []byte(body), uid, kid, "standard", v)
		require.NoError(t, err)
		defer x.Close()
		require.NotContains(t, string(x.Body), email)
		text := gjson.GetBytes(x.Body, "input").Str
		k := gjson.GetBytes(x.Body, "prompt_cache_key").Str
		require.Equal(t, email, x.Restore(text))
		require.Equal(t, k, x.Restore(k))
		return text, k
	}
	text, k := prepare(a, 17, 5, 2, raw)
	require.Regexp(t, "^sr_[a-f0-9]{32}$", k)
	require.NotContains(t, text, k[3:])
	same, key := prepare(b, 17, 5, 2, raw)
	require.Equal(t, text, same)
	require.Equal(t, k, key)
	require.Equal(t, a.ClientScopeID(17, 5, "session_id", "s"), b.ClientScopeID(17, 5, "session_id", "s"))
	for _, tc := range []struct {
		e           *Engine
		uid, kid, v int64
	}{{a, 18, 5, 2}, {a, 17, 6, 2}, {a, 17, 5, 3}, {newInstance("bc"), 17, 5, 2}} {
		other, opaque := prepare(tc.e, tc.uid, tc.kid, tc.v, raw)
		require.NotEqual(t, text, other)
		require.NotEqual(t, k, opaque)
	}
	_, none := prepare(a, 0, 0, 0, raw)
	require.Empty(t, none)
	x, err := b.PreparePolicy("responses", []byte(`{"model":"fixture","input":"ordinary"}`), 17, 5, "standard", 2)
	require.NoError(t, err)
	defer x.Close()
	require.Equal(t, text, x.Restore(text))
	require.False(t, gjson.GetBytes(x.Body, "prompt_cache_key").Exists())
	chat, err := a.PreparePolicy("chat", []byte(`{"model":"fixture","messages":[{"role":"user","content":"hi"}],"prompt_cache_key":"synthetic-user@example.invalid"}`), 17, 5, "standard", 2)
	require.NoError(t, err)
	defer chat.Close()
	require.Regexp(t, "^sr_[a-f0-9]{32}$", gjson.GetBytes(chat.Body, "prompt_cache_key").Str)
	require.NotEqual(t, k, gjson.GetBytes(chat.Body, "prompt_cache_key").Str)
	for _, bad := range []string{"", strings.Repeat("xy", 32)} {
		_, err := a.WithDeploymentKey(bad)
		require.ErrorIs(t, err, ErrUnavailable)
	}
}
