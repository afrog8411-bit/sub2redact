package service

import (
	"context"
	"slices"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// AllowsOpenAIImageAccount keeps text and image requests on disjoint accounts.
// Disabling image generation does not release reserved accounts to text traffic.
func (g *Group) AllowsOpenAIImageAccount(id int64, image bool) bool {
	if g == nil || g.Platform != PlatformOpenAI || len(g.ImageAccountIDs) == 0 {
		return true
	}
	return slices.Contains(g.ImageAccountIDs, id) == image
}

func openAIImageAccountAllowed(ctx context.Context, id int64) bool {
	if ctx == nil {
		return true
	}
	group, _ := ctx.Value(ctxkey.Group).(*Group)
	return group.AllowsOpenAIImageAccount(id, OpenAIImageGenerationIntentFromContext(ctx))
}

func (s *adminServiceImpl) validateImageAccounts(ctx context.Context, groupID int64, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	accounts, err := s.accountRepo.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	members := make(map[int64]bool, len(accounts))
	for _, a := range accounts {
		if a != nil && a.matchesSchedulingGroup(&groupID) && a.SupportsOpenAIImageCapability(OpenAIImagesCapabilityBasic) {
			members[a.ID] = true
		}
	}
	result := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 || !members[id] {
			return nil, infraerrors.BadRequest("INVALID_IMAGE_ACCOUNT_IDS", "Select unique OpenAI image accounts from this group")
		}
		delete(members, id)
		result = append(result, id)
	}
	return result, nil
}
