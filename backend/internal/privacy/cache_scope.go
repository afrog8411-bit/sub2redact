package privacy

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// WithDeploymentKey returns a copy. Share the fixed deployment secret, never
// an exchange or its reverse mapping. Keep the root out of the engine.
func (e *Engine) WithDeploymentKey(secret string) (*Engine, error) {
	if e == nil || len(secret) != 64 {
		return nil, ErrUnavailable
	}
	root, err := hex.DecodeString(secret)
	defer clear(root)
	if err != nil {
		return nil, ErrUnavailable
	}
	derived, err := hkdf.Key(sha256.New, root, nil, "sub2redact/privacy/marker-root/v1", 32)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer clear(derived)
	result := *e
	copy(result.key[:], derived)
	return &result, nil
}

// Invalid UTF-8 prefix separates cache keys from all possible marker inputs.
func scopedPromptKey(scope []byte, value string) string {
	mac := hmac.New(sha256.New, scope)
	mac.Write([]byte("\xffprompt-cache/v1\x00"))
	mac.Write([]byte(value))
	return "sr_" + hex.EncodeToString(mac.Sum(nil)[:16])
}
