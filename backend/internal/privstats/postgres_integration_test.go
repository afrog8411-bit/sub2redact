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
func TestPrivacyStatsPostgres(t *testing.T) {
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
	run(`CREATE TABLE users(id BIGINT PRIMARY KEY); INSERT INTO users VALUES (1),(2),(3);`)
	migration, err := os.ReadFile("../../migrations/253_privacy_daily_stats.sql")
	require.NoError(t, err)
	run(string(migration))
	now := time.Now().UTC()
	run(`INSERT INTO privacy_daily_stats VALUES
 (1,$1::date-7,'chat',99,99,0,99,99000),
 (1,$1::date-6,'chat',1,0,0,0,1000),
 (2,$1::date-8,'messages',99,0,99,0,99000)`, now.Format(time.DateOnly))
	migration, err = os.ReadFile("../../migrations/256_privacy_media_protocols.sql")
	require.NoError(t, err)
	run(string(migration))
	stop := Start(db)
	Record(1, "chat", "masked", 3, 2*time.Millisecond)
	Record(1, "chat", "checked", 0, 3*time.Millisecond)
	Record(2, "images", "checked", 0, time.Millisecond)
	Record(2, "gemini", "blocked", 0, time.Millisecond)
	Record(2, "chat", "masked", 100, 100*time.Millisecond)
	stop()
	var expired int
	err = db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM privacy_daily_stats WHERE day < $1::date-6`, now.Format(time.DateOnly)).Scan(&expired)
	require.NoError(t, err)
	require.Zero(t, expired)
	stop = Start(db)
	Record(1, "chat", "blocked", 0, 4*time.Millisecond)
	Record(1, "responses", "masked", 2, 5*time.Millisecond)
	stop()
	defer Start(db)()
	first, err := Read(t.Context(), 1)
	require.NoError(t, err)
	require.Equal(t, Counts{Checked: 5, Masked: 2, Blocked: 1, Items: 5, AvgMS: 3, elapsed: 15000}, first.Counts)
	require.Len(t, first.Daily, 7)
	require.Equal(t, now.AddDate(0, 0, -6).Format(time.DateOnly), first.Daily[0].Date)
	require.Equal(t, int64(1), first.Daily[0].Checked)
	for _, day := range first.Daily[1:6] {
		require.Zero(t, day.Counts)
	}
	require.Equal(t, 3.5, first.Daily[6].AvgMS)
	require.Len(t, first.Protocols, 2)
	require.Equal(t, "chat", first.Protocols[0].Protocol)
	require.Equal(t, 2.5, first.Protocols[0].AvgMS)
	second, err := Read(t.Context(), 2)
	require.NoError(t, err)
	require.Equal(t, Counts{Checked: 3, Masked: 1, Blocked: 1, Items: 100, AvgMS: 34, elapsed: 102000}, second.Counts)
	require.Len(t, second.Protocols, 3)
	require.Equal(t, "gemini", second.Protocols[1].Protocol)
	require.Equal(t, "images", second.Protocols[2].Protocol)
	empty, err := Read(t.Context(), 3)
	require.NoError(t, err)
	require.Zero(t, empty.Counts)
	require.Empty(t, empty.Protocols)
	run("DELETE FROM users WHERE id=2")
	deleted, err := Read(t.Context(), 2)
	require.NoError(t, err)
	require.Zero(t, deleted.Counts)
}
