package privacy

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestMagpieTagParity(t *testing.T) {
	// Pinned v0.1.6462 Mask output with a synthetic key and isolated process.
	require.Equal(t, "{{EMAIL_2z3e4efj}}", magpie.ScopedTag(bytes.Repeat([]byte{0xa5}, 32), "EMAIL", "probe0000@qq.com"))
	for _, kind := range []string{"EMAIL", "PHONE", "PERSON", "ADDRESS", "TERM"} {
		tag := magpie.ScopedTag([]byte("test scope"), kind, "fixed")
		require.Equal(t, len(tag), markerLen(tag+" more"))
		require.False(t, markerPrefix(tag))
		for i := 1; i < len(tag); i++ {
			require.True(t, markerPrefix(tag[:i]))
		}
		require.True(t, containsMarker("x{"+tag))
	}
}

func TestMagpieTemplateAndReplayBoundaries(t *testing.T) {
	e := NewEngine(nil)
	e.words = map[int64][]string{17: {"Project Dawn"}}
	const text = "Hello {{name}}, {{ user.email }} Project Dawn 邮箱：probe0000@qq.com"
	x, err := e.Prepare("responses", []byte(`{"model":"m","input":"`+text+`"}`), 17, 1)
	require.NoError(t, err)
	defer x.Close()
	out := gjson.GetBytes(x.Body, "input").Str
	require.Contains(t, out, "{{TERM_")
	require.Contains(t, out, "{{EMAIL_")
	require.Contains(t, out, "{{ user.email }}")
	require.Equal(t, text, x.Restore(out))
	for tag := range x.values {
		require.Equal(t, strings.ToUpper(tag), x.Restore(strings.ToUpper(tag)))
		_, err = e.Prepare("responses", []byte(`{"model":"m","input":"`+tag+`"}`), 17, 1)
		require.ErrorIs(t, err, ErrUnsupported)
	}
}
