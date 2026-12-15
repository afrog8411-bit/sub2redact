package securityaudit

import (
	"context"
	"crypto/cipher"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

type PayloadStore interface {
	Set(ctx context.Context, jobID int64, scanText string, ttl time.Duration) error
	Get(ctx context.Context, jobID int64) (string, error)
	Delete(ctx context.Context, jobID int64) error
	Ping(ctx context.Context) error
}

type RedisPayloadStore struct {
	cipher cipher.AEAD
	client *redis.Client
}

func NewRedisPayloadStore(client *redis.Client) *RedisPayloadStore {
	return ProvideAuditPayloadStore(client, localAuditProtection())
}

func (s *RedisPayloadStore) Set(ctx context.Context, jobID int64, scanText string, ttl time.Duration) error {
	if s == nil || s.client == nil {
		return fmt.Errorf("prompt audit payload store unavailable")
	}
	if jobID <= 0 || scanText == "" {
		return fmt.Errorf("prompt audit payload input invalid")
	}
	if ttl <= 0 || ttl > DefaultPayloadTTL {
		ttl = DefaultPayloadTTL
	}
	if s.cipher == nil {
		return fmt.Errorf("prompt audit cipher unavailable")
	}
	key := payloadKey(jobID)
	sealed := s.cipher.Seal(nil, nil, []byte(scanText), []byte(key))
	return s.client.Set(ctx, key, sealed, ttl).Err()
}

func (s *RedisPayloadStore) Get(ctx context.Context, jobID int64) (string, error) {
	if s == nil || s.client == nil {
		return "", fmt.Errorf("prompt audit payload store unavailable")
	}
	if s.cipher == nil || jobID <= 0 {
		return "", fmt.Errorf("invalid audit payload configuration")
	}
	key := payloadKey(jobID)
	data, err := s.client.Get(ctx, key).Bytes()
	if err != nil {
		return "", err
	}
	raw, err := s.cipher.Open(nil, nil, data, []byte(key))
	if err != nil || len(raw) == 0 {
		return "", fmt.Errorf("prompt audit payload unavailable")
	}
	return string(raw), nil
}

func (s *RedisPayloadStore) Delete(ctx context.Context, jobID int64) error {
	if s == nil || s.client == nil {
		return fmt.Errorf("prompt audit payload store unavailable")
	}
	return s.client.Del(ctx, payloadKey(jobID)).Err()
}

func (s *RedisPayloadStore) Ping(ctx context.Context) error {
	if s == nil || s.client == nil {
		return fmt.Errorf("prompt audit payload store unavailable")
	}
	return s.client.Ping(ctx).Err()
}

func payloadKey(jobID int64) string {
	return PayloadKeyPrefix + strconv.FormatInt(jobID, 10)
}
