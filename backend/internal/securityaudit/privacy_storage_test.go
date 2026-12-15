package securityaudit

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestPrivacyAuditStoredPayload(t *testing.T) {
	cfg := &config.Config{}
	cfg.Totp.EncryptionKey = strings.Repeat("1c", 32)
	_, transientErr := ProvideAuditProtection(cfg)
	require.Error(t, transientErr)
	cfg.Totp.EncryptionKeyConfigured = true
	addr := os.Getenv(promptAuditRedisTestEnv)
	if addr == "" {
		addr = miniredis.RunT(t).Addr()
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	defer client.Close()
	protection, err := ProvideAuditProtection(cfg)
	require.NoError(t, err)
	store := ProvideAuditPayloadStore(client, protection)
	ctx := context.Background()
	const canary = "synthetic-review-only@outlook.com"
	require.NoError(t, store.Set(ctx, 71, canary, time.Hour))
	defer store.Delete(ctx, 71)
	raw, err := client.Get(ctx, payloadKey(71)).Result()
	require.NoError(t, err)
	require.NotContains(t, raw, canary)
	got, err := store.Get(ctx, 71)
	require.NoError(t, err)
	require.Equal(t, canary, got)
	ttl, err := client.TTL(ctx, payloadKey(71)).Result()
	require.NoError(t, err)
	require.Positive(t, ttl)
	require.LessOrEqual(t, ttl, DefaultPayloadTTL)
	next, err := ProvideAuditProtection(cfg)
	require.NoError(t, err)
	got, err = ProvideAuditPayloadStore(client, next).Get(ctx, 71)
	require.NoError(t, err)
	require.Equal(t, canary, got)
	for _, value := range []string{raw, "legacy-plaintext", raw[:6], raw + "x"} {
		require.NoError(t, client.Set(ctx, payloadKey(72), value, time.Minute).Err())
		bad, err := store.Get(ctx, 72)
		require.Error(t, err)
		require.Empty(t, bad)
	}
	require.NoError(t, store.Delete(ctx, 72))
	bad, err := NewRedisPayloadStore(client).Get(ctx, 71)
	require.Error(t, err)
	require.Empty(t, bad)
	_, err = ProvideAuditProtection(&config.Config{})
	require.Error(t, err)
	if os.Getenv("PRIVACY_AUDIT_SNAPSHOT") == "1" {
		// Leave an encrypted row for the isolated RDB/AOF verification.
		require.NoError(t, store.Set(ctx, 73, canary, DefaultPayloadTTL))
	}
}

func TestPrivacyAuditNoStoredText(t *testing.T) {
	db := openPromptAuditIntegrationDB(t)
	ctx := context.Background()
	repo := ProvideAuditRepository(db, localAuditProtection())
	const canary = "synthetic-review-only@outlook.com"
	snap := integrationSnapshot("record")
	snap.RedactedPreview = canary
	snap.FullPrompt = canary
	snap.ScanText = canary
	verdict := integrationResult(EventCritical)
	verdict.ScannerEvidence = map[string]string{"pii": canary}
	event, err := repo.RecordBlocking(ctx, snap, 1, verdict, true)
	require.NoError(t, err)
	raw, err := json.Marshal(event)
	require.NoError(t, err)
	require.NotContains(t, string(raw), canary)
	require.NotEqual(t, snap.PromptHash, event.Snapshot.PromptHash)
	require.Equal(t, EventCritical, event.Decision)
	require.Equal(t, canary, verdict.ScannerEvidence["pii"])
	// A claimed job receives a full display copy from the legacy worker.
	// Completion must filter it again before writing any event.
	snap.RequestID = "async"
	job, err := repo.CreateStagingWithCapacity(ctx, snap, 1, 3, 10)
	require.NoError(t, err)
	require.Empty(t, job.Snapshot.RedactedPreview)
	require.NoError(t, repo.PublishQueued(ctx, job.ID))
	// PublishQueued uses database time. Read the same clock in this test,
	// even when the disposable container is in another VM.
	var publishedAt time.Time
	require.NoError(t, db.QueryRow("SELECT clock_timestamp()").Scan(&publishedAt))
	claimed, ok, err := repo.ClaimNextJob(ctx, publishedAt)
	require.NoError(t, err)
	require.True(t, ok)
	claimed.Snapshot.FullPrompt = canary
	saved, err := repo.Complete(ctx, claimed, verdict, true)
	require.NoError(t, err)
	require.Equal(t, job.Snapshot.PromptHash, saved.Snapshot.PromptHash)
	for _, table := range []string{"prompt_audit_jobs", "prompt_audit_events"} {
		var count, hits int
		err = db.QueryRow("SELECT COUNT(*), COUNT(*) FILTER (WHERE strpos(row_to_json(t)::text,$1)>0) FROM "+table+" t", canary).Scan(&count, &hits)
		require.NoError(t, err)
		require.Equal(t, 2, count)
		require.Zero(t, hits)
	}
}

func TestPrivacySnapshotProjection(t *testing.T) {
	protection := localAuditProtection()
	repo := ProvideAuditRepository(nil, protection)
	snap := integrationSnapshot("fixture")
	snap.FullPrompt = "private"
	snap.ScanText = "private"
	a := repo.storageSnapshot(snap, true)
	require.Empty(t, a.FullPrompt)
	require.Empty(t, a.RedactedPreview)
	require.Empty(t, a.ScanText)
	require.Empty(t, a.UsernameSnapshot)
	require.Empty(t, a.UserEmailSnapshot)
	require.Empty(t, a.APIKeyNameSnapshot)
	require.Len(t, a.PromptHash, 64)
	require.Equal(t, a, repo.storageSnapshot(snap, true))
	snap.APIKeyID++
	require.NotEqual(t, a.PromptHash, repo.storageSnapshot(snap, true).PromptHash)
}
