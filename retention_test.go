package main

import (
	"testing"
	"time"
)

func TestRetentionPurgesOldData(t *testing.T) {
	a := testApp(t)
	u, _ := newUser(t, a, "kid")
	now := time.Now()
	old := now.AddDate(0, 0, -400)
	recent := now.AddDate(0, 0, -10)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := a.db.db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, at := range []time.Time{old, recent} {
		ts := at.UTC().Format(time.RFC3339)
		exec(`INSERT INTO transcript(user_id, ts, role, text) VALUES (?, ?, 'user', 'Ball')`, u.ID, ts)
		exec(`INSERT INTO summaries(user_id, ts, upto_id, parent_note, new_words, turns, longest) VALUES (?, ?, 0, '', '', 1, '')`, u.ID, ts)
		exec(`INSERT INTO game_log(user_id, ts, key, choice, correct) VALUES (?, ?, ?, 'x', 1)`, u.ID, ts, "k"+ts)
		exec(`INSERT INTO feedback(user_id, ts, page, text, context, done) VALUES (?, ?, 'p', 'erledigt', '', 1)`, u.ID, ts)
		exec(`INSERT INTO feedback(user_id, ts, page, text, context, done) VALUES (?, ?, 'p', 'offen', '', 0)`, u.ID, ts)
		exec(`INSERT INTO day_notes(user_id, day, text) VALUES (?, ?, 'Zoo')`, u.ID, dayKey(at))
		exec(`INSERT INTO usage_daily(user_id, day, turns) VALUES (?, ?, 1)`, u.ID, dayKey(at))
		exec(`INSERT INTO memories(user_id, ts, text) VALUES (?, ?, 'mag Bälle')`, u.ID, ts)
		exec(`INSERT INTO game_cards(user_id, key, skill, level, box, due, last_ts) VALUES (?, ?, 'hoeren', 1, 7, ?, ?)`, u.ID, "k"+ts, ts, ts)
	}
	count := func(table string) int {
		var n int
		if err := a.db.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	a.cfg.RetentionDays = 0
	if n, err := a.purgeExpired(now); err != nil || n != 0 {
		t.Fatalf("RETENTION_DAYS=0 must keep everything: %d %v", n, err)
	}

	a.cfg.RetentionDays = 365
	n, err := a.purgeExpired(now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 6 {
		t.Fatalf("deleted %d rows, want 6", n)
	}
	want := map[string]int{
		"transcript": 1, "summaries": 1, "game_log": 1, "day_notes": 1, "usage_daily": 1,
		"feedback":   3, // old open feedback stays until it is done
		"memories":   2, // parents delete memories themselves
		"game_cards": 2, // the Leitner boxes need more than a year
	}
	for table, w := range want {
		if got := count(table); got != w {
			t.Errorf("%s: %d rows, want %d", table, got, w)
		}
	}
	var text string
	_ = a.db.db.QueryRow(`SELECT ts FROM transcript`).Scan(&text)
	if text != recent.UTC().Format(time.RFC3339) {
		t.Errorf("the recent transcript row must stay, got ts %q", text)
	}
}
