package redact

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// Regression from Magpie v0.1.6462 TestWriteJSONEscapedMatchesEncoder.
// Compare against the Go version used to build this gateway.
func TestJSONEncoderByteParity(t *testing.T) {
	for _, v := range []string{"bad utf8 \xff\xfe\x80 end", "partial utf8 \xe2\x82 end", "字\u2028</>\u2029\x00\n", "a\xff😀\x80\""} {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			t.Fatal(err)
		}
		quoted := strings.TrimSuffix(buf.String(), "\n")
		if jsonEscape(v) != quoted[1:len(quoted)-1] || jsonEscapedLen(v) != len(quoted)-2 {
			t.Error("encoder representation mismatch")
		}
	}
}
