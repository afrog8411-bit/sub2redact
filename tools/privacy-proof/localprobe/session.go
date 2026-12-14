// Package localprobe tests a single plaintext field. No production routes use it.
package localprobe

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/yetone/magpie/internal/redact"
	"strings"
)

const prefix = "[[SR:"

var deny = errors.New("unsupported or sensitive input")

type exchange struct {
	wire   string
	values map[string]string
}

func prepare(text string, words []string) (*exchange, error) {
	if strings.Contains(text, prefix) {
		return nil, deny
	}
	hits := redact.Places(text, redact.Options{Secrets: true, Personal: true, Words: words})
	x := &exchange{values: make(map[string]string)}
	var out strings.Builder
	pos := 0
	for _, hit := range hits {
		switch hit.Hit.Kind {
		case "EMAIL", "PHONE", "TERM":
		default:
			return nil, deny
		}
		if hit.Start < pos || hit.End > len(text) || hit.End <= hit.Start {
			return nil, deny
		}
		var nonce [16]byte
		rand.Read(nonce[:])
		token := prefix + hex.EncodeToString(nonce[:]) + "]]"
		if _, ok := x.values[token]; ok {
			return nil, deny
		}
		x.values[token] = text[hit.Start:hit.End]
		out.WriteString(text[pos:hit.Start])
		out.WriteString(token)
		pos = hit.End
	}
	out.WriteString(text[pos:])
	x.wire = out.String()
	return x, nil
}
func (x *exchange) restore(s string) string {
	var out strings.Builder
	for {
		i := strings.Index(s, prefix)
		if i < 0 {
			break
		}
		out.WriteString(s[:i])
		s = s[i:]
		const size = len(prefix) + 32 + 2
		if len(s) >= size {
			if value, ok := x.values[s[:size]]; ok {
				out.WriteString(value)
				s = s[size:]
				continue
			}
		}
		out.WriteString(prefix)
		s = s[len(prefix):]
	}
	out.WriteString(s)
	return out.String()
}
func (x *exchange) close() { clear(x.values); x.wire = "" }
