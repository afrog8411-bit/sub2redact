// Package privacy handles one authenticated text request at a time.
package privacy

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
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
const markerStart = "{{"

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
		if size := markerLen(s); size > 0 {
			if value, ok := x.values[s[:size]]; ok {
				out.WriteString(value)
				s = s[size:]
				continue
			}
		}
		out.WriteByte(s[0])
		s = s[1:]
	}
	out.WriteString(s)
	return out.String()
}

type scanner struct {
	ocr       *imageScan
	ctx       context.Context
	tokens    map[string]string
	x         *Exchange
	fields    int
	scope     []byte
	detect    contextDetector
	seen      map[string]bool
	scanned   int
	words     []string
	policy    scopedRules
	wholeOnly map[string]bool
}

func (p *scanner) scan(text string) (string, error) {
	if p.ctx != nil && p.ctx.Err() != nil {
		return "", ErrUnavailable
	}
	p.fields++
	if p.fields > 4096 || containsMarker(text) {
		return "", ErrUnsupported
	}
	if hasCredentialLiteral(text) {
		return "", ErrBlocked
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
		if err := p.rememberKind(kind, text[start:end]); err != nil {
			return err
		}
		pos = end
		return nil
	})
	if err != nil {
		return "", err
	}
	if err := p.scanScoped(text); err != nil {
		return "", err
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
			if err := p.rememberKind(modelKind(p.ctx, v), v); err != nil {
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

// Each instance owns its scope key and optional offline detector.
// Stable tokens help prefix reuse. Only the current exchange can restore them.
type Engine struct {
	key      [32]byte
	words    map[int64][]string
	policies map[int64]scopedRules
	detect   contextDetector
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
	return p.storeToken("TERM", value)
}
func (p *scanner) rememberKind(kind, value string) error {
	delete(p.wholeOnly, value)
	return p.storeToken(kind, value)
}
func (p *scanner) storeToken(kind, value string) error {
	if p.tokens[value] != "" {
		return nil
	}
	if value == "" || len(value) > 512 || len(p.tokens) >= 2048 {
		return ErrBlocked
	}
	scope := p.scope
	if len(scope) == 0 {
		scope = make([]byte, 32)
		rand.Read(scope)
	}
	token := magpie.ScopedTag(scope, kind, value)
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
	p, err := e.newScanner(ctx, protocol, len(body), userID, keyID, mode, version)
	if err != nil {
		return nil, err
	}
	x := p.x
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

func (e *Engine) newScanner(ctx context.Context, protocol string, bodySize int, userID, keyID int64, mode string, version int64) (*scanner, error) {
	if ctx.Err() != nil || e == nil || version < 0 || (mode != "standard" && mode != "enhanced") || (mode == "enhanced" && e.detect == nil) {
		return nil, ErrUnavailable
	}
	x := &Exchange{Protocol: protocol, values: make(map[string]string)}
	p := scanner{ctx: ctx, x: x, tokens: make(map[string]string), words: e.words[userID], policy: e.policies[userID]}
	if mode == "enhanced" {
		p.ctx = withGuardBudget(ctx, bodySize)
		p.detect = e.detect
		p.seen = make(map[string]bool)
	}
	if userID > 0 && keyID > 0 {
		h := hmac.New(sha256.New, e.key[:])
		fmt.Fprintf(h, "privacy-v2/%s/%d/%d/%s/%d", ProtocolFamily(protocol), userID, keyID, mode, version)
		p.scope = h.Sum(nil)
	}
	if p.detect != nil {
		p.ctx = withMemoScope(p.ctx, p.scope)
		p.ctx = context.WithValue(p.ctx, modelKindsKey{}, map[string]string{})
	}
	if ctx.Value(ocrPolicyKey{}) == true {
		p.ocr = &imageScan{memo: make(map[[32]byte]checkedImage), used: make(map[string]string), run: magpie.ScopedImageMask(p.scope)}
	}
	return &p, nil
}
