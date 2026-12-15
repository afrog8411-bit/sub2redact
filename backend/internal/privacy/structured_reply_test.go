package privacy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestStructuredReplyValues(t *testing.T) {
	// Same marked content in a key, a scalar value and a nested array.
	// Only the values may be restored; preserve the embedded JSON grammar.
	escaped, _ := json.Marshal(replyValue)
	for _, p := range []string{"chat", "responses"} {
		for _, kind := range []string{"json_schema", "json_object"} {
			t.Run(p+"/"+kind, func(t *testing.T) {
				engine := NewEngine(nil)
				engine.words = map[int64][]string{8: {replyValue}}
				format := map[string]any{"type": kind}
				schema := map[string]any{"name": "reply", "schema": map[string]any{"type": "object"}}
				if kind == "json_schema" {
					if p == "chat" {
						format["json_schema"] = schema
					} else {
						for k, v := range schema {
							format[k] = v
						}
					}
				}
				req := map[string]any{"model": "fixture"}
				if p == "chat" {
					req["messages"] = []any{map[string]any{"role": "user", "content": replyValue}}
					req["response_format"] = format
				} else {
					req["input"] = replyValue
					req["text"] = map[string]any{"format": format}
				}
				raw, err := json.Marshal(req)
				require.NoError(t, err)
				x, err := engine.Prepare(p, raw, 8, 12)
				require.NoError(t, err)
				defer x.Close()
				token := gjson.GetBytes(x.Body, "input").Str
				if p == "chat" {
					token = gjson.GetBytes(x.Body, "messages.0.content").Str
				}
				require.Regexp(t, `^\{\{TERM_[a-z2-7]{8}\}\}$`, token)
				inner := `{"` + token + `":"` + token + `","record":["` + token + `"]}`
				want := `{"` + token + `":` + string(escaped) + `,"record":[` + string(escaped) + `]}`
				frame := func(s string, fragment bool) string {
					v, _ := json.Marshal(s)
					if p == "chat" {
						field := "message"
						if fragment {
							field = "delta"
						}
						return `{"choices":[{"index":0,"` + field + `":{"content":` + string(v) + `}}]}`
					}
					if fragment {
						return `{"type":"response.output_text.delta","delta":` + string(v) + `}`
					}
					return `{"output_text":` + string(v) + `}`
				}
				w, out := replyWriter("application/json")
				w.Bind(x)
				_, err = w.WriteString(frame(inner, false))
				require.NoError(t, err)
				require.NoError(t, w.Finish())
				path := "output_text"
				if p == "chat" {
					path = "choices.0.message.content"
				}
				require.JSONEq(t, want, gjson.Get(out.Body.String(), path).Str)
				w, out = replyWriter("text/event-stream")
				w.Bind(x)
				for i := range len(inner) {
					_, err = w.WriteString("data: " + frame(inner[i:i+1], true) + "\n\n")
					require.NoError(t, err)
				}
				require.NoError(t, w.Finish())
				path = "delta"
				if p == "chat" {
					path = "choices.0.delta.content"
				}
				var joined strings.Builder
				for _, line := range strings.Split(out.Body.String(), "\n") {
					if data, ok := strings.CutPrefix(line, "data: "); ok {
						joined.WriteString(gjson.Get(data, path).Str)
					}
				}
				require.JSONEq(t, want, joined.String())
			})
		}
	}
}

func TestStructuredReplyMixedMarkerBudget(t *testing.T) {
	w, _ := replyWriter("application/json")
	const term = "{{TERM_abcdefgh}}"
	w.x.values[term] = "term"
	const input = `{"{{name}}":"{{.User}}` + term + replyTag + `{{PHONE_abcdefgh}}"}`
	encoded, err := json.Marshal(replyValue)
	require.NoError(t, err)
	want := `{"{{name}}":"{{.User}}term` + string(encoded[1:len(encoded)-1]) + `{{PHONE_abcdefgh}}"}`
	got, err := w.restoreJSONText(input, 0, false, true, len(want))
	require.NoError(t, err)
	require.Equal(t, want, got)
	_, err = w.restoreJSONText(input, 0, false, true, len(want)-1)
	require.ErrorIs(t, err, errReplyLimit)
}
