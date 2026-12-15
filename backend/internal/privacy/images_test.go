package privacy

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPrepareImagePolicy(t *testing.T) {
	const prompt = "draw OrchardProject for me@example.com"
	e := NewEngine(func(s string) ([]string, error) {
		require.Equal(t, prompt, s)
		return []string{"OrchardProject"}, nil
	})
	body := []byte(`{"model":"gpt-image-2.6-flare","prompt":"` + prompt + `","user":"private-tag","n":2,"stream":true,"quality":"high","size":"1536x1024","output_format":"jpeg","output_compression":90,"partial_images":1}`)
	for _, mode := range []string{"standard", "enhanced"} {
		if mode == "standard" {
			e.words = map[int64][]string{1: {"OrchardProject"}}
		} else {
			e.words = nil
		}
		clean, ct, x, err := e.PrepareImageContext(context.Background(), body, "application/json; charset=utf-8", "image_generation", 1, 2, mode, 3)
		require.NoError(t, err)
		require.Equal(t, "application/json", ct)
		require.Equal(t, clean, x.Body)
		for _, value := range []string{"OrchardProject", "me@example.com", "private-tag"} {
			require.NotContains(t, string(clean), value)
		}
		got := gjson.ParseBytes(clean)
		require.Equal(t, prompt, x.Restore(got.Get("prompt").Str))
		require.Equal(t, gjson.True, got.Get("stream").Type)
		require.Equal(t, gjson.Number, got.Get("n").Type)
		require.Equal(t, "90", got.Get("output_compression").Raw)
		x.Close()
	}
}

func TestPrepareImageReject(t *testing.T) {
	e := NewEngine(nil)
	for _, tc := range []struct {
		protocol, body string
		want           error
	}{
		{"image_generation", `{"prompt":"Authorization: Bearer SampleFixture34"}`, ErrBlocked},
		{"image_generation", `{"prompt":"draw","prompt":"draw2"}`, ErrUnsupported},
		{"image_generation", `{"prompt":"draw","extra":"private"}`, ErrUnsupported},
		{"image_generation", `{"prompt":"draw","model":"gpt-image-2-private"}`, ErrUnsupported},
		{"image_generation", `{"prompt":"draw","quality":"private"}`, ErrUnsupported},
		{"image_generation", `{"prompt":"draw","n":"1"}`, ErrUnsupported},
		{"image_generation", `{"prompt":"draw","stream":"true"}`, ErrUnsupported},
		{"image_edit", `{"prompt":"draw"}`, ErrUnsupported},
		{"image_edit", `{"prompt":"draw","image":"data:image/png;base64,!!!!"}`, ErrUnsupported},
		{"image_edit", `{"prompt":"draw","image":"https://127.0.0.1/test.png"}`, ErrUnsupported},
		{"image_edit", `{"prompt":"draw","image":{"url":"https://example.com/x.png","extra":"private"}}`, ErrUnsupported},
		{"image_edit", `{"prompt":"draw","image":"http://example.com/x.png"}`, ErrUnsupported},
		{"image_edit", `{"prompt":"draw","images":[{"image_url":"https://user:pass@example.com/x.png"}]}`, ErrUnsupported},
		{"image_edit", `{"prompt":"draw","images":[{"file_id":"secret"}]}`, ErrUnsupported},
	} {
		data, ct, x, err := e.PrepareImageContext(context.Background(), []byte(tc.body), "application/json", tc.protocol, 1, 2, "standard", 0)
		require.ErrorIs(t, err, tc.want, tc.body)
		require.Nil(t, x)
		require.Empty(t, data)
		require.Empty(t, ct)
	}
}

func TestPrepareImageEdit(t *testing.T) {
	var img bytes.Buffer
	require.NoError(t, png.Encode(&img, image.NewNRGBA(image.Rect(0, 0, 8, 8))))
	e := NewEngine(nil)
	img.WriteString("trailing metadata")
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(img.Bytes())
	for _, suffix := range []string{
		`"image":"` + url + `","mask":{"image_url":"` + url + `"}`,
		`"images":[{"image_url":"` + url + `"}],"mask":"` + url + `"`,
		`"image":"https://example.invalid/x.png?x=1&y=2"`,
		`"image":[{"url":"https://example.invalid/x.webp"}],"markup":"https://example.invalid/y.jpg"`,
	} {
		b, _, x, err := e.PrepareImageContext(context.Background(), []byte(`{"prompt":"draw for me@example.com",`+suffix+`}`), "application/json", "image_edit", 1, 2, "standard", 0)
		require.NoError(t, err)
		masked := gjson.GetBytes(b, "prompt")
		require.NotContains(t, masked.Str, "me@example.com")
		require.Equal(t, "draw for me@example.com", x.Restore(masked.Str))
		require.JSONEq(t, `{"prompt":`+masked.Raw+`,`+suffix+`}`, string(b))
		x.Close()
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	require.NoError(t, w.SetBoundary("private-boundary"))
	require.NoError(t, w.WriteField("prompt", "draw for me@example.com"))
	require.NoError(t, w.WriteField("n", "2"))
	require.NoError(t, w.WriteField("user", "private-user"))
	for _, name := range []string{"image[]", "image[]", "mask"} {
		part, err := w.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {`form-data; name="` + name + `"; filename="private-参考图.jpg"`},
			"X-Metadata":          {"private-header"},
			"Content-Type":        {"image/jpeg"},
		})
		require.NoError(t, err)
		_, err = part.Write(img.Bytes())
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	b, ct, x, err := e.PrepareImageContext(context.Background(), buf.Bytes(), w.FormDataContentType(), "image_edit", 1, 2, "standard", 0)
	require.NoError(t, err)
	defer x.Close()
	require.NotContains(t, ct, "private")
	require.NotContains(t, string(b), "private-header")
	require.NotContains(t, string(b), "private-user")
	require.NotContains(t, string(b), "me@example.com")
	_, params, err := mime.ParseMediaType(ct)
	require.NoError(t, err)
	rd := multipart.NewReader(bytes.NewReader(b), params["boundary"])
	counts := map[string]int{}
	for {
		part, err := rd.NextPart()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		counts[part.FormName()]++
		if part.FileName() != "" {
			require.Equal(t, "private-参考图.jpg", part.FileName())
			require.Equal(t, "image/jpeg", part.Header.Get("Content-Type"))
			data, err := io.ReadAll(part)
			require.NoError(t, err)
			require.Equal(t, img.Bytes(), data)
		}
	}
	require.Equal(t, map[string]int{"image[]": 2, "mask": 1, "prompt": 1, "n": 1}, counts)
}

func TestPrepareImageFormFields(t *testing.T) {
	e := NewEngine(nil)
	for _, tc := range []struct {
		name, value string
		want        error
	}{
		{"stream", "false", nil},
		{"extra", "secret", ErrUnsupported},
		{"prompt", "duplicate", ErrUnsupported},
		{"user", "Authorization: Bearer SampleFixture34", ErrBlocked},
		{"mask", "https://example.com", ErrUnsupported},
	} {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		require.NoError(t, w.WriteField("prompt", "paint me@example.com"))
		require.NoError(t, w.WriteField(tc.name, tc.value))
		require.NoError(t, w.Close())
		clean, _, x, err := e.PrepareImageContext(context.Background(), buf.Bytes(), w.FormDataContentType(), "image_generation", 1, 2, "standard", 0)
		require.ErrorIs(t, err, tc.want)
		if tc.want != nil {
			require.Nil(t, x)
			require.Empty(t, clean)
		} else {
			require.NotContains(t, string(clean), "me@example.com")
			require.Contains(t, string(clean), "false")
			x.Close()
		}
	}
}
