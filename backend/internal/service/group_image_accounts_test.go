package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

func TestGroupDedicatedImages(t *testing.T) {
	for _, mode := range openAIImageSizeSchedulerModes {
		t.Run(mode.name, func(t *testing.T) {
			g := &Group{ID: 23, Platform: PlatformOpenAI, AllowImageGeneration: true, ImageAccountIDs: []int64{2}}
			ctx := context.WithValue(context.Background(), ctxkey.Group, g)
			svc := newOpenAIImageSizeSchedulerTestService(mode, []Account{newOpenAIImageSizeTestAccount(1, 0), newOpenAIImageSizeTestAccount(2, 10)}, nil, schedulerTestConcurrencyCache{})
			pick, _, err := svc.SelectAccountWithSchedulerForImages(ctx, &g.ID, "same", "gpt-image-2", nil, OpenAIImagesCapabilityNative)
			require.NoError(t, err)
			require.Equal(t, int64(2), pick.Account.ID)
			pick, _, err = svc.SelectAccountWithScheduler(ctx, &g.ID, "", "same", "gpt-5.4", nil, OpenAIUpstreamTransportAny, false)
			require.NoError(t, err)
			require.Equal(t, int64(1), pick.Account.ID)
			// Responses uses the same text model for both requests.
			imageCtx := WithOpenAIImageGenerationIntent(ctx)
			pick, _, err = svc.SelectAccountWithSchedulerForCapability(imageCtx, &g.ID, "", "same", "gpt-5.4", nil, OpenAIUpstreamTransportAny, OpenAIEndpointCapabilityResponses, false, false, false)
			require.NoError(t, err)
			require.Equal(t, int64(2), pick.Account.ID)
			_, _, err = svc.SelectAccountWithSchedulerForImages(ctx, &g.ID, "same", "gpt-image-2", map[int64]struct{}{2: {}}, OpenAIImagesCapabilityNative)
			require.Error(t, err)
			_, _, err = svc.SelectAccountWithScheduler(ctx, &g.ID, "", "same", "gpt-5.4", map[int64]struct{}{1: {}}, OpenAIUpstreamTransportAny, false)
			require.Error(t, err)
		})
	}
}

func TestGroupDedicatedImagesAuthCache(t *testing.T) {
	id := int64(42)
	key := &APIKey{ID: 1, UserID: 1, User: &User{ID: 1, Status: StatusActive}, Status: StatusActive, GroupID: &id, Group: &Group{ID: id, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true, ImageAccountIDs: []int64{7, 8}}}
	svc := &APIKeyService{}
	data, err := json.Marshal(APIKeyAuthCacheEntry{Snapshot: svc.snapshotFromAPIKey(context.Background(), key)})
	require.NoError(t, err)
	var cache APIKeyAuthCacheEntry
	require.NoError(t, json.Unmarshal(data, &cache))
	result, hit, err := svc.applyAuthCacheEntry("image-test", &cache)
	require.NoError(t, err)
	require.True(t, hit)
	require.Equal(t, key.Group.ImageAccountIDs, result.Group.ImageAccountIDs)
	cache.Snapshot.Version = 28
	_, hit, err = svc.applyAuthCacheEntry("image-test", &cache)
	require.NoError(t, err)
	require.False(t, hit)
}
