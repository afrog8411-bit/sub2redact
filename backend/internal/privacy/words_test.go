package privacy

import (
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestTenantWordsAndPolicy(t *testing.T) {
	f := filepath.Join(t.TempDir(), "words.json")
	require.NoError(t, os.WriteFile(f, []byte(`[{"user_id":17,"words":["红杉试验项目"]}]`), 0600))
	e, err := NewConfiguredEngine(nil, f)
	require.NoError(t, err)
	b := []byte(`{"model":"fixture","input":"关于红杉试验项目"}`)
	a, err := e.PreparePolicy("responses", b, 17, 1, "standard", 0)
	require.NoError(t, err)
	defer a.Close()
	require.NotContains(t, string(a.Body), "红杉试验项目")
	require.Equal(t, 1, a.Count())
	other, err := e.PreparePolicy("responses", b, 18, 2, "standard", 0)
	require.NoError(t, err)
	defer other.Close()
	require.Contains(t, string(other.Body), "红杉试验项目")
	changed, err := e.PreparePolicy("responses", b, 17, 1, "standard", 2)
	require.NoError(t, err)
	defer changed.Close()
	require.NotEqual(t, a.Body, changed.Body)
	for _, mode := range []string{"off", "enhanced"} {
		_, err = e.PreparePolicy("responses", b, 17, 1, mode, 1)
		require.ErrorIs(t, err, ErrUnavailable)
	}
	for _, bad := range []string{`[{"user_id":0,"words":["bad"]}]`, `[{"user_id":2,"words":["a"]}]`, `[{"user_id":2,"words":["one"]},{"user_id":2,"words":["two"]}]`} {
		require.NoError(t, os.WriteFile(f, []byte(bad), 0600))
		_, err = NewConfiguredEngine(nil, f)
		require.Error(t, err)
	}
}

func TestStandardDoesNotRunEnhancedModel(t *testing.T) {
	e := NewEngine(func(string) ([]string, error) { return nil, ErrUnavailable })
	b := []byte(`{"model":"fixture","input":"test@outlook.com"}`)
	x, err := e.PreparePolicy("responses", b, 1, 1, "standard", 1)
	require.NoError(t, err)
	defer x.Close()
	require.NotContains(t, string(x.Body), "outlook")
	_, err = e.PreparePolicy("responses", b, 1, 1, "enhanced", 2)
	require.ErrorIs(t, err, ErrUnavailable)
}
