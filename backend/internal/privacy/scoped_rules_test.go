package privacy

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestScopedRules(t *testing.T) {
	f := filepath.Join(t.TempDir(), "rules.json")
	require.NoError(t, os.WriteFile(f, []byte(`[
 {"user_id":17,"words":["Nebula","XY","123456"],"words_any_case":true,"words_whole":true,
 "rules":[{"kind":"EMAIL","prefix":"zzx_"},{"regex":"code=(GG[0-9]{6})"}],
 "kinds":{"home":true,"ip":true,"bucket":true,"userhost":true}},
 {"user_id":18,"words":["OtherSecret"]},
 {"user_id":19,"rules":[{"prefix":"ggg_"}]}]`), 0600))
	e, err := NewConfiguredEngine(nil, f)
	require.NoError(t, err)
	prepare := func(id int64, s string) (*Exchange, error) {
		x, err := e.Prepare("responses", []byte(`{"model":"fixture","input":"`+s+`"}`), id, 1)
		if x != nil {
			t.Cleanup(x.Close)
		}
		return x, err
	}
	for _, tc := range []struct{ input, hidden string }{
		{"NEBULA xNEBULA NEBULA_v2", "NEBULA "}, {"xy", "xy"}, {"123456 0.123456", "123456 "},
		{"/home/qxlily/work", "qxlily"}, {"server 42.38.52.87", "42.38.52.87"}, {"s3://orchard-private-928/path", "orchard-private-928"}, {"ssh qxlily@labbox17", "labbox17"},
	} {
		t.Run(tc.hidden, func(t *testing.T) {
			x, err := prepare(17, tc.input)
			require.NoError(t, err)
			masked := gjson.GetBytes(x.Body, "input").Str
			require.Contains(t, masked, "{{TERM_")
			if tc.hidden != "NEBULA " {
				require.NotContains(t, masked, tc.hidden)
			}
			require.Equal(t, tc.input, x.Restore(masked))
			if tc.input == "NEBULA xNEBULA NEBULA_v2" {
				require.Contains(t, masked, "xNEBULA NEBULA_v2")
			}
			if tc.input == "123456 0.123456" {
				require.Contains(t, masked, "0.123456")
			}
			other, err := prepare(18, tc.input)
			require.NoError(t, err)
			require.Equal(t, tc.input, gjson.GetBytes(other.Body, "input").Str)
			require.Equal(t, masked, other.Restore(masked))
		})
	}
	for _, s := range []string{"zzx_1234abcd", "code=GG123456"} {
		_, err = prepare(17, s)
		require.ErrorIs(t, err, ErrBlocked)
		_, err = prepare(18, s)
		require.NoError(t, err)
		require.False(t, e.ClientHeaderAllowed(context.Background(), 17, s))
		require.True(t, e.ClientHeaderAllowed(context.Background(), 18, s))
	}
	_, err = prepare(19, "ggg_1234abcd")
	require.ErrorIs(t, err, ErrBlocked)
	_, err = e.Prepare("responses", []byte(`{"model":"NEBULA","input":"ok"}`), 17, 1)
	require.ErrorIs(t, err, ErrBlocked)
}

func TestScopedRulesInvalid(t *testing.T) {
	f := filepath.Join(t.TempDir(), "rules.json")
	for _, v := range []string{
		`"kinds":{"ip":false}`, `"kinds":{"ssn":false}`, `"kinds":{"unknown":true}`, `"kinds":{"ip":true,"ip":true}`,
		`"words_whole":true`, `"words":["ok"],"words_any_case":"true"`, `"rules":[{"prefix":"xy"}]`,
		`"rules":[{"regex":"[bad"}]`, `"rules":[{"regex":"a*"}]`, `"rules":[{"prefix":"abc","prefix":"def"}]`,
		`"rules":[{"Prefix":"bad"}]`, `"rules":[{"prefix":"abc","regex":"xyz"}]`,
		`"kinds":{"ip":true}},{"user_id":17,"words":["hello"]`,
	} {
		require.NoError(t, os.WriteFile(f, []byte(`[{"user_id":17,`+v+`}]`), 0600))
		_, err := NewConfiguredEngine(nil, f)
		require.EqualError(t, err, "invalid privacy word list", v)
	}
}

func TestScopedRulesIndependentHits(t *testing.T) {
	// A detector hit in another field still protects embedded occurrences,
	// even if a whole-word policy discovered the same value first.
	p := scanner{x: &Exchange{values: map[string]string{}}, tokens: map[string]string{}, words: []string{"Nebula"}, policy: scopedRules{whole: true}}
	require.NoError(t, p.scanScoped("Nebula"))
	require.False(t, p.allowedOccurrence("xNebula", 1, "Nebula"))
	require.NoError(t, p.rememberKind("PERSON", "Nebula"))
	require.True(t, p.allowedOccurrence("xNebula", 1, "Nebula"))
	require.NoError(t, p.scanScoped("Nebula"))
	require.True(t, p.allowedOccurrence("xNebula", 1, "Nebula"))
}
