package privstats

import (
	"context"
	"errors"
	"time"
)

type Counts struct {
	Checked int64   `json:"checked"`
	Masked  int64   `json:"masked"`
	Blocked int64   `json:"blocked"`
	Items   int64   `json:"items"`
	AvgMS   float64 `json:"avg_ms"`
	elapsed int64
}

func (c *Counts) add(row Counts) {
	c.Checked += row.Checked
	c.Masked += row.Masked
	c.Blocked += row.Blocked
	c.Items += row.Items
	c.elapsed += row.elapsed
	if c.Checked > 0 {
		c.AvgMS = float64(c.elapsed) / float64(c.Checked) / 1000
	}
}

type Day struct {
	Date string `json:"date"`
	Counts
}
type Protocol struct {
	Protocol string `json:"protocol"`
	Counts
}
type Summary struct {
	Counts
	Daily     [days]Day  `json:"daily"`
	Protocols []Protocol `json:"protocols"`
}

func Read(ctx context.Context, userID int64) (*Summary, error) {
	r := active.Load()
	if r == nil || userID <= 0 {
		return nil, errors.New("privacy stats unavailable")
	}
	today := time.Now().UTC()
	out := &Summary{Protocols: []Protocol{}}
	for i := range out.Daily {
		out.Daily[i].Date = today.AddDate(0, 0, i+1-days).Format(time.DateOnly)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT day-$2::date, protocol, checked, masked, blocked, items, elapsed_us
 FROM privacy_daily_stats WHERE user_id=$1 AND day BETWEEN $2::date AND $3::date ORDER BY protocol, day`, userID, out.Daily[0].Date, out.Daily[days-1].Date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var protocol string
		var row Counts
		if err := rows.Scan(&i, &protocol, &row.Checked, &row.Masked, &row.Blocked, &row.Items, &row.elapsed); err != nil {
			return nil, err
		}
		if i < 0 || i >= days {
			continue
		}
		out.add(row)
		out.Daily[i].add(row)
		n := len(out.Protocols)
		if n == 0 || out.Protocols[n-1].Protocol != protocol {
			out.Protocols = append(out.Protocols, Protocol{Protocol: protocol})
		}
		out.Protocols[len(out.Protocols)-1].add(row)
	}
	return out, rows.Err()
}
