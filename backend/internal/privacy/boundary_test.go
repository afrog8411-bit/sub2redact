package privacy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWordFileStrictSubject(t *testing.T) {
	f := filepath.Join(t.TempDir(), "terms.json")
	for _, raw := range []string{
		`[{"user_id":1,"user_id":2,"words":["red"]}]`,
		`[{"user_id":1,"user_\u0069d":2,"words":["red"]}]`,
		`[{"User_ID":1,"words":["red"]}]`,
		`[{"user_id":1.0,"words":["red"]}]`,
		`[{"user_id":9223372036854775808,"words":["red"]}]`,
		`[{"user_id":17,"words":["red"],"words":["new"]}]`,
		`[{"user_id":17,"words":["\ud800x"]}]`,
		`[{"user_id":17,"words":["red",123]}]`,
		`[{"user_id":17,"words":[]}] `,
		`[{"user_id":17,"words":[` + strings.Repeat(`"term",`, 128) + `"extra"]}]`,
	} {
		require.NoError(t, os.WriteFile(f, []byte(raw), 0600))
		e, err := NewConfiguredEngine(nil, f)
		require.Error(t, err)
		require.Nil(t, e)
		require.EqualError(t, err, "invalid privacy word list")
	}
	const raw = `[{"user_id":9007199254740993,"words":["red"]},{"user_id":9007199254740992,"words":["other"]}]`
	require.NoError(t, os.WriteFile(f, []byte(raw), 0600))
	e, err := NewConfiguredEngine(nil, f)
	require.NoError(t, err)
	require.Equal(t, []string{"red"}, e.words[9007199254740993])
	require.Equal(t, []string{"other"}, e.words[9007199254740992])
}

func TestMarkerCollisionStopsAndCloseDropsRestoration(t *testing.T) {
	x := &Exchange{values: make(map[string]string)}
	p := &scanner{scope: []byte("synthetic fixed scope"), x: x, tokens: make(map[string]string)}
	require.NoError(t, p.remember("first"))
	token := p.tokens["first"]
	require.Equal(t, "first", x.Restore(token))
	// Force the collision branch before the second allocation using the
	// same deterministic scope and an already occupied exchange entry.
	other := &scanner{scope: p.scope, x: &Exchange{values: map[string]string{token: "unrelated"}}, tokens: make(map[string]string)}
	require.ErrorIs(t, other.remember("first"), ErrBlocked)
	require.Empty(t, other.tokens)
	require.Equal(t, "unrelated", other.x.Restore(token))
	other.x.Close()
	x.Close()
	x.Close()
	require.Equal(t, token, x.Restore(token))
	require.Equal(t, token, other.x.Restore(token))
}

func TestCanceledAfterLastFieldNeverReturnsExchange(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	engine := NewEngine(func(s string) ([]string, error) {
		if s == "synthetic message" {
			cancel()
		}
		return nil, nil
	})
	x, err := engine.PreparePolicyContext(ctx, "responses", []byte(`{"model":"m","input":"synthetic message"}`), 18, 1, "enhanced", 1)
	require.ErrorIs(t, err, ErrUnavailable)
	require.Nil(t, x)
}
