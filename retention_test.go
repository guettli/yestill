package main

import (
	"strings"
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
		exec(`INSERT INTO feedback(user_id, ts, page, text, context, done) VALUES (?, ?, 'p', 'offen', ?, 0)`, u.ID, ts, `{"screen":{"name":"Aufgabe","heard":"Dall","last":"Ich hab ein Dall"}}`)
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
	if n != 7 {
		t.Fatalf("changed %d rows, want 6 deleted and 1 redacted", n)
	}
	want := map[string]int{
		"transcript": 1, "summaries": 1, "game_log": 1, "day_notes": 1, "usage_daily": 1,
		"feedback":   3, // old open feedback stays until it is done
		"memories":   2, // parents delete memories themselves
		"game_cards": 2, // the learning state survives a long break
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

	var oldCtx, newCtx string
	_ = a.db.db.QueryRow(`SELECT context FROM feedback WHERE done = 0 AND ts = ?`, old.UTC().Format(time.RFC3339)).Scan(&oldCtx)
	_ = a.db.db.QueryRow(`SELECT context FROM feedback WHERE done = 0 AND ts = ?`, recent.UTC().Format(time.RFC3339)).Scan(&newCtx)
	if strings.Contains(oldCtx, "Dall") || !strings.Contains(oldCtx, "Aufgabe") {
		t.Errorf("old open feedback must lose what the child said, keep the rest: %s", oldCtx)
	}
	if !strings.Contains(newCtx, "Dall") {
		t.Errorf("recent feedback must stay untouched: %s", newCtx)
	}
	if n, err := a.purgeExpired(now); err != nil || n != 0 {
		t.Errorf("a second purge must change nothing: %d %v", n, err)
	}
}

func TestRetentionCutoffAndSummaries(t *testing.T) {
	a := testApp(t)
	a.cfg.RetentionDays = 365
	u, _ := newUser(t, a, "kid")
	now := time.Now()
	add := func(at time.Time) int64 {
		t.Helper()
		res, err := a.db.db.Exec(`INSERT INTO transcript(user_id, ts, role, text) VALUES (?, ?, 'user', 'Ball')`, u.ID, at.UTC().Format(time.RFC3339))
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	summary := func(at time.Time, upto int64) {
		t.Helper()
		if _, err := a.db.db.Exec(`INSERT INTO summaries(user_id, ts, upto_id, parent_note, new_words, turns, longest) VALUES (?, ?, ?, '', '', 1, '')`,
			u.ID, at.UTC().Format(time.RFC3339), upto); err != nil {
			t.Fatal(err)
		}
	}
	add(now.AddDate(0, 0, -366))
	summary(now.AddDate(0, 0, -366), add(now.AddDate(0, 0, -366)))
	kept := add(now.AddDate(0, 0, -364))
	summary(now.AddDate(0, 0, -364), kept)
	if _, err := a.purgeExpired(now); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	rows, _ := a.db.db.Query(`SELECT id FROM transcript ORDER BY id`)
	for rows.Next() {
		var id int64
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) != 1 || ids[0] != kept {
		t.Fatalf("transcript after purge: %v, want only the row from 364 days ago (%d)", ids, kept)
	}
	lines, _, _, err := a.db.unsummarized(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 0 {
		t.Fatalf("already summarized rows must not be summarized again: %v", lines)
	}
}
