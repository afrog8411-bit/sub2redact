package privacy

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGeminiNativeRequest(t *testing.T) {
	const body = `{
 "system_instruction":{"parts":[{"text":"Reply to system@example.com"}]},
 "contents":[
 {"role":"user","parts":[{"text":"contact person@"},{"text":"example.org"}]},
 {"role":"model","parts":[{"functionCall":{"name":"lookup","args":{"mail_addr":"person@example.org"}}}]},
 {"role":"user","parts":[{"function_response":{"name":"lookup","response":{"mail":"result@example.org"}}}]}
 ],
 "tools":[{"functionDeclarations":[{"name":"lookup","description":"Ask helper@example.com","parameters":{"type":"OBJECT","properties":{"mail_addr":{"type":"STRING"}}}}]}],
 "toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["lookup"]}},
 "safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH"}],
 "generationConfig":{"temperature":0.2,"responseMimeType":"application/json","thinkingConfig":{"thinkingBudget":128},"stopSequences":["stop@example.com"]}
 }`
	e := NewEngine(nil)
	wire, x, err := e.PrepareGemini([]byte(body), 11, 22, "standard", 4)
	require.NoError(t, err)
	defer x.Close()
	require.True(t, x.jsonOutput)
	require.NotContains(t, string(wire), "@")
	req := gjson.ParseBytes(wire)
	require.Equal(t, "Reply to system@example.com", x.Restore(req.Get("systemInstruction.parts.0.text").Str))
	require.Equal(t, "contact person@example.org", x.Restore(req.Get("contents.0.parts.0.text").Str))
	require.Equal(t, "person@example.org", x.Restore(req.Get("contents.1.parts.0.functionCall.args.mail_addr").Str))
	require.Equal(t, "result@example.org", x.Restore(req.Get("contents.2.parts.0.functionResponse.response.mail").Str))
	require.Equal(t, "STRING", req.Get("tools.0.functionDeclarations.0.parameters.properties.mail_addr.type").Str)
	count, err := e.Prepare("gemini", []byte(`{"generateContentRequest":`+body+`}`), 11, 22)
	require.NoError(t, err)
	defer count.Close()
	require.NotContains(t, string(count.Body), "@")
}

func TestGeminiClosedEnvelope(t *testing.T) {
	e := NewEngine(nil)
	for _, part := range []string{
		`{"fileData":{"fileUri":"https://example.org/a"}}`,
		`{"inlineData":{"mimeType":"image/png","data":"????"}}`,
		`{"text":"ok","thoughtSignature":"opaque"}`,
		`{"text":"ok","text":"bad"}`,
		`{"text":"ok","functionCall":{"name":"x"}}`,
		`{"functionCall":{"name":"x","args":{"api_key":"fake1234567"}}}`,
		`{"text":"Authoriza"},{"text":"tion: Bearer SampleFixture34"}`,
	} {
		_, x, err := e.PrepareGemini([]byte(`{"contents":[{"parts":[`+part+`]}]}`), 1, 2, "standard", 0)
		require.Error(t, err, part)
		require.Nil(t, x)
	}
	for _, field := range []string{`"cachedContent":"cachedContents/foo"`, `"generationConfig":{},"generation_config":{}`, `"tools":[{"urlContext":{}}]`, `"generationConfig":{"opaque":"a"}`} {
		_, err := e.Prepare("gemini", []byte(`{"contents":[{"parts":[{"text":"ok"}]}],`+field+`}`), 1, 2)
		require.ErrorIs(t, err, ErrUnsupported)
	}
}

func TestGeminiInlineMedia(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	img := base64.StdEncoding.EncodeToString(append(buf.Bytes(), []byte("trailing-data")...))
	txt := base64.StdEncoding.EncodeToString([]byte("mail@example.com"))
	body := fmt.Sprintf(`{"contents":[{"parts":[{"inline_data":{"mime_type":"image/png","data":"%s"}},{"inlineData":{"mimeType":"text/plain","data":"%s"}}]}]}`, img, txt)
	x, err := NewEngine(nil).Prepare("gemini", []byte(body), 1, 2)
	require.NoError(t, err)
	defer x.Close()
	parts := gjson.GetBytes(x.Body, "contents.0.parts")
	decoded, err := base64.StdEncoding.DecodeString(parts.Get("0.inlineData.data").Str)
	require.NoError(t, err)
	require.Equal(t, img, parts.Get("0.inlineData.data").Str)
	_, err = png.Decode(bytes.NewReader(decoded))
	require.NoError(t, err)
	text, err := base64.StdEncoding.DecodeString(parts.Get("1.inlineData.data").Str)
	require.NoError(t, err)
	require.Equal(t, "mail@example.com", string(text))
	require.False(t, x.Active())
	require.Equal(t, "mail@example.com", x.Restore(string(text)))
}
func TestGeminiEnhancedAndScoped(t *testing.T) {
	e := NewEngine(func(text string) ([]string, error) {
		if text == "private fixture" {
			return []string{text}, nil
		}
		return nil, nil
	})
	body := []byte(`{"contents":[{"parts":[{"text":"private fixture"}]}]}`)
	first, a, err := e.PrepareGemini(body, 11, 22, "enhanced", 1)
	require.NoError(t, err)
	defer a.Close()
	second, b, err := e.PrepareGemini(body, 11, 23, "enhanced", 1)
	require.NoError(t, err)
	defer b.Close()
	require.NotContains(t, string(first), "private fixture")
	require.NotEqual(t, first, second)
	require.Equal(t, string(body), a.Restore(string(first)))
	require.Equal(t, string(first), b.Restore(string(first)))
}
