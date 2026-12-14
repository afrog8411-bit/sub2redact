// Package privacy handles one authenticated Chat request at a time.
package privacy

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
	"github.com/tidwall/gjson"
)

var (
	ErrBlocked     = errors.New("privacy policy blocked content")
	ErrUnsupported = errors.New("unsupported chat envelope")
	modelID        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,199}$`)
)

const MaxChatBytes = 2 << 20
const markerStart = "[[SR:"

// Exchange belongs to one synchronous request. Never put it in a shared pool.
type Exchange struct {
	Body   []byte
	values map[string]string
}

func (x *Exchange) Active() bool { return x != nil && len(x.values) > 0 }
func (x *Exchange) Close()       { clear(x.values); x.Body = nil }
func (x *Exchange) Restore(s string) string {
	if !x.Active() || !strings.Contains(s, markerStart) {
		return s
	}
	var out strings.Builder
	for {
		i := strings.Index(s, markerStart)
		if i < 0 {
			break
		}
		out.WriteString(s[:i])
		s = s[i:]
		const size = len(markerStart) + 32 + 2
		if len(s) >= size {
			if value, ok := x.values[s[:size]]; ok {
				out.WriteString(value)
				s = s[size:]
				continue
			}
		}
		out.WriteString(markerStart)
		s = s[len(markerStart):]
	}
	out.WriteString(s)
	return out.String()
}

type scanner struct {
	tokens map[string]string
	x      *Exchange
	fields int
}

func (p *scanner) scan(text string) (string, error) {
	p.fields++
	if p.fields > 4096 || strings.Contains(text, markerStart) {
		return "", ErrUnsupported
	}
	pos := 0
	err := magpie.Scan(text, func(start, end int, kind string) error {
		switch kind {
		case "EMAIL", "PHONE", "PERSON", "ADDRESS":
		default:
			return ErrBlocked
		}
		if start < pos || end > len(text) || start >= end || end-start > 512 {
			return ErrBlocked
		}
		value := text[start:end]
		token := p.tokens[value]
		if token == "" {
			if len(p.tokens) >= 2048 {
				return ErrBlocked
			}
			var b [16]byte
			rand.Read(b[:])
			token = markerStart + hex.EncodeToString(b[:]) + "]]"
			if _, ok := p.x.values[token]; ok {
				return ErrBlocked
			}
			p.x.values[token] = strings.Clone(value)
			p.tokens[value] = token
		}
		pos = end
		return nil
	})
	if err != nil {
		return "", err
	}
	return text, nil
}

// Reject duplicate keys before different downstream parsers can disagree on
// the value. Only walk the bounded set of objects supported by this pilot.
func object(v gjson.Result) (map[string]gjson.Result, error) {
	if !v.IsObject() {
		return nil, ErrUnsupported
	}
	m := make(map[string]gjson.Result)
	v.ForEach(func(k, v gjson.Result) bool {
		if _, ok := m[k.Str]; ok || len(m) >= 24 {
			m = nil
			return false
		}
		m[k.Str] = v
		return true
	})
	if m == nil {
		return nil, ErrUnsupported
	}
	return m, nil
}
func (p *scanner) content(c gjson.Result) (string, error) {
	if c.Type == gjson.String {
		return p.scan(c.Str)
	}
	if !c.IsArray() {
		return "", ErrUnsupported
	}
	var text strings.Builder
	valid := true
	c.ForEach(func(_, part gjson.Result) bool {
		m, e := object(part)
		if e != nil || len(m) != 2 || m["type"].Str != "text" || m["text"].Type != gjson.String {
			valid = false
			return false
		}
		text.WriteString(m["text"].Str)
		return true
	})
	if !valid || text.Len() == 0 {
		return "", ErrUnsupported
	}
	return p.scan(text.String())
}

type message struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

func (p *scanner) messages(input gjson.Result) ([]message, error) {
	if !input.IsArray() {
		return nil, ErrUnsupported
	}
	var msgs []message
	var err error
	input.ForEach(func(_, v gjson.Result) bool {
		m, e := object(v)
		if e != nil || len(m) != 2 {
			err = ErrUnsupported
			return false
		}
		role := m["role"].Str
		switch role {
		case "user", "assistant", "developer", "system":
		default:
			err = ErrUnsupported
			return false
		}
		s, e := p.content(m["content"])
		if e != nil {
			err = e
			return false
		}
		msg := message{role, s}
		if m["content"].IsArray() {
			msg.Content = []map[string]string{{"type": "text", "text": s}}
		}
		msgs = append(msgs, msg)
		return true
	})
	if err != nil {
		return nil, err
	}
	if len(msgs) == 0 {
		return nil, ErrUnsupported
	}
	// A later message can establish that an earlier numeric ID is a phone.
	// Replace exact matches across this request only, longest values first.
	if len(p.tokens) > 0 {
		keys := make([]string, 0, len(p.tokens))
		for k := range p.tokens {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
		pairs := make([]string, 0, 2*len(keys))
		for _, k := range keys {
			pairs = append(pairs, k, p.tokens[k])
		}
		replace := strings.NewReplacer(pairs...)
		for i, msg := range msgs {
			switch v := msg.Content.(type) {
			case string:
				msgs[i].Content = replace.Replace(v)
			case []map[string]string:
				v[0]["text"] = replace.Replace(v[0]["text"])
			}
		}
	}
	return msgs, nil
}
func PrepareChat(body []byte) (*Exchange, error) {
	if len(body) > MaxChatBytes || !utf8.Valid(body) || !gjson.ValidBytes(body) {
		return nil, ErrUnsupported
	}
	fields, e := object(gjson.ParseBytes(body))
	if e != nil || !modelID.MatchString(fields["model"].Str) {
		return nil, ErrUnsupported
	}
	x := &Exchange{values: make(map[string]string)}
	p := scanner{tokens: make(map[string]string), x: x}
	payload := make(map[string]any, len(fields))
	for k, v := range fields {
		switch k {
		case "messages":
			continue
		case "model":
			if err := magpie.Scan(v.Str, func(int, int, string) error { return ErrBlocked }); err != nil {
				return nil, err
			}
		case "stream":
			if v.Type != gjson.True && v.Type != gjson.False {
				return nil, ErrUnsupported
			}
		case "temperature", "top_p", "n", "max_tokens", "max_completion_tokens", "frequency_penalty", "presence_penalty", "seed":
			if v.Type != gjson.Number {
				return nil, ErrUnsupported
			}
		case "stream_options":
			opts, e := object(v)
			if e != nil || len(opts) != 1 || (opts["include_usage"].Type != gjson.True && opts["include_usage"].Type != gjson.False) {
				return nil, ErrUnsupported
			}
		default:
			return nil, ErrUnsupported
		}
		payload[k] = json.RawMessage(v.Raw)
	}
	msgs, e := p.messages(fields["messages"])
	if e != nil {
		return nil, e
	}
	payload["messages"] = msgs
	x.Body, e = json.Marshal(payload)
	if e != nil || len(x.Body) > MaxChatBytes {
		return nil, ErrUnsupported
	}
	return x, nil
}
