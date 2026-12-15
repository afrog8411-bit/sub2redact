package privacy

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func attachmentFixture(t *testing.T, protocol, content string) (*Exchange, error) {
	t.Helper()
	switch protocol {
	case "chat":
		return nativeFixture(t, protocol, `{"model":"m","messages":[{"role":"user","content":[`+content+`]}]}`)
	case "responses", "input_tokens":
		return nativeFixture(t, protocol, `{"model":"m","input":[{"role":"user","content":[`+content+`]}]}`)
	case "count_tokens":
		return nativeFixture(t, protocol, `{"model":"m","messages":[{"role":"user","content":[`+content+`]}]}`)
	default:
		return nativeFixture(t, protocol, `{"model":"m","max_tokens":10,"messages":[{"role":"user","content":[`+content+`]}]}`)
	}
}

func TestNativeInlineImages(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3, 2))))
	b.WriteString("metadata@outlook.com")
	data := base64.StdEncoding.EncodeToString(b.Bytes())
	for _, tc := range []struct{ protocol, content, path string }{
		{"chat", `{"type":"image_url","image_url":{"url":"data:image/png;base64,%s","detail":"high"}},{"type":"text","text":"probe@"},{"type":"text","text":"outlook.com"}`, "messages.0.content.0.image_url.url"},
		{"responses", `{"type":"input_text","text":"probe@outlook.com"},{"type":"input_image","image_url":"data:image/png;base64,%s","detail":"low"}`, "input.0.content.1.image_url"},
		{"messages", `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"%s"},"cache_control":{"type":"ephemeral"}},{"type":"text","text":"probe@outlook.com"}`, "messages.0.content.0.source.data"},
	} {
		x, err := attachmentFixture(t, tc.protocol, fmt.Sprintf(tc.content, data))
		require.NoError(t, err, tc.protocol)
		require.True(t, x.Active())
		require.NotContains(t, string(x.Body), "outlook")
		s := gjson.GetBytes(x.Body, tc.path).Str
		if tc.protocol != "messages" {
			require.True(t, strings.HasPrefix(s, "data:image/png;base64,"))
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, "data:image/png;base64,"))
		require.NoError(t, err)
		require.Equal(t, b.Bytes(), raw)
		img, err := png.Decode(bytes.NewReader(raw))
		require.NoError(t, err)
		require.Equal(t, image.Rect(0, 0, 3, 2), img.Bounds())
	}
}

func TestNativeInlineDocuments(t *testing.T) {
	for _, tc := range []struct{ protocol, content, path, prefix string }{
		{"chat", `{"type":"file","file":{"filename":"a.txt","file_data":"%s"}}`, "messages.0.content.0.file.file_data", ""},
		{"responses", `{"type":"input_file","filename":"a.txt","file_data":"data:text/plain;base64,%s"}`, "input.0.content.0.file_data", "data:text/plain;base64,"},
		{"messages", `{"type":"document","title":"a.txt","source":{"type":"text","media_type":"text/plain","data":"%s"}}`, "messages.0.content.0.source.data", ""},
	} {
		for _, text := range []string{"probe@outlook.com", "Bearer SampleFixture34"} {
			data := text
			if tc.protocol != "messages" {
				data = base64.StdEncoding.EncodeToString([]byte(text))
			}
			x, err := attachmentFixture(t, tc.protocol, fmt.Sprintf(tc.content, data))
			require.NoError(t, err)
			masked := gjson.GetBytes(x.Body, tc.path).Str
			if tc.protocol != "messages" {
				require.True(t, strings.HasPrefix(masked, tc.prefix))
				raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(masked, tc.prefix))
				require.NoError(t, err)
				masked = string(raw)
			}
			require.Equal(t, text, masked)
			require.False(t, x.Active())
			require.Equal(t, text, x.Restore(masked))
		}
	}
}

func TestNativeOpaqueReferences(t *testing.T) {
	for _, content := range []string{
		`{"type":"input_file","filename":"a.pdf","file_data":"data:application/pdf;base64,JVBERi0="}`,
		`{"type":"input_image","image_url":"https://example.org/photo.png"}`,
		`{"type":"input_file","file_url":"https://example.org/notes.pdf"}`,
	} {
		x, err := attachmentFixture(t, "responses", content)
		require.NoError(t, err)
		require.JSONEq(t, content, gjson.GetBytes(x.Body, "input.0.content.0").Raw)
		require.False(t, x.Active())
	}
}

func TestNativeAttachmentRejections(t *testing.T) {
	const file = `{"type":"input_file","filename":"a.txt","file_data":"YWJj"}`
	for _, content := range []string{
		`{"type":"input_image","image_url":"http://localhost/photo.png"}`,
		`{"type":"input_file","file_id":"file-a"}`,
		`{"type":"input_file","file_url":"https://example.org/a","file_data":"YWJj"}`,
		strings.Replace(file, "YWJj", "??", 1), strings.Repeat(file+",", 16) + file,
	} {
		x, err := attachmentFixture(t, "responses", content)
		require.ErrorIs(t, err, ErrUnsupported)
		require.Nil(t, x.Body)
	}
}
func TestNativeAttachmentBudget(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	b.Write(make([]byte, MaxChatBytes))
	imageBlock := `{"type":"input_image","image_url":"data:image/png;base64,` + base64.StdEncoding.EncodeToString(b.Bytes()) + `"}`
	x, err := attachmentFixture(t, "responses", imageBlock)
	require.NoError(t, err)
	require.Greater(t, len(x.Body), MaxChatBytes)
	for _, content := range []string{
		`{"type":"input_text","text":"` + strings.Repeat("a", MaxChatBytes+1) + `"}`,
		imageBlock + strings.Repeat(" ", MaxChatBytes),
	} {
		x, err = attachmentFixture(t, "responses", content)
		require.ErrorIs(t, err, ErrUnsupported)
		require.Nil(t, x.Body)
	}
}
