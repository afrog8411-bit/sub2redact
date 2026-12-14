package privacy

import (
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestScopedEngine(t *testing.T) {
	e := NewEngine(nil)
	body := []byte(`{"model":"fixture","input":"Email: test@outlook.com"}`)
	a, err := e.Prepare("responses", body, 3, 1)
	require.NoError(t, err)
	defer a.Close()
	b, err := e.Prepare("responses", body, 3, 1)
	require.NoError(t, err)
	defer b.Close()
	require.Equal(t, a.Body, b.Body)
	c, err := e.Prepare("responses", body, 3, 2)
	require.NoError(t, err)
	defer c.Close()
	require.NotEqual(t, a.Body, c.Body)
	require.NotContains(t, c.Restore(string(a.Body)), "outlook.com")
}
func TestEnhancedEngine(t *testing.T) {
	e := NewEngine(func(text string) ([]string, error) {
		if strings.Contains(text, "小李") {
			return []string{"小李"}, nil
		}
		return nil, nil
	})
	x, err := e.Prepare("messages", []byte(`{"model":"m","max_tokens":22,"messages":[{"role":"user","content":"请联系小李"}]}`), 1, 1)
	require.NoError(t, err)
	defer x.Close()
	require.NotContains(t, string(x.Body), "小李")
	require.Equal(t, 1, x.Count())
	e = NewEngine(func(string) ([]string, error) { return nil, ErrUnavailable })
	_, err = e.Prepare("responses", []byte(`{"model":"m","input":"请联系小李"}`), 1, 1)
	require.ErrorIs(t, err, ErrUnavailable)
}
