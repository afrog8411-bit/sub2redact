package config

import (
	"encoding/hex"
	"errors"
)

// The upstream bootstrap default is process-local. A fresh value after every
// restart makes outstanding encrypted jobs and the keyed risk list unusable.
func (t TotpConfig) ValidatePrivacyKey() error {
	if t.EncryptionKeyConfigured && len(t.EncryptionKey) == 64 {
		if _, err := hex.DecodeString(t.EncryptionKey); err == nil {
			return nil
		}
	}
	return errors.New("Sub2Redact needs a fixed TOTP_ENCRYPTION_KEY or totp.encryption_key (32 random bytes, 64 hex characters)")
}
