package repository

import (
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

const (
	contentModerationFlaggedHashSetKey = "content_moderation:flagged_hashes"
	contentModerationHashDomain        = "sub2redact/content-moderation/flagged-input/v1"
	contentModerationHashPrefix        = "hmac-sha256:v1:"
)

type contentModerationHashCache struct {
	rdb    *redis.Client
	member func(string) string
}

// ProvideContentModerationHashCache requires a stable key shared by every
// instance. An automatically generated key would strand blocks after restart.
func ProvideContentModerationHashCache(rdb *redis.Client, cfg *config.Config) (service.ContentModerationHashCache, error) {
	var totp config.TotpConfig
	if cfg != nil {
		totp = cfg.Totp
	}
	if err := totp.ValidatePrivacyKey(); err != nil {
		return nil, err
	}
	root, err := hex.DecodeString(totp.EncryptionKey)
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, root, nil, contentModerationHashDomain, sha256.Size)
	clear(root)
	if err != nil {
		return nil, err
	}
	return &contentModerationHashCache{
		rdb: rdb,
		member: func(digest string) string {
			mac := hmac.New(sha256.New, key)
			_, _ = mac.Write([]byte(digest))
			return contentModerationHashPrefix + hex.EncodeToString(mac.Sum(nil))
		},
	}, nil
}

// The gateway and admin API use a canonical SHA-256 digest. Never pass
// arbitrary text or an already-keyed Redis member into the legacy lookup.
func moderationInputDigest(inputHash string) string {
	inputHash = strings.TrimSpace(inputHash)
	if len(inputHash) != sha256.Size*2 {
		return ""
	}
	if _, err := hex.DecodeString(inputHash); err != nil {
		return ""
	}
	return strings.ToLower(inputHash)
}

func (c *contentModerationHashCache) RecordFlaggedInputHash(ctx context.Context, inputHash string) error {
	inputHash = moderationInputDigest(inputHash)
	if c == nil || c.rdb == nil || inputHash == "" {
		return nil
	}
	// Retain existing blocks without counting them twice. Only the keyed
	// member goes into SADD, including the Redis append-only log.
	legacy, err := c.rdb.SIsMember(ctx, contentModerationFlaggedHashSetKey, inputHash).Result()
	if err != nil || legacy {
		return err
	}
	return c.rdb.SAdd(ctx, contentModerationFlaggedHashSetKey, c.member(inputHash)).Err()
}

func (c *contentModerationHashCache) HasFlaggedInputHash(ctx context.Context, inputHash string) (bool, error) {
	inputHash = moderationInputDigest(inputHash)
	if c == nil || c.rdb == nil || inputHash == "" {
		return false, nil
	}
	// Two reads in one round trip also work on Redis 6.0 (before SMISMEMBER).
	pipe := c.rdb.Pipeline()
	current := pipe.SIsMember(ctx, contentModerationFlaggedHashSetKey, c.member(inputHash))
	legacy := pipe.SIsMember(ctx, contentModerationFlaggedHashSetKey, inputHash)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, err
	}
	return current.Val() || legacy.Val(), nil
}

func (c *contentModerationHashCache) DeleteFlaggedInputHash(ctx context.Context, inputHash string) (bool, error) {
	inputHash = moderationInputDigest(inputHash)
	if c == nil || c.rdb == nil || inputHash == "" {
		return false, nil
	}
	// Avoid appending a bare digest to the AOF when deleting a keyed block.
	legacy, err := c.rdb.SIsMember(ctx, contentModerationFlaggedHashSetKey, inputHash).Result()
	if err != nil {
		return false, err
	}
	members := []any{c.member(inputHash)}
	if legacy {
		members = append(members, inputHash)
	}
	deleted, err := c.rdb.SRem(ctx, contentModerationFlaggedHashSetKey, members...).Result()
	if err != nil {
		return false, err
	}
	return deleted > 0, nil
}

func (c *contentModerationHashCache) ClearFlaggedInputHashes(ctx context.Context) (int64, error) {
	if c == nil || c.rdb == nil {
		return 0, nil
	}
	deleted, err := c.rdb.SCard(ctx, contentModerationFlaggedHashSetKey).Result()
	if err != nil {
		return 0, err
	}
	if deleted == 0 {
		return 0, nil
	}
	if err := c.rdb.Del(ctx, contentModerationFlaggedHashSetKey).Err(); err != nil {
		return 0, err
	}
	return deleted, nil
}

func (c *contentModerationHashCache) CountFlaggedInputHashes(ctx context.Context) (int64, error) {
	if c == nil || c.rdb == nil {
		return 0, nil
	}
	return c.rdb.SCard(ctx, contentModerationFlaggedHashSetKey).Result()
}
