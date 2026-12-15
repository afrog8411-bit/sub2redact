//go:build integration

package privstats

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// Run with go test -tags=integration -count=1 ./internal/privstats.
// Requires a local Docker CLI and a cached pgvector/pgvector:pg16 image.
// Always create a disposable cluster. Never accept a database DSN from the host.
func TestPrivacyPolicyPostgres(t *testing.T) {
	password := rand.Text()
	cmd := exec.Command("docker", "run", "--detach", "--pull=never", "--rm", "--tmpfs", "/var/lib/postgresql/data", "-p", "127.0.0.1::5432", "-e", "POSTGRES_PASSWORD="+password, "pgvector/pgvector:pg16")
	cid, err := cmd.Output()
	require.NoError(t, err)
	id := strings.TrimSpace(string(cid))
	require.Regexp(t, `^[a-f0-9]{64}$`, id)
	t.Cleanup(func() {
		out, err := exec.Command("docker", "rm", "-f", id).CombinedOutput()
		require.NoError(t, err, string(out))
	})
	port, err := exec.Command("docker", "port", id, "5432/tcp").Output()
	require.NoError(t, err)
	address := strings.TrimSpace(string(port))
	require.Regexp(t, `^127\.0\.0\.1:\d+$`, address)
	db, err := sql.Open("postgres", fmt.Sprintf("postgres://postgres:%s@%s/postgres?sslmode=disable&connect_timeout=2", password, address))
	require.NoError(t, err)
	defer db.Close()
	require.Eventually(t, func() bool { return db.PingContext(t.Context()) == nil }, 20*time.Second, 250*time.Millisecond)
	run := func(t *testing.T, query string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(t.Context(), query, args...)
		require.NoError(t, err)
	}
	ctx := t.Context()
	run(t, `CREATE TABLE api_keys(id bigint PRIMARY KEY,user_id bigint,name text,deleted_at timestamptz);
 INSERT INTO api_keys VALUES (10,1,'mine',NULL),(20,2,'other',NULL),(30,1,'deleted',now());
 CREATE TABLE privacy_daily_stats(day date);`)
	migration, err := os.ReadFile("../../migrations/254_privacy_key_policy.sql")
	require.NoError(t, err)
	run(t, string(migration))
	run(t, "INSERT INTO privacy_key_policy VALUES (20,'standard',8)")
	migration, err = os.ReadFile("../../migrations/257_privacy_image_ocr.sql")
	require.NoError(t, err)
	run(t, string(migration))
	var disabled bool
	require.NoError(t, db.QueryRowContext(ctx, "SELECT NOT image_ocr FROM privacy_key_policy WHERE key_id=20 AND version=8").Scan(&disabled))
	require.True(t, disabled)
	run(t, "DELETE FROM privacy_key_policy")
	var count int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM privacy_key_policy").Scan(&count))
	require.Zero(t, count)
	defer Start(db)()
	SetEnhancedAvailable(false)
	defer SetEnhancedAvailable(false)
	list, err := ListPolicies(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, &Policies{Keys: []KeyPolicy{{ID: 10, Name: "mine", Mode: "standard"}}}, list)
	mode, version, err := ResolvePolicy(ctx, 1, 10)
	require.NoError(t, err)
	require.Equal(t, "standard", mode)
	require.Zero(t, version)
	for _, key := range []int64{20, 30, 40} {
		_, _, err = ResolvePolicy(ctx, 1, key)
		require.ErrorIs(t, err, sql.ErrNoRows)
		_, err = SavePolicy(ctx, 1, key, "standard", 0)
		require.ErrorIs(t, err, sql.ErrNoRows)
	}
	_, err = SavePolicy(ctx, 1, 10, "standard", 1)
	require.ErrorIs(t, err, ErrPolicyConflict)
	_, err = SavePolicy(ctx, 1, 10, "enhanced", 0)
	require.ErrorIs(t, err, ErrEnhancedUnavailable)
	SetEnhancedAvailable(true)
	for expected := range int64(2) {
		results := make(chan error, 2)
		for range 2 {
			go func() { _, err := SavePolicy(ctx, 1, 10, "enhanced", expected); results <- err }()
		}
		first, second := <-results, <-results
		if first != nil {
			first, second = second, first
		}
		require.NoError(t, first)
		require.ErrorIs(t, second, ErrPolicyConflict)
		mode, version, err = ResolvePolicy(ctx, 1, 10)
		require.NoError(t, err)
		require.Equal(t, "enhanced", mode)
		require.Equal(t, expected+1, version)
	}
	_, err = SavePolicy(ctx, 2, 10, "standard", 2)
	require.ErrorIs(t, err, sql.ErrNoRows)
	SetEnhancedAvailable(false)
	_, _, err = ResolvePolicy(ctx, 1, 10)
	require.ErrorIs(t, err, ErrEnhancedUnavailable)
	saved, err := SavePolicy(ctx, 1, 10, "standard", 2)
	require.NoError(t, err)
	require.Equal(t, &KeyPolicy{ID: 10, Name: "mine", Mode: "standard", Version: 3}, saved)
	on, off := true, false
	_, err = SaveMediaPolicy(ctx, 1, 10, "standard", 3, &on)
	require.ErrorIs(t, err, ErrImageOCRUnavailable)
	SetImageOCRAvailable(true)
	defer SetImageOCRAvailable(false)
	saved, err = SaveMediaPolicy(ctx, 1, 10, "standard", 3, &on)
	require.NoError(t, err)
	require.True(t, saved.ImageOCR)
	list, err = ListPolicies(ctx, 1)
	require.NoError(t, err)
	require.True(t, list.ImageOCRAvailable)
	require.True(t, list.Keys[0].ImageOCR)
	_, err = SaveMediaPolicy(ctx, 1, 10, "standard", 3, &off)
	require.ErrorIs(t, err, ErrPolicyConflict)
	SetImageOCRAvailable(false)
	saved, err = SavePolicy(ctx, 1, 10, "standard", 4)
	require.NoError(t, err)
	require.True(t, saved.ImageOCR)
	mode, version, ocr, err := ResolveMediaPolicy(ctx, 1, 10)
	require.NoError(t, err)
	require.Equal(t, "standard", mode)
	require.Equal(t, int64(5), version)
	require.True(t, ocr)
	saved, err = SaveMediaPolicy(ctx, 1, 10, "standard", 5, &off)
	require.NoError(t, err)
	require.False(t, saved.ImageOCR)
	run(t, "DELETE FROM api_keys WHERE id=10")
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM privacy_key_policy").Scan(&count))
	require.Zero(t, count)
	bootstrap, err := os.ReadFile("../../migrations/255_privacy_policy_bootstrap.sql")
	require.NoError(t, err)
	run(t, string(bootstrap))
	t.Run("first start without model", func(t *testing.T) {
		require.NoError(t, BootstrapPolicies(ctx, db, false))
		require.NoError(t, BootstrapPolicies(ctx, db, true))
		require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM privacy_key_policy").Scan(&count))
		require.Zero(t, count)
	})
	t.Run("empty installation", func(t *testing.T) {
		run(t, `TRUNCATE privacy_policy_bootstrap; DELETE FROM api_keys;`)
		require.NoError(t, BootstrapPolicies(ctx, db, true))
		run(t, `INSERT INTO api_keys VALUES (20,2,'other',NULL)`)
		require.NoError(t, BootstrapPolicies(ctx, db, true))
		require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM privacy_key_policy").Scan(&count))
		require.Zero(t, count)
	})
	t.Run("legacy model upgrade", func(t *testing.T) {
		run(t, `TRUNCATE privacy_policy_bootstrap; DELETE FROM api_keys;
 INSERT INTO api_keys VALUES (20,2,'other',NULL),(30,1,'deleted',now()), (40,1,'explicit',NULL),(50,3,'already enhanced',NULL);
 INSERT INTO privacy_key_policy VALUES (40,'standard',7),(50,'enhanced',9);
 ALTER TABLE privacy_key_policy ADD CONSTRAINT fail_backfill CHECK (key_id<>20)`)
		require.Error(t, BootstrapPolicies(ctx, db, true))
		require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM privacy_policy_bootstrap").Scan(&count))
		require.Zero(t, count)
		run(t, `ALTER TABLE privacy_key_policy DROP CONSTRAINT fail_backfill`)
		results := make(chan error, 2)
		for range 2 {
			go func() { results <- BootstrapPolicies(ctx, db, true) }()
		}
		for range 2 {
			require.NoError(t, <-results)
		}
		run(t, `INSERT INTO api_keys VALUES (60,2,'new',NULL)`)
		require.NoError(t, BootstrapPolicies(ctx, db, false))
		require.NoError(t, BootstrapPolicies(ctx, db, true))
		require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM privacy_key_policy").Scan(&count))
		require.Equal(t, 3, count)
		SetEnhancedAvailable(true)
		defer SetEnhancedAvailable(false)
		for _, tc := range []struct {
			user, key int64
			mode      string
			version   int64
		}{{2, 20, "enhanced", 1}, {1, 40, "standard", 7}, {3, 50, "enhanced", 9}, {2, 60, "standard", 0}} {
			mode, version, err := ResolvePolicy(ctx, tc.user, tc.key)
			require.NoError(t, err)
			require.Equal(t, tc.mode, mode)
			require.Equal(t, tc.version, version)
		}
	})
	run(t, "DROP TABLE privacy_key_policy")
	_, _, err = ResolvePolicy(ctx, 2, 20)
	require.Error(t, err)
}
