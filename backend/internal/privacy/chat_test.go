package privacy

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestChatPrivacy(t *testing.T) {
	const body = `{"model":"fixture","stream":true,"messages":[{"role":"system","content":"Email: probe@outlook.com"},{"role":"user","content":[{"type":"text","text":"Email: probe@outlook.com"}]}]}`
	a, err := PrepareChat([]byte(body))
	require.NoError(t, err)
	defer a.Close()
	require.NotContains(t, string(a.Body), "probe@outlook.com")
	s := gjson.GetBytes(a.Body, "messages.0.content").String()
	require.Equal(t, s, gjson.GetBytes(a.Body, "messages.1.content.0.text").String())
	require.Equal(t, "Email: probe@outlook.com", a.Restore(s))
	b, err := PrepareChat([]byte(body))
	require.NoError(t, err)
	defer b.Close()
	require.Equal(t, s, b.Restore(s))
	a.Close()
	require.Equal(t, s, a.Restore(s))
}
func TestRejectUnverifiedFields(t *testing.T) {
	for _, body := range []string{`{"model":"m","messages":[],"messages":[]}`, `{"model":"m","messages":[{"role":"user","content":"x","content":"z"}]}`, `{"model":"m","messages":[{"role":"user","content":"x"}],"metadata":{"key":"value"}}`, `{"model":"m","messages":[{"role":"user","content":[{"type":"image_url"}]}]}`, `{"model":"m","messages":[{"role":"user","content":"x"}],"temperature":"probe@outlook.com"}`, `{"model":"m","messages":[{"role":"user","content":"[[SR:bad]]"}]}`} {
		x, err := PrepareChat([]byte(body))
		require.Error(t, err)
		require.Nil(t, x)
	}
}
func TestBlockSecret(t *testing.T) {
	x, err := PrepareChat([]byte(`{"model":"fixture","messages":[{"role":"user","content":"API_KEY=sk-` + strings.Repeat("xy"+"7q29Qz", 5) + `"}]}`))
	require.True(t, errors.Is(err, ErrBlocked))
	require.Nil(t, x)
}

func TestPrivacyRepeatedPhone(t *testing.T) {
	for _, content := range []string{`{"role":"user","content":"order_id=13800138000"},{"role":"user","content":"电话：13800138000"}`, `{"role":"user","content":"电话：13800138000"},{"role":"user","content":"order_id=13800138000"}`} {
		x, err := PrepareChat([]byte(`{"model":"m","messages":[` + content + `]}`))
		require.NoError(t, err)
		require.NotContains(t, string(x.Body), "13800138000")
		x.Close()
	}
}

func TestPrivacyStandaloneOrderID(t *testing.T) {
	x, err := PrepareChat([]byte(`{"model":"m","messages":[{"role":"user","content":"order_id=13800138000"}]}`))
	require.NoError(t, err)
	defer x.Close()
	require.Contains(t, string(x.Body), "13800138000")
	require.False(t, x.Active())
}
func BenchmarkPrivacyChat(b *testing.B) {
	for _, size := range []int{4, 32, 128} {
		b.Run(fmt.Sprintf("%dKiB", size), func(b *testing.B) {
			const code = "func f(x int) int {return x + 1} "
			input := []byte(`{"model":"fixture","messages":[{"role":"user","content":"` + strings.Repeat(code, 1024*size/len(code)) + ` Email: probe@outlook.com"}]}`)
			b.ReportAllocs()
			b.SetBytes(int64(len(input)))
			for b.Loop() {
				x, err := PrepareChat(input)
				if err != nil {
					b.Fatal(err)
				}
				output := x.Restore(gjson.GetBytes(x.Body, "messages.0.content").String())
				x.Close()
				if !strings.HasSuffix(output, "probe@outlook.com") {
					b.Fatal("missing restored suffix")
				}
			}
		})
	}
}
