package privacy

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func structuredRequest(protocol, format string) []byte {
	if protocol == "chat" {
		return []byte(`{"model":"demo","messages":[{"role":"user","content":"probe@example.test"}],"response_format":` + format + `}`)
	}
	return []byte(`{"model":"demo","input":"probe@example.test","text":{"verbosity":"low","format":` + format + `}}`)
}

func structuredFormat(protocol, fields string) string {
	if protocol == "chat" {
		return `{"type":"json_schema","json_schema":{` + fields + `}}`
	}
	return `{"type":"json_schema",` + fields + `}`
}

func TestStructuredOutput(t *testing.T) {
	const schema = `{
		"type":"object", "title":"Task", "description":"probe\u0040example.test",
		"properties":{
			"z":{"type":"array","minItems":0,"maxItems":12,"items":{"$ref":"#/$defs/record"}},
			"description":{"type":["string","null"],"enum":["ready","later",null],"description":"probe@example.test"},
			"amount":{"type":"number","minimum":-1.20e-4,"maximum":42,"multipleOf":0.05},
			"api_key":{"type":"string"},
			"a":{"anyOf":[{"type":"string","format":"date"},{"const":false},{"type":"null"}]}
		},
		"required":["z","description","amount","api_key","a"], "additionalProperties":false,
		"$defs":{"record":{"type":"object","properties":{
			"z":{"type":"string","minLength":1,"maxLength":32,"pattern":"^[a-z]+$","description":"probe@example.test"},
			"a":{"$ref":"#"}
		},"required":["z","a"],"additionalProperties":false}}
	}`
	for _, protocol := range []string{"chat", "responses"} {
		t.Run(protocol, func(t *testing.T) {
			fields := `"name":"task_1-x","strict":true,"description":"probe@example.test","schema":` + schema
			x, err := NewEngine(nil).Prepare(protocol, structuredRequest(protocol, structuredFormat(protocol, fields)), 1, 2)
			require.NoError(t, err)
			defer x.Close()
			require.NotContains(t, string(x.Body), "example.test")
			doc := gjson.ParseBytes(x.Body)
			def, token := doc.Get("response_format.json_schema"), doc.Get("messages.0.content").Str
			if protocol == "responses" {
				def, token = doc.Get("text.format"), doc.Get("input").Str
				require.Equal(t, "false", doc.Get("store").Raw)
				require.Equal(t, "low", doc.Get("text.verbosity").Str)
				require.Equal(t, "json_schema", def.Get("type").Str)
			} else {
				require.Equal(t, "json_schema", doc.Get("response_format.type").Str)
			}
			require.Equal(t, "probe@example.test", x.Restore(token))
			require.Equal(t, token, def.Get("description").Str)
			require.Equal(t, "task_1-x", def.Get("name").Str)
			require.True(t, def.Get("strict").Bool())
			got := def.Get("schema")
			require.JSONEq(t, schema, x.Restore(got.Raw))
			require.Equal(t, "-1.20e-4", got.Get("properties.amount.minimum").Raw)
			require.Equal(t, 3, strings.Count(got.Raw, token))
			for _, path := range []string{"properties", "$defs.record.properties"} {
				require.True(t, strings.HasPrefix(got.Get(path).Raw, `{"z":`), path)
			}
		})
	}
}

func TestStructuredRejectEnvelope(t *testing.T) {
	const basic = `"name":"demo","schema":{"type":"object"}`
	for _, protocol := range []string{"chat", "responses"} {
		for _, fields := range []string{
			`"name":"demo"`, `"schema":{"type":"object"}`, `"name":"bad/name","schema":{"type":"object"}`,
			`"name":"` + strings.Repeat("a", 65) + `","schema":{"type":"object"}`,
			`"name":"a","schema":[]`, `"name":"a","schema":null`,
			basic + `,"extra":false`, basic + `,"strict":null`, basic + `,"strict":"true"`,
			basic + `,"description":[]`, basic + `,"na\u006de":"b"`, basic + `,"schema":{}`,
		} {
			x, err := NewEngine(nil).Prepare(protocol, structuredRequest(protocol, structuredFormat(protocol, fields)), 1, 2)
			require.ErrorIs(t, err, ErrUnsupported, fields)
			require.Nil(t, x)
		}
		other := "responses"
		if protocol == other {
			other = "chat"
		}
		for _, format := range []string{
			structuredFormat(other, basic), `{"type":"text","schema":{}}`, `{"type":"json_schema"}`,
			`{"type":"json_object","json_schema":{}}`, `{"type":"text","type":"json_object"}`,
		} {
			x, err := NewEngine(nil).Prepare(protocol, structuredRequest(protocol, format), 1, 2)
			require.ErrorIs(t, err, ErrUnsupported, format)
			require.Nil(t, x)
		}
		for _, format := range []string{
			`{"type":"text"}`, `{"type":"json_object"}`, structuredFormat(protocol, basic),
			structuredFormat(protocol, basic+`,"strict":false`),
		} {
			x, err := NewEngine(nil).Prepare(protocol, structuredRequest(protocol, format), 1, 2)
			require.NoError(t, err, format)
			x.Close()
		}
	}
}

func TestStructuredRejectSchema(t *testing.T) {
	for _, schema := range []string{
		`{}`, `{"type":"array"}`, `{"type":"object","anyOf":[{"type":"string"}]}`,
		`{"type":"object","properties":{"a":{"type":"mystery"}}}`,
		`{"type":"object","properties":{"a":{"anyOf":[{"type":"string","$id":"x"}]}}}`,
		`{"type":"object","properties":{"a":{"type":"string"},"\u0061":{"type":"integer"}}}`,
		`{"type":"object","properties":{"a":{"type":"string","t\u0079pe":"integer"}}}`,
		`{"type":"object","properties":{"p":{"type":"string","default":"plain"}}}`,
		`{"type":"object","properties":{"a":{"type":"string","minLength":-1}}}`,
		`{"type":"object","properties":{"a":{"type":"array","items":[{"type":"string"}]}}}`,
		`{"type":"object","properties":{"a":{"type":"string","format":"uri"}}}`,
		`{"type":"object","properties":{"a":{"type":"string","pattern":false}}}`,
		`{"type":"object","properties":{"a":{"type":"string","enum":[]}}}`,
		`{"type":"object","properties":{"p":{"enum":[{"description":"probe@example.test"}]}}}`,
		`{"type":"object","required":[1]}`, `{"type":"object","additionalProperties":true}`,
		`{"type":"object","$schema":"https://example.test/schema"}`, `{"type":"object","x-unsafe":1}`,
		`{"type":"object","properties":{"__proto__":{"type":"string"}}}`,
		`{"type":"object","properties":{"a":{"type":"string","$schema":"http://json-schema.org/draft-07/schema#"}}}`,
		`{"type":"object","$defs":{},"definitions":{}}`,
		`{"type":"object","definitions":{"a":{"type":"string"}},"properties":{"a":{"$ref":"#/$defs/a"}}}`,
		`{"type":"object","definitions":{"a":{"$ref":"https://example.test/target"}}}`,
		`{"type":"object","$defs":{"a":{"type":"string","$dynamicRef":"#"}}}`,
		`{"type":"object","properties":{"a":{"$ref":"https://example.test/schema"}}}`,
		`{"type":"object","properties":{"a":{"$ref":"file:///tmp/x"}}}`,
		`{"type":"object","properties":{"a":{"$ref":"#/$defs/missing"}}}`,
		`{"type":"object","properties":{"a":{"$ref":"#/$defs/../name"}}}`,
		`{"type":"object","description":"[[SR:forged]]"}`,
	} {
		format := structuredFormat("chat", `"name":"out","schema":`+schema)
		x, err := PrepareChat(structuredRequest("chat", format))
		require.ErrorIs(t, err, ErrUnsupported, schema)
		require.Nil(t, x)
	}
}

func TestStructuredBlockedValues(t *testing.T) {
	for _, schema := range []string{
		`{"type":"object","properties":{"probe\u0040example.test":{"type":"string"}}}`,
		`{"type":"object","title":"probe@example.test"}`,
		`{"type":"object","required":["probe@example.test"]}`,
		`{"type":"object","properties":{"a":{"enum":["ok","probe@example.test"]}}}`,
		`{"type":"object","properties":{"a":{"type":"string","pattern":"probe@example.test"}}}`,
		`{"type":"object","properties":{"a":{"anyOf":[{"const":"probe@example.test"}]}}}`,
		`{"type":"object","properties":{"a":{"type":"array","items":{"const":13800138000}}},"description":"电话：13800138000"}`,
		`{"type":"object","properties":{"password":{"const":"opaque"}}}`,
		`{"type":"object","properties":{"api_key":{"type":"string","enum":["opaque"]}}}`,
		`{"type":"object","properties":{"authorization":{"anyOf":[{"const":"opaque"}]}}}`,
		`{"type":"object","properties":{"access_token":{"$ref":"#/$defs/a"}},"$defs":{"a":{"const":"opaque"}}}`,
		`{"type":"object","description":"API_KEY=sk-` + strings.Repeat("Sample12", 5) + `"}`,
	} {
		format := structuredFormat("responses", `"name":"out","schema":`+schema)
		x, err := NewEngine(nil).Prepare("responses", structuredRequest("responses", format), 1, 2)
		require.ErrorIs(t, err, ErrBlocked, schema)
		require.Nil(t, x)
	}
}

func TestStructuredLimits(t *testing.T) {
	var props []string
	for i := 0; i < 25; i++ {
		props = append(props, fmt.Sprintf(`"p%d":{"type":"string"}`, i))
	}
	for _, schema := range []string{
		`{"type":"object","properties":{` + strings.Join(props, ",") + `}}`,
		`{"type":"object","properties":{"a":{"enum":[` + strings.Repeat(`0,`, 1000) + `1]}}}`,
		`{"type":"object","description":"` + strings.Repeat("a", 120000) + `"}`,
		strings.Repeat(`{"type":"object","properties":{"a":`, 10) + `{"type":"object"}` + strings.Repeat("}}", 10),
	} {
		format := structuredFormat("chat", `"name":"out","schema":`+schema)
		x, err := PrepareChat(structuredRequest("chat", format))
		require.ErrorIs(t, err, ErrUnsupported)
		require.Nil(t, x)
	}
}

func TestStructuredZodDraft7(t *testing.T) {
	const schema = `{"$schema":"http://json-schema.org/draft-07/schema#","type":"object",
		"properties":{"entry":{"$ref":"#/definitions/Entry"}},
		"required":["entry"],"additionalProperties":false,
		"definitions":{"Entry":{"type":"object","properties":{},"required":[],"additionalProperties":false,"description":"probe@example.test"}}}`
	format := structuredFormat("chat", `"name":"Result","strict":true,"schema":`+schema)
	x, err := PrepareChat(structuredRequest("chat", format))
	require.NoError(t, err)
	defer x.Close()
	require.NotContains(t, string(x.Body), "example.test")
	require.JSONEq(t, schema, x.Restore(gjson.GetBytes(x.Body, "response_format.json_schema.schema").Raw))
}

func TestStructuredScansFixedValues(t *testing.T) {
	const fields = `"name":"result","schema":{"type":"object","properties":{"status":{"type":"integer","enum":[42,85]}},"required":["status"],"additionalProperties":false}`
	body := structuredRequest("chat", structuredFormat("chat", fields))
	for _, fixed := range []string{"result", "properties", "status", "integer", "enum", "42", "false"} {
		engine := NewEngine(func(text string) ([]string, error) {
			if text == fixed {
				return []string{text}, nil
			}
			return nil, nil
		})
		x, err := engine.Prepare("chat", body, 1, 2)
		require.ErrorIs(t, err, ErrBlocked, fixed)
		require.Nil(t, x)
	}
	engine := NewEngine(nil)
	engine.words = map[int64][]string{1: {"status"}}
	x, err := engine.Prepare("chat", body, 1, 2)
	require.ErrorIs(t, err, ErrBlocked)
	require.Nil(t, x)
}

func TestStructuredPreservesToolsAndArguments(t *testing.T) {
	const body = `{"model":"demo",
		"input":[{"type":"function_call","name":"find","call_id":"call_1","arguments":"{\"items\":[{\"enum\":\"probe\\u0040example.test\"}]}"}],
		"tools":[{"type":"function","name":"find","parameters":{"type":"object","properties":{"items":{"type":"array","description":"probe@example.test"}}}}],
		"text":{"format":{"type":"json_schema","name":"result","schema":{"type":"object","properties":{"a\"&b":{"type":"string","description":"probe@example.test"}},"required":["a\"&b"],"additionalProperties":false}}}
	}`
	x, err := NewEngine(nil).Prepare("responses", []byte(body), 1, 2)
	require.NoError(t, err)
	defer x.Close()
	require.NotContains(t, string(x.Body), "example.test")
	doc := gjson.ParseBytes(x.Body)
	token := doc.Get("tools.0.parameters.properties.items.description").Str
	require.Equal(t, "probe@example.test", x.Restore(token))
	require.Equal(t, token, gjson.Get(doc.Get("input.0.arguments").Str, "items.0.enum").Str)
	require.JSONEq(t, gjson.Get(body, "text.format").Raw, x.Restore(doc.Get("text.format").Raw))
	require.Equal(t, 3, strings.Count(string(x.Body), token))
}
