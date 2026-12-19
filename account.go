package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Export and deletion of one child's data (DSGVO Art. 15, 17, 20). Passkeys and sessions are
// neither exported (they are useless outside this server) nor kept: deleting a user deletes every
// row that refers to it (ON DELETE CASCADE).

// exportTables are the tables with a user_id column that are exported, in this order.
var exportTables = []string{
	"transcript", "summaries", "memories", "day_notes", "day_photos",
	"game_cards", "game_log", "feedback", "usage_daily",
}

// exportUser returns all data of a user as one JSON-ready map. Photos (BLOB) become base64.
func (s *store) exportUser(id int64) (map[string]any, error) {
	u, err := s.userByID(id)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"exportedAt": time.Now().UTC().Format(time.RFC3339), "user": u}
	for _, t := range exportTables {
		rows, err := tableRows(s.db, `SELECT * FROM `+t+` WHERE user_id = ? ORDER BY rowid`, id)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t, err)
		}
		out[t] = rows
	}
	return out, nil
}

// tableRows reads a query into maps of column name to value (the user_id column is left out).
func tableRows(db *sql.DB, query string, args ...any) ([]map[string]any, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := map[string]any{}
		for i, c := range cols {
			if c != "user_id" {
				m[c] = vals[i]
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// deleteUser deletes a user and, by cascade, all of its data. The id is never used again.
func (s *store) deleteUser(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM users WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO deleted_users(id) VALUES (?)`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// forgetUser drops a deleted child's in-memory state and cancels a turn still running for it.
func (a *app) forgetUser(id int64) {
	a.talk.mu.Lock()
	if t := a.talk.inflight[id]; t != nil {
		t.cancel()
	}
	delete(a.talk.convs, id)
	delete(a.talk.stored, id)
	delete(a.talk.goodbyes, id)
	a.talk.mu.Unlock()
	a.games.mu.Lock()
	delete(a.games.sessions, id)
	a.games.mu.Unlock()
}

var unsafeFileChars = regexp.MustCompile(`[^\pL\pN_-]+`)

func (a *app) adminExportUser(w http.ResponseWriter, r *http.Request, _ *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	data, err := a.db.exportUser(id)
	if errors.Is(err, sql.ErrNoRows) {
		httpError(w, "no such user", http.StatusNotFound)
		return
	}
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	name := strings.Trim(unsafeFileChars.ReplaceAllString(data["user"].(*user).Name, "-"), "-")
	if name == "" {
		name = strconv.FormatInt(id, 10)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment",
		map[string]string{"filename": fmt.Sprintf("yestill-%s-%s.json", name, dayKey(time.Now()))}))
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(data)
}

// adminDeleteUser deletes a child with all its data. The admin must type the name to confirm, and
// cannot delete an admin (first remove the admin rights), so nobody deletes their own account.
func (a *app) adminDeleteUser(w http.ResponseWriter, r *http.Request, _ *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, "bad request", http.StatusBadRequest)
		return
	}
	u, err := a.db.userByID(id)
	if errors.Is(err, sql.ErrNoRows) {
		httpError(w, "no such user", http.StatusNotFound)
		return
	}
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	if u.IsAdmin {
		httpError(w, "Admins können nicht gelöscht werden. Erst „Admin entziehen“.", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Name) != u.Name {
		httpError(w, "Der Name stimmt nicht. Nichts gelöscht.", http.StatusBadRequest)
		return
	}
	if err := a.db.deleteUser(id); err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	a.forgetUser(id)
	writeJSON(w, map[string]bool{"ok": true})
}
