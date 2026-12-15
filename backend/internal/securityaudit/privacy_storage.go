package securityaudit

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/redis/go-redis/v9"
)

// AuditProtection is injected into both repositories for all gateway jobs,
// including workers that no longer have the original HTTP context.
type AuditProtection struct {
	payload cipher.AEAD
	hashKey []byte
}

func ProvideAuditProtection(cfg *config.Config) (*AuditProtection, error) {
	if cfg == nil {
		return nil, errors.New("missing audit settings")
	}
	if err := cfg.Totp.ValidatePrivacyKey(); err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(cfg.Totp.EncryptionKey)
	if err != nil || len(key) != 32 {
		return nil, errors.New("invalid audit root key")
	}
	return auditProtection(key)
}

func auditProtection(key []byte) (*AuditProtection, error) {
	derive := func(domain string) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte("sub2redact/prompt-audit/v1/" + domain))
		return mac.Sum(nil)
	}
	block, err := aes.NewCipher(derive("queue"))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &AuditProtection{payload: aead, hashKey: derive("snapshot")}, nil
}

// For single-process users without a configured deployment key. A fresh
// instance cannot decrypt jobs from an older instance. No plaintext fallback.
func localAuditProtection() *AuditProtection {
	var key [32]byte
	rand.Read(key[:])
	p, err := auditProtection(key[:])
	if err != nil {
		panic("cannot initialize audit cipher")
	}
	return p
}

func ProvideAuditPayloadStore(client *redis.Client, protection *AuditProtection) *RedisPayloadStore {
	if protection == nil {
		panic("missing audit cipher")
	}
	return &RedisPayloadStore{client: client, cipher: protection.payload}
}

func ProvideAuditRepository(db *sql.DB, protection *AuditProtection) *PostgreSQLRepository {
	if protection == nil {
		panic("missing audit protection")
	}
	repo := NewPostgreSQLRepository(db)
	repo.protection = protection
	return repo
}

func (r *PostgreSQLRepository) storageSnapshot(snapshot PromptSnapshot, initial bool) PromptSnapshot {
	snapshot = snapshot.Redacted()
	if r.protection == nil {
		return snapshot
	}
	snapshot.FullPrompt = ""
	snapshot.RedactedPreview = ""
	snapshot.UsernameSnapshot = ""
	snapshot.UserEmailSnapshot = ""
	snapshot.APIKeyNameSnapshot = ""
	snapshot.GroupName = ""
	if initial {
		// The async completion path reuses the scoped digest from the job row.
		mac := hmac.New(sha256.New, r.protection.hashKey)
		fmt.Fprintf(mac, "%d/%d/%s", snapshot.UserID, snapshot.APIKeyID, snapshot.PromptHash)
		snapshot.PromptHash = hex.EncodeToString(mac.Sum(nil))
	}
	return snapshot
}

func (r *PostgreSQLRepository) storageResult(result *NormalizedResult) *NormalizedResult {
	if r.protection == nil {
		return result
	}
	safe := *result
	safe.ScannerEvidence = nil
	safe.UnknownCategories = nil
	return &safe
}
