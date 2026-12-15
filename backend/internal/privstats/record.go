// Package privstats stores only daily counters. A full queue or failed database
// write can lose samples, but must never delay protected traffic.
package privstats

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"sync/atomic"
	"time"
)

const days = 7

type bucket struct {
	UserID   int64  `json:"user_id"`
	Day      string `json:"day"`
	Protocol string `json:"protocol"`
}
type sample struct {
	bucket
	Checked int64 `json:"checked"`
	Masked  int64 `json:"masked"`
	Blocked int64 `json:"blocked"`
	Items   int64 `json:"items"`
	Elapsed int64 `json:"elapsed_us"`
}

type recorder struct {
	db    *sql.DB
	queue chan sample
}

var active atomic.Pointer[recorder]

// Start attaches the process recorder and returns a shutdown function that
// flushes pending samples before the shared database pool is closed.
func Start(db *sql.DB) func() {
	r := &recorder{db: db, queue: make(chan sample, 2048)}
	stop, done := make(chan struct{}), make(chan struct{})
	active.Store(r)
	go func() { defer close(done); r.run(stop) }()
	return func() {
		if active.CompareAndSwap(r, nil) {
			close(stop)
			<-done
		}
	}
}

// Record accepts one final decision per protected request.
func Record(userID int64, protocol string, action string, count int, elapsed time.Duration) {
	r := active.Load()
	if r == nil || userID <= 0 {
		return
	}
	switch protocol {
	case "chat", "responses", "messages", "images", "gemini":
	default:
		return
	}
	s := sample{bucket: bucket{UserID: userID, Day: time.Now().UTC().Format(time.DateOnly), Protocol: protocol}, Checked: 1, Elapsed: max(0, elapsed.Microseconds())}
	switch action {
	case "masked":
		s.Masked = 1
		s.Items = int64(max(0, count))
	case "blocked":
		s.Blocked = 1
	case "checked":
	default:
		return
	}
	select {
	case r.queue <- s:
	default:
	}
}

const upsertSQL = `INSERT INTO privacy_daily_stats AS p
 (user_id, day, protocol, checked, masked, blocked, items, elapsed_us)
 SELECT s.user_id, s.day, s.protocol, s.checked, s.masked, s.blocked, s.items, s.elapsed_us
 FROM jsonb_to_recordset($1::jsonb) AS s(user_id bigint, day date, protocol text, checked bigint, masked bigint, blocked bigint, items bigint, elapsed_us bigint)
 JOIN users u ON u.id = s.user_id
 ORDER BY s.user_id, s.day, s.protocol
 ON CONFLICT (user_id, day, protocol) DO UPDATE SET
 checked=p.checked+excluded.checked, masked=p.masked+excluded.masked,
 blocked=p.blocked+excluded.blocked, items=p.items+excluded.items,
 elapsed_us=p.elapsed_us+excluded.elapsed_us`

func (r *recorder) exec(query string, arg string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := r.db.ExecContext(ctx, query, arg); err != nil {
		log.Print("privacy stats database operation failed")
	}
}

func (r *recorder) run(stop <-chan struct{}) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var cleaned string
	for {
		today := time.Now().UTC()
		cutoff := today.AddDate(0, 0, 1-days).Format(time.DateOnly)
		if cutoff != cleaned {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_, err := r.db.ExecContext(ctx, "DELETE FROM privacy_daily_stats WHERE day < $1", cutoff)
			cancel()
			if err == nil {
				cleaned = cutoff
			} else {
				log.Print("privacy stats retention cleanup failed")
			}
		}
		stopping := false
		select {
		case <-stop:
			stopping = true
		case <-tick.C:
		}
		if n := len(r.queue); n > 0 {
			index := make(map[bucket]int)
			batch := make([]sample, 0)
			for range n {
				s := <-r.queue
				i, ok := index[s.bucket]
				if !ok {
					index[s.bucket] = len(batch)
					batch = append(batch, s)
					continue
				}
				batch[i].Checked++
				batch[i].Masked += s.Masked
				batch[i].Blocked += s.Blocked
				batch[i].Items += s.Items
				batch[i].Elapsed += s.Elapsed
			}
			data, _ := json.Marshal(batch)
			r.exec(upsertSQL, string(data))
		}
		if stopping {
			return
		}
	}
}
