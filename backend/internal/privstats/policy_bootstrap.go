package privstats

import (
	"context"
	"database/sql"
	"fmt"
)

// BootstrapPolicies records the first startup even when there is no model or
// no key. Claim and backfill share one statement so a failure leaves no marker
// and concurrent replicas wait for the winning transaction to commit.
func BootstrapPolicies(ctx context.Context, db *sql.DB, legacyEnhanced bool) error {
	_, err := db.ExecContext(ctx, `WITH first_start AS (
 INSERT INTO privacy_policy_bootstrap (legacy_enhanced) VALUES ($1)
 ON CONFLICT (singleton) DO NOTHING RETURNING legacy_enhanced
 )
 INSERT INTO privacy_key_policy (key_id,mode,version)
 SELECT id,'enhanced',1 FROM api_keys
 WHERE deleted_at IS NULL AND (SELECT legacy_enhanced FROM first_start)
 ON CONFLICT (key_id) DO NOTHING`, legacyEnhanced)
	if err != nil {
		return fmt.Errorf("bootstrap privacy key policies: %w", err)
	}
	return nil
}
