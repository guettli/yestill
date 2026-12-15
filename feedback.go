package main

import (
	"database/sql"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Feedback from testing parents: a button on every page, text or dictated, with the context of
// the page (what was on screen, recent errors). Admins read it in the admin area and can export
// it as Markdown to hand it to a developer.

type feedbackItem struct {
	ID      int64  `json:"id"`
	User    string `json:"user"`
	TS      string `json:"ts"`
	Page    string `json:"page"`
	Text    string `json:"text"`
	Context string `json:"context"`
	Done    bool   `json:"done"`
}

func (s *store) addFeedback(userID int64, page, text, context string) error {
	_, err := s.db.Exec(`INSERT INTO feedback(user_id, ts, page, text, context) VALUES (?, ?, ?, ?, ?)`,
		userID, now(), page, text, context)
	return err
}

func (s *store) feedbackList(limit int) ([]feedbackItem, error) {
	rows, err := s.db.Query(`SELECT f.id, u.name, f.ts, f.page, f.text, f.context, f.done
		FROM feedback f JOIN users u ON u.id = f.user_id ORDER BY f.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []feedbackItem{}
	for rows.Next() {
		var f feedbackItem
		if err := rows.Scan(&f.ID, &f.User, &f.TS, &f.Page, &f.Text, &f.Context, &f.Done); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *store) setFeedbackDone(id int64, done bool) error {
	res, err := s.db.Exec(`UPDATE feedback SET done = ? WHERE id = ?`, done, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// postFeedback stores feedback; an optional recording is transcribed and added to the text.
func (a *app) postFeedback(w http.ResponseWriter, r *http.Request, u *user) {
	r.Body = http.MaxBytesReader(w, r.Body, 15<<20)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		httpError(w, "bad request", http.StatusBadRequest)
		return
	}
	text := strings.TrimSpace(r.FormValue("text"))
	page := firstRunes(r.FormValue("page"), 200)
	ctxJSON := r.FormValue("context")
	if utf8.RuneCountInString(text) > 5000 || len(ctxJSON) > 50_000 {
		httpError(w, "Zu lang.", http.StatusBadRequest)
		return
	}
	if file, hdr, err := r.FormFile("audio"); err == nil {
		audio, err := io.ReadAll(file)
		file.Close()
		if err == nil && len(audio) > 0 {
			loc := localeFor(u.Lang)
			spoken, err := a.talk.stt.Transcribe(r.Context(), audio, hdr.Filename, loc, "Ein Erwachsener gibt Rückmeldung zu einer App.")
			if err != nil {
				log.Printf("feedback stt: %v", err)
				spoken = "(Diktat konnte nicht erkannt werden)"
			}
			text = strings.TrimSpace(text + "\n" + "🎤 " + strings.TrimSpace(spoken))
		}
	}
	if text == "" {
		httpError(w, "Bitte etwas schreiben oder diktieren.", http.StatusBadRequest)
		return
	}
	if err := a.db.addFeedback(u.ID, page, text, ctxJSON); err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	log.Printf("feedback from user=%d on %s", u.ID, page)
	writeJSON(w, map[string]any{"ok": true, "text": text})
}

func (a *app) adminFeedback(w http.ResponseWriter, r *http.Request, _ *user) {
	items, err := a.db.feedbackList(500)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	if r.URL.Query().Get("format") != "md" {
		writeJSON(w, items)
		return
	}
	// Markdown export of the open feedback, to paste into an issue or a chat.
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	fmt.Fprintf(w, "# Sprechfreund Feedback (%s)\n\n", time.Now().In(appLocation).Format("02.01.2006 15:04"))
	for _, f := range items {
		if f.Done {
			continue
		}
		ts, _ := time.Parse(time.RFC3339, f.TS)
		fmt.Fprintf(w, "## #%d %s, %s, %s\n\n%s\n\n<details><summary>Kontext</summary>\n\n```json\n%s\n```\n\n</details>\n\n",
			f.ID, ts.In(appLocation).Format("02.01. 15:04"), f.User, f.Page, f.Text, f.Context)
	}
}

func (a *app) adminFeedbackDone(w http.ResponseWriter, r *http.Request, _ *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	done := r.URL.Query().Get("done") != "0"
	if err := a.db.setFeedbackDone(id, done); err != nil {
		httpError(w, "no such feedback", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}
