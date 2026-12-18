package main

import (
	"fmt"
	"time"
)

// Retention: conversations, notes and game answers of a child are deleted after RETENTION_DAYS
// (0 = keep forever). Kept are the profile, the memories (the parents see and delete them) and the
// game cards (the Leitner boxes need more than a year: box 7 comes back after 180 days).
// Open feedback stays until it is marked done.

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
	return total, tx.Commit()
}

// purgeExpired applies the configured retention; it does nothing when RETENTION_DAYS is 0.
func (a *app) purgeExpired(now time.Time) (int64, error) {
	if a.cfg.RetentionDays <= 0 {
		return 0, nil
	}
	return a.db.purgeOld(now.AddDate(0, 0, -a.cfg.RetentionDays))
}
