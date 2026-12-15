package privstats

import (
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestPrivacyStatsRetentionAndFlush(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	now := time.Now().UTC()
	m.ExpectExec(`DELETE FROM privacy_daily_stats WHERE day < \$1`).WithArgs(now.AddDate(0, 0, -6).Format(time.DateOnly)).WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec(`INSERT INTO privacy_daily_stats`).WithArgs(`[{"user_id":42,"day":"` + now.Format(time.DateOnly) + `","protocol":"messages","checked":3,"masked":1,"blocked":1,"items":4,"elapsed_us":3000}]`).WillReturnResult(sqlmock.NewResult(0, 1))
	stop := Start(db)
	Record(42, "messages", "checked", 70, time.Millisecond)
	Record(42, "messages", "masked", 4, 2*time.Millisecond)
	Record(42, "messages", "blocked", 3, -1)
	Record(42, "arbitrary input", "checked", 0, 0)
	Record(42, "messages", "arbitrary input", 0, 0)
	Record(0, "messages", "checked", 0, 0)
	stop()
	require.NoError(t, m.ExpectationsWereMet())
}

func TestPrivacyStatsMediaProtocols(t *testing.T) {
	r := &recorder{queue: make(chan sample, 2)}
	active.Store(r)
	defer active.Store(nil)
	for _, protocol := range []string{"images", "gemini"} {
		Record(1, protocol, "masked", 1, time.Millisecond)
		require.Len(t, r.queue, 1)
		require.Equal(t, protocol, (<-r.queue).Protocol)
	}
}

func TestPrivacyStatsBoundedQueue(t *testing.T) {
	r := &recorder{queue: make(chan sample, 1)}
	active.Store(r)
	defer active.Store(nil)
	Record(1, "responses", "checked", 0, 0)
	done := make(chan struct{})
	go func() { Record(2, "chat", "blocked", 0, 0); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("full queue blocked caller")
	}
	require.Equal(t, int64(1), (<-r.queue).UserID)
}

func TestPrivacyStatsSummary(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	active.Store(&recorder{db: db})
	defer active.Store(nil)
	now := time.Now().UTC()
	rows := sqlmock.NewRows([]string{"i", "protocol", "checked", "masked", "blocked", "items", "elapsed_us"}).AddRow(0, "chat", 2, 1, 0, 3, 2000).AddRow(6, "chat", 1, 0, 1, 0, 4000).AddRow(6, "messages", 1, 1, 0, 1, 10000)
	m.ExpectQuery(`WHERE user_id=\$1 AND day BETWEEN`).WithArgs(int64(42), now.AddDate(0, 0, -6).Format(time.DateOnly), now.Format(time.DateOnly)).WillReturnRows(rows)
	result, err := Read(t.Context(), 42)
	require.NoError(t, err)
	require.Equal(t, int64(4), result.Checked)
	require.Equal(t, int64(2), result.Masked)
	require.Equal(t, int64(1), result.Blocked)
	require.Equal(t, int64(4), result.Items)
	require.Equal(t, 4.0, result.AvgMS)
	require.Equal(t, 7.0, result.Daily[6].AvgMS)
	require.Zero(t, result.Daily[1].Checked)
	require.Equal(t, 2.0, result.Protocols[0].AvgMS)
	require.NoError(t, m.ExpectationsWereMet())
}
