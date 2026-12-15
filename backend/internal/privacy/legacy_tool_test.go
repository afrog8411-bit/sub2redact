package privacy

import (
	"fmt"
	"github.com/stretchr/testify/require"
	"testing"
)

// RC10 fixtures computed independently with process key 00..1f, user 3,
// key 1, standard policy version 0 and the email below.
func TestLegacyToolHistory(t *testing.T) {
	const email = "replay@outlook.com"
	e := NewEngine(nil)
	for i := range e.key {
		e.key[i] = byte(i)
	}
	for _, tc := range []struct{ protocol, old, body string }{
		{"chat", "[[SR:9f61d50b9070f4442761b30410e1eb96]]", `{"model":"m","messages":[{"role":"user","content":"%s"},{"role":"assistant","tool_calls":[{"id":"call_a","type":"function","function":{"name":"find","arguments":"{\"email\":\"%s\"}"}}]}]}`},
		{"responses", "[[SR:dd2ee6c03eea8bd5596c6dd40041ea33]]", `{"model":"m","input":[{"role":"user","content":"%s"},{"type":"function_call","call_id":"call_a","name":"find","arguments":"{\"email\":\"%s\"}"}]}`},
		{"messages", "[[SR:3eae5f95f549c3ecb6b46009e7bc406d]]", `{"model":"m","max_tokens":10,"messages":[{"role":"user","content":"%s"},{"role":"assistant","content":[{"type":"tool_use","id":"call_a","name":"find","input":{"email":"%s"}}]}]}`},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			body := func(text, arg string) []byte { return []byte(fmt.Sprintf(tc.body, text, arg)) }
			history := body(email, tc.old)
			x, err := e.Prepare(tc.protocol, history, 3, 1)
			require.NoError(t, err)
			defer x.Close()
			plain, err := e.Prepare(tc.protocol, body(email, email), 3, 1)
			require.NoError(t, err)
			defer plain.Close()
			require.Equal(t, plain.Body, x.Body)
			require.NotContains(t, string(x.Body), "[[SR:")
			require.NotContains(t, string(x.Body), email)
			require.Equal(t, tc.old, x.Restore(tc.old))
			for _, bad := range []struct {
				engine             *Engine
				input              []byte
				user, key, version int64
			}{
				{NewEngine(nil), history, 3, 1, 0},
				{e, history, 4, 1, 0}, {e, history, 3, 2, 0}, {e, history, 3, 1, 1}, {e, history, 0, 0, 0},
				{e, body("missing", tc.old), 3, 1, 0},
				{e, body(email, "[[SR:00000000000000000000000000000000]]"), 3, 1, 0},
			} {
				got, err := bad.engine.PreparePolicy(tc.protocol, bad.input, bad.user, bad.key, "standard", bad.version)
				require.Nil(t, got)
				require.ErrorIs(t, err, ErrLegacyToolHistory)
				require.ErrorIs(t, err, ErrUnsupported)
			}
			for _, invalid := range [][]byte{body(tc.old, email), body(email, "prefix "+tc.old), body(email, "[[SR:bad]]")} {
				_, err = e.Prepare(tc.protocol, invalid, 3, 1)
				require.ErrorIs(t, err, ErrUnsupported)
				require.NotErrorIs(t, err, ErrLegacyToolHistory)
			}
		})
	}
}

func TestLegacyToolHistoryRequiresActuallyMaskedSource(t *testing.T) {
	e := NewEngine(nil)
	for i := range e.key {
		e.key[i] = byte(i)
	}
	// Both terms are detected but only the longer one gets a new tag.
	e.words = map[int64][]string{3: {"replay@outlook.com", "contact replay@outlook.com"}}
	const body = `{"model":"m","input":[{"role":"user","content":"contact replay@outlook.com"},{"type":"function_call","call_id":"call_a","name":"find","arguments":"{\"email\":\"[[SR:dd2ee6c03eea8bd5596c6dd40041ea33]]\"}"}]}`
	x, err := e.Prepare("responses", []byte(body), 3, 1)
	require.Nil(t, x)
	require.ErrorIs(t, err, ErrLegacyToolHistory)
}
