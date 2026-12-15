// Package privacy handles one authenticated text request at a time.
package privacy

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
	"github.com/tidwall/gjson"
)

var (
	ErrUnavailable = errors.New("privacy engine unavailable")
	ErrBlocked     = errors.New("privacy policy blocked content")
	ErrUnsupported = errors.New("unsupported text envelope")
	modelID        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,199}$`)
)

const MaxChatBytes = 2 << 20
const markerStart = "[[SR:"

// Exchange belongs to one synchronous request. Never put it in a shared pool.
type Exchange struct {
	Body       []byte
	Protocol   string
	jsonOutput bool
	values     map[string]string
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
	ctx     context.Context
	tokens  map[string]string
	x       *Exchange
	fields  int
	scope   []byte
	detect  contextDetector
	seen    map[string]bool
	scanned int
	words   []string
}

func (p *scanner) scan(text string) (string, error) {
	if p.ctx != nil && p.ctx.Err() != nil {
		return "", ErrUnavailable
	}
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
		if err := p.remember(text[start:end]); err != nil {
			return err
		}
		pos = end
		return nil
	})
	if err != nil {
		return "", err
	}
	for _, term := range p.words {
		if strings.Contains(text, term) {
			if err := p.remember(term); err != nil {
				return "", err
			}
		}
	}
	if err := p.contacts(text); err != nil {
		return "", err
	}
	if p.detect != nil && text != "" && !p.seen[text] {
		p.scanned += len(text)
		if p.scanned > maxGuardText || len(p.seen) >= 64 {
			return "", ErrUnavailable
		}
		p.seen[text] = true
		if p.ctx != nil && p.ctx.Err() != nil {
			return "", ErrUnavailable
		}
		values, e := p.detect(p.ctx, text)
		if p.ctx != nil && p.ctx.Err() != nil {
			return "", ErrUnavailable
		}
		if e != nil {
			return "", e
		}
		for _, v := range values {
			if !strings.Contains(text, v) {
				return "", ErrUnavailable
			}
			if err := p.remember(v); err != nil {
				return "", err
			}
		}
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

// Engine shares only a random process key and an optional offline detector.
// Stable tokens help prefix reuse. Only the current exchange can restore them.
type Engine struct {
	key    [32]byte
	words  map[int64][]string
	detect contextDetector
}

func NewEngine(detect func(string) ([]string, error)) *Engine {
	e := &Engine{}
	if detect != nil {
		e.detect = func(_ context.Context, s string) ([]string, error) { return detect(s) }
	}
	rand.Read(e.key[:])
	return e
}
func (x *Exchange) Count() int { return len(x.values) }
func (p *scanner) remember(value string) error {
	if p.tokens[value] != "" {
		return nil
	}
	if value == "" || len(value) > 512 || len(p.tokens) >= 2048 {
		return ErrBlocked
	}
	var tag [16]byte
	if len(p.scope) > 0 {
		h := hmac.New(sha256.New, p.scope)
		h.Write([]byte(value))
		copy(tag[:], h.Sum(nil))
	} else {
		rand.Read(tag[:])
	}
	token := markerStart + hex.EncodeToString(tag[:]) + "]]"
	if _, ok := p.x.values[token]; ok {
		return ErrBlocked
	}
	p.x.values[token] = strings.Clone(value)
	p.tokens[value] = token
	return nil
}
func (e *Engine) Prepare(protocol string, body []byte, userID, keyID int64) (*Exchange, error) {
	return e.PrepareContext(context.Background(), protocol, body, userID, keyID)
}
func (e *Engine) PrepareContext(ctx context.Context, protocol string, body []byte, userID, keyID int64) (*Exchange, error) {
	mode := "standard"
	if e != nil && e.detect != nil {
		mode = "enhanced"
	}
	return e.PreparePolicyContext(ctx, protocol, body, userID, keyID, mode, 0)
}
func (e *Engine) PreparePolicy(protocol string, body []byte, userID, keyID int64, mode string, version int64) (*Exchange, error) {
	return e.PreparePolicyContext(context.Background(), protocol, body, userID, keyID, mode, version)
}
func (e *Engine) PreparePolicyContext(ctx context.Context, protocol string, body []byte, userID, keyID int64, mode string, version int64) (*Exchange, error) {
	if ctx.Err() != nil || e == nil || version < 0 || (mode != "standard" && mode != "enhanced") || (mode == "enhanced" && e.detect == nil) {
		return nil, ErrUnavailable
	}
	x := &Exchange{Protocol: protocol, values: make(map[string]string)}
	p := scanner{ctx: ctx, x: x, tokens: make(map[string]string), words: e.words[userID]}
	if mode == "enhanced" {
		p.detect = e.detect
		p.seen = make(map[string]bool)
	}
	if userID > 0 && keyID > 0 {
		h := hmac.New(sha256.New, e.key[:])
		fmt.Fprintf(h, "privacy-v2/%s/%d/%d/%s/%d", ProtocolFamily(protocol), userID, keyID, mode, version)
		p.scope = h.Sum(nil)
	}
	if err := p.native(protocol, body); err != nil {
		x.Close()
		return nil, err
	}
	if ctx.Err() != nil {
		x.Close()
		return nil, ErrUnavailable
	}
	return x, nil
}
func PrepareChat(body []byte) (*Exchange, error) { return NewEngine(nil).Prepare("chat", body, 0, 0) }
