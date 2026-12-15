//go:build unit

package repository

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// NewContentModerationHashCache reproduces pre-upgrade writes for tests only.
// Production wiring must use ProvideContentModerationHashCache.
func NewContentModerationHashCache(rdb *redis.Client) service.ContentModerationHashCache {
	return &contentModerationHashCache{rdb: rdb, member: func(digest string) string { return digest }}
}

func moderationHashTestConfig(key string) *config.Config {
	return &config.Config{Totp: config.TotpConfig{EncryptionKeyConfigured: true, EncryptionKey: key}}
}

func moderationHashTestRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return server, client
}

func TestPrivacyModerationFingerprintSnapshot(t *testing.T) {
	if os.Getenv("PRIVACY_AUDIT_SNAPSHOT") != "1" {
		t.Skip("only run via the disposable audit-store fixture")
	}
	addr := os.Getenv("PROMPT_AUDIT_TEST_REDIS_ADDR")
	host, _, err := net.SplitHostPort(addr)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", host)
	client := redis.NewClient(&redis.Options{Addr: addr})
	defer client.Close()
	ctx := context.Background()
	// audit_store_check owns this short-lived Redis. Never clear another set.
	exists, err := client.Exists(ctx, contentModerationFlaggedHashSetKey).Result()
	require.NoError(t, err)
	require.Zero(t, exists)
	cfg := moderationHashTestConfig(strings.Repeat("01", 32))
	cache, err := ProvideContentModerationHashCache(client, cfg)
	require.NoError(t, err)
	digest := (service.ContentModerationInput{Text: "synthetic privacy risk sample"}).Hash()
	require.NoError(t, cache.RecordFlaggedInputHash(ctx, digest))
	restarted, err := ProvideContentModerationHashCache(client, cfg)
	require.NoError(t, err)
	found, err := restarted.HasFlaggedInputHash(ctx, digest)
	require.NoError(t, err)
	require.True(t, found)
	ok, err := restarted.DeleteFlaggedInputHash(ctx, digest)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, restarted.RecordFlaggedInputHash(ctx, digest))
	stored, err := client.SMembers(ctx, contentModerationFlaggedHashSetKey).Result()
	require.NoError(t, err)
	require.Len(t, stored, 1)
	require.True(t, strings.HasPrefix(stored[0], contentModerationHashPrefix))
	require.False(t, strings.Contains(stored[0], digest))
}

func TestContentModerationHashCacheKeyedMembership(t *testing.T) {
	ctx := context.Background()
	server, client := moderationHashTestRedis(t)
	cfg := moderationHashTestConfig(strings.Repeat("01", 32))
	cache, err := ProvideContentModerationHashCache(client, cfg)
	require.NoError(t, err)
	const prompt = "synthetic privacy risk sample"
	digest := (service.ContentModerationInput{Text: prompt}).Hash()
	// Independently computed HKDF-SHA256 and HMAC-SHA256 vector. Pin this
	// format so changes cannot silently invalidate previously stored blocks.
	const member = "hmac-sha256:v1:0abe1c9a71909d7751f4166681dce591b6b88f0748088311b3fbf8ef1123e1cd"
	require.NoError(t, cache.RecordFlaggedInputHash(ctx, digest))
	require.NoError(t, cache.RecordFlaggedInputHash(ctx, " "+strings.ToUpper(digest)+" "))
	members, err := server.SMembers(contentModerationFlaggedHashSetKey)
	require.NoError(t, err)
	require.Equal(t, []string{member}, members)
	require.Equal(t, []string{contentModerationFlaggedHashSetKey}, server.Keys())
	for _, secret := range []string{prompt, digest, cfg.Totp.EncryptionKey} {
		require.NotContains(t, server.Dump(), secret)
	}
	restarted, err := ProvideContentModerationHashCache(client, cfg)
	require.NoError(t, err)
	found, err := restarted.HasFlaggedInputHash(ctx, digest)
	require.NoError(t, err)
	require.True(t, found)
	other, err := ProvideContentModerationHashCache(client, moderationHashTestConfig(strings.Repeat("02", 32)))
	require.NoError(t, err)
	found, err = other.HasFlaggedInputHash(ctx, digest)
	require.NoError(t, err)
	require.False(t, found)
	deleted, err := other.DeleteFlaggedInputHash(ctx, digest)
	require.NoError(t, err)
	require.False(t, deleted)

	// Admin input/output stays the original SHA-256, not the storage token.
	svc := service.NewContentModerationService(nil, nil, restarted, nil, nil, nil, nil, nil)
	t.Cleanup(svc.Stop)
	result, err := svc.DeleteFlaggedInputHash(ctx, " "+strings.ToUpper(digest)+" ")
	require.NoError(t, err)
	require.True(t, result.Deleted)
	require.Equal(t, digest, result.InputHash)
	require.Empty(t, server.Keys())
}

func TestContentModerationHashCacheLegacyCompatibility(t *testing.T) {
	ctx := context.Background()
	server, client := moderationHashTestRedis(t)
	old := NewContentModerationHashCache(client)
	cache, err := ProvideContentModerationHashCache(client, moderationHashTestConfig(strings.Repeat("03", 32)))
	require.NoError(t, err)
	legacy, current := strings.Repeat("a", 64), strings.Repeat("b", 64)
	require.NoError(t, old.RecordFlaggedInputHash(ctx, legacy))
	found, err := cache.HasFlaggedInputHash(ctx, legacy)
	require.NoError(t, err)
	require.True(t, found)
	require.NoError(t, cache.RecordFlaggedInputHash(ctx, legacy))
	require.NoError(t, cache.RecordFlaggedInputHash(ctx, current))
	count, err := cache.CountFlaggedInputHashes(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
	require.NotContains(t, server.Dump(), current)
	// A previous binary may also have stored the same digest. Delete both.
	require.NoError(t, old.RecordFlaggedInputHash(ctx, current))
	deleted, err := cache.DeleteFlaggedInputHash(ctx, current)
	require.NoError(t, err)
	require.True(t, deleted)
	deleted, err = cache.DeleteFlaggedInputHash(ctx, current)
	require.NoError(t, err)
	require.False(t, deleted)
	members, err := server.SMembers(contentModerationFlaggedHashSetKey)
	require.NoError(t, err)
	require.Equal(t, []string{legacy}, members)
	deleted, err = cache.DeleteFlaggedInputHash(ctx, legacy)
	require.NoError(t, err)
	require.True(t, deleted)
	require.Empty(t, server.Keys())

	require.NoError(t, old.RecordFlaggedInputHash(ctx, legacy))
	require.NoError(t, cache.RecordFlaggedInputHash(ctx, current))
	cleared, err := cache.ClearFlaggedInputHashes(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, cleared)
	count, err = cache.CountFlaggedInputHashes(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestContentModerationHashCacheRequiresStableKey(t *testing.T) {
	auto := moderationHashTestConfig(strings.Repeat("08", 32))
	auto.Totp.EncryptionKeyConfigured = false
	for _, cfg := range []*config.Config{
		nil, auto, moderationHashTestConfig(""), moderationHashTestConfig(strings.Repeat("ab", 31)),
		moderationHashTestConfig(strings.Repeat("xy", 32)),
	} {
		cache, err := ProvideContentModerationHashCache(nil, cfg)
		require.Error(t, err)
		require.Nil(t, cache)
		if cfg != nil && cfg.Totp.EncryptionKey != "" {
			require.NotContains(t, err.Error(), cfg.Totp.EncryptionKey)
		}
	}
}

func TestContentModerationHashCacheEmptyAndInvalidInputs(t *testing.T) {
	ctx := context.Background()
	server, client := moderationHashTestRedis(t)
	cfg := moderationHashTestConfig(strings.Repeat("04", 32))
	cache, err := ProvideContentModerationHashCache(client, cfg)
	require.NoError(t, err)
	unavailable, err := ProvideContentModerationHashCache(nil, cfg)
	require.NoError(t, err)
	var absent *contentModerationHashCache
	for _, c := range []service.ContentModerationHashCache{cache, unavailable, absent} {
		for _, input := range []string{"", "  ", "synthetic text", strings.Repeat("z", 64), contentModerationHashPrefix + strings.Repeat("f", 64)} {
			require.NoError(t, c.RecordFlaggedInputHash(ctx, input))
			found, err := c.HasFlaggedInputHash(ctx, input)
			require.NoError(t, err)
			require.False(t, found)
			deleted, err := c.DeleteFlaggedInputHash(ctx, input)
			require.NoError(t, err)
			require.False(t, deleted)
		}
		count, err := c.CountFlaggedInputHashes(ctx)
		require.NoError(t, err)
		require.Zero(t, count)
		cleared, err := c.ClearFlaggedInputHashes(ctx)
		require.NoError(t, err)
		require.Zero(t, cleared)
	}
	require.Empty(t, server.Keys())
}
