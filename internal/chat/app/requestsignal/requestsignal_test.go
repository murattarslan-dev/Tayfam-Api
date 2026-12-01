package requestsignal

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	chatdb "github.com/murattarslan-dev/tayfam-api/db/chat"
	"github.com/murattarslan-dev/tayfam-api/internal/chat/app/corerelay"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/db/dbtest"
	"github.com/murattarslan-dev/tayfam-api/internal/platform/id"
)

var ctx = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// TestCount (T-15, ADR-0048): a user who reached the daily limit on
// LimitDays days within the window is sent to core with the days and the
// window's start; days outside the window, days below the limit, active
// conversations and users below the threshold are not.
func TestCount(t *testing.T) {
	d := dbtest.Open(t, "chat", chatdb.Migrations())
	now := time.Now().UTC().Truncate(time.Microsecond)
	request := func(sender id.ID, status string, at time.Time) {
		t.Helper()
		other := id.New()
		low, high := sender, other
		if bytes.Compare(low[:], high[:]) > 0 {
			low, high = high, low
		}
		var by, declined any
		if status != "active" {
			by = sender.PG()
		}
		if status == "declined" {
			declined = at
		}
		_, err := d.Admin.Exec(ctx, `INSERT INTO dm_conversations (id, user_low_id, user_high_id, status, requested_by, declined_at, last_message_at, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`, id.New().PG(), low.PG(), high.PG(), status, by, declined, at)
		must(t, err)
	}
	spammer, quiet, friendly := id.New(), id.New(), id.New()
	day := 24 * time.Hour
	for d := range DefaultLimitDays {
		for i := range DefaultDailyRequests {
			status := "request"
			if i%3 == 0 {
				status = "declined"
			}
			request(spammer, status, now.Add(-time.Duration(d)*day-time.Hour))
		}
	}
	// Two full days, one day short of the limit, one full day long ago.
	for d := range 2 {
		for range DefaultDailyRequests {
			request(quiet, "request", now.Add(-time.Duration(d)*day-time.Hour))
		}
	}
	for range DefaultDailyRequests - 1 {
		request(quiet, "request", now.Add(-2*day-time.Hour))
	}
	for range DefaultDailyRequests {
		request(quiet, "request", now.Add(-10*day))
	}
	for d := range DefaultLimitDays {
		for range DefaultDailyRequests {
			request(friendly, "active", now.Add(-time.Duration(d)*day-time.Hour))
		}
	}

	s, err := New(Config{Pool: d.App, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return now }, Window: DefaultWindow, DailyRequests: DefaultDailyRequests, LimitDays: DefaultLimitDays})
	must(t, err)
	n, err := s.Count(ctx)
	must(t, err)
	if n != 1 {
		t.Fatalf("%d kişi, 1 bekleniyordu", n)
	}
	rows, err := d.App.Query(ctx, `SELECT subject_id, payload FROM domain_events WHERE type = $1`, corerelay.TypeRequestsCounted)
	must(t, err)
	defer rows.Close()
	var got []map[string]any
	for rows.Next() {
		var sub pgtype.UUID
		var raw []byte
		must(t, rows.Scan(&sub, &raw))
		if id.ID(sub.Bytes) != spammer {
			t.Fatalf("olayın konusu %v", id.ID(sub.Bytes))
		}
		m := map[string]any{}
		must(t, json.Unmarshal(raw, &m))
		got = append(got, m)
	}
	must(t, rows.Err())
	want := now.Add(-DefaultWindow).Format(time.RFC3339Nano)
	if len(got) != 1 || got[0]["user_id"] != spammer.String() || got[0]["limit_days"] != float64(DefaultLimitDays) || got[0]["window_start"] != want {
		t.Fatalf("olay = %v (pencere %s)", got, want)
	}
	if len(got[0]) != 3 {
		t.Fatalf("olayda fazladan alan: %v", got[0])
	}
}

// TestConfig: a threshold that would flag everyone, or a window outside
// the bounds, refuses to start.
func TestConfig(t *testing.T) {
	d := dbtest.Open(t, "chat", chatdb.Migrations())
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, c := range []Config{
		{Pool: d.App, Log: log, Window: DefaultWindow, DailyRequests: 1, LimitDays: DefaultLimitDays},
		{Pool: d.App, Log: log, Window: DefaultWindow, DailyRequests: DefaultDailyRequests, LimitDays: 0},
		{Pool: d.App, Log: log, Window: DefaultWindow, DailyRequests: DefaultDailyRequests, LimitDays: 9},
		{Pool: d.App, Log: log, Window: time.Hour, DailyRequests: DefaultDailyRequests, LimitDays: 1},
		{Pool: d.App, Log: log, Window: 31 * 24 * time.Hour, DailyRequests: DefaultDailyRequests, LimitDays: DefaultLimitDays},
	} {
		if _, err := New(c); err == nil {
			t.Errorf("%+v kabul edildi", c)
		}
	}
}
