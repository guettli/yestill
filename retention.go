package main

import (
	"database/sql"
	"fmt"
	"time"
)

// Retention: conversations, notes and game answers of a child are deleted after RETENTION_DAYS
// (0 = keep forever). Kept are the profile, the memories (the parents see and delete them) and the
// game cards (the Leitner boxes need more than a year: box 7 comes back after 180 days).
// Open feedback stays until it is marked done, but what the child said is removed from its context.

// purgeOld deletes everything older than cutoff and returns the number of deleted rows.
func (s *store) purgeOld(cutoff time.Time) (int64, error) {
	ts := cutoff.UTC().Format(time.RFC3339)
	day := dayKey(cutoff)
	stmts := []struct{ sql, arg string }{
		{`DELETE FROM transcript WHERE ts < ?`, ts},
		// A summary is newer than the rows it covers, so no remaining row is summarized twice.
		{`DELETE FROM summaries WHERE ts < ?`, ts},
		{`DELETE FROM game_log WHERE ts < ?`, ts},
		{`DELETE FROM feedback WHERE done = 1 AND ts < ?`, ts},
		{`DELETE FROM day_notes WHERE day < ?`, day},
		{`DELETE FROM usage_daily WHERE day < ?`, day},
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var total int64
	for _, st := range stmts {
		res, err := tx.Exec(st.sql, st.arg)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", st.sql, err)
		}
		n, _ := res.RowsAffected()
		total += n
	}
	n, err := redactOldFeedback(tx, ts)
	if err != nil {
		return 0, err
	}
	return total + n, tx.Commit()
}

// purgeExpired applies the configured retention; it does nothing when RETENTION_DAYS is 0.
func (a *app) purgeExpired(now time.Time) (int64, error) {
	if a.cfg.RetentionDays <= 0 {
		return 0, nil
	}
	return a.db.purgeOld(now.AddDate(0, 0, -a.cfg.RetentionDays))
}

// redactOldFeedback removes what the child said ("last", "heard") from the context of open
// feedback older than ts and returns the number of changed rows.
func redactOldFeedback(tx *sql.Tx, ts string) (int64, error) {
	rows, err := tx.Query(`SELECT id, context FROM feedback WHERE done = 0 AND ts < ?`, ts)
	if err != nil {
		return 0, err
	}
	type fb struct {
		id      int64
		context string
	}
	var changed []fb
	for rows.Next() {
		var f fb
		if err := rows.Scan(&f.id, &f.context); err != nil {
			rows.Close()
			return 0, err
		}
		if r := redactContext(f.context); r != f.context {
			changed = append(changed, fb{f.id, r})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, f := range changed {
		if _, err := tx.Exec(`UPDATE feedback SET context = ? WHERE id = ?`, f.context, f.id); err != nil {
			return 0, err
		}
	}
	return int64(len(changed)), nil
}
