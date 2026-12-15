package privacy

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// ClientHeaderAllowed checks protocol metadata against the same deterministic
// rules and tenant terms as text. Never pass client fingerprints to the model.
// A rejected field cannot change client recognition by partial replacement.
func (e *Engine) ClientHeaderAllowed(ctx context.Context, userID int64, value string) bool {
	if e == nil || len(value) > 4096 || !utf8.ValidString(value) || strings.ContainsAny(value, "\r\n\x00") {
		return false
	}
	// Headers have no developer-fixture or documentation exceptions.
	if strings.Contains(value, "@") && mailbox.MatchString(value) {
		return false
	}
	x := &Exchange{values: make(map[string]string)}
	defer x.Close()
	p := scanner{ctx: ctx, x: x, tokens: make(map[string]string), words: e.words[userID]}
	_, err := p.scan(value)
	return err == nil && !x.Active()
}

// ClientScopeID provides a stable, opaque replacement for routing IDs on one
// process. The same raw identifier cannot link accounts, API keys or header kinds.
func (e *Engine) ClientScopeID(userID, keyID int64, field, value string) string {
	mac := hmac.New(sha256.New, e.key[:])
	fmt.Fprintf(mac, "sub2redact/header/v1/%d/%d/%s/", userID, keyID, strings.ToLower(field))
	mac.Write([]byte(value))
	var id uuid.UUID
	copy(id[:], mac.Sum(nil))
	id[6] = id[6]&0x0f | 0x80
	id[8] = id[8]&0x3f | 0x80
	return id.String()
}
