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
	run := func(query string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(t.Context(), query, args...)
		require.NoError(t, err)
	}
	ctx := t.Context()
	run(`CREATE TABLE api_keys(id bigint PRIMARY KEY,user_id bigint,name text,deleted_at timestamptz);
 INSERT INTO api_keys VALUES (10,1,'mine',NULL),(20,2,'other',NULL),(30,1,'deleted',now());
 CREATE TABLE privacy_daily_stats(day date);`)
	migration, err := os.ReadFile("../../migrations/254_privacy_key_policy.sql")
	require.NoError(t, err)
	run(string(migration))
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
	run("DELETE FROM api_keys WHERE id=10")
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM privacy_key_policy").Scan(&count))
	require.Zero(t, count)
	run("DROP TABLE privacy_key_policy")
	_, _, err = ResolvePolicy(ctx, 2, 20)
	require.Error(t, err)
}
