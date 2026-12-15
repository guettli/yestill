package main

import (
	"database/sql"
	"encoding/json"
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
	if !a.feedbackLimit.allow(strconv.FormatInt(u.ID, 10)) {
		httpError(w, "Zu viel Feedback in kurzer Zeit. Bitte später nochmal.", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 6<<20) // about two minutes of dictation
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
	// Dictation costs money: only for approved accounts.
	if file, hdr, err := r.FormFile("audio"); err == nil && (u.Approved || u.IsAdmin) {
		audio, err := io.ReadAll(file)
		file.Close()
		if err == nil && len(audio) > 0 {
			loc := localeFor(u.Lang)
			use := &usage{}
			spoken, err := a.talk.stt.Transcribe(withUsage(r.Context(), use), audio, hdr.Filename, loc, "Ein Erwachsener gibt Rückmeldung zu einer App.")
			if err := a.db.addUsage(u.ID, dayKey(time.Now()), 0, use); err != nil {
				log.Printf("usage: %v", err)
			}
			if err != nil {
				log.Printf("feedback stt: %v", err)
				httpError(w, "Das Diktat konnte nicht erkannt werden. Bitte nochmal oder schreiben.", http.StatusBadGateway)
				return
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
	// Markdown export of the open feedback, to paste into an issue or a chat. With redact=1 the
	// child's name and what the child said are left out (for passing on to a developer).
	redact := r.URL.Query().Get("redact") == "1"
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	fmt.Fprintf(w, "# Sprechfreund Feedback (%s)\n\n", time.Now().In(appLocation).Format("02.01.2006 15:04"))
	oneLine := strings.NewReplacer("\n", " ", "\r", " ")
	for _, f := range items {
		if f.Done {
			continue
		}
		ts, _ := time.Parse(time.RFC3339, f.TS)
		who, ctxText := f.User, f.Context
		if redact {
			who, ctxText = fmt.Sprintf("Konto #%d", f.ID), redactContext(f.Context)
		}
		fmt.Fprintf(w, "## #%d %s, %s, %s\n\n%s\n\n<details><summary>Kontext</summary>\n\n%s\n\n</details>\n\n",
			f.ID, ts.In(appLocation).Format("02.01. 15:04"), oneLine.Replace(who), oneLine.Replace(f.Page),
			quote(f.Text), fenced(ctxText))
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

// quote renders text as a Markdown block quote, so it cannot start headings or fences.
func quote(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i, l := range lines {
		lines[i] = "> " + l
	}
	return strings.Join(lines, "\n")
}

// fenced wraps s in a code fence longer than any run of backticks inside it.
func fenced(s string) string {
	longest, run := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	f := strings.Repeat("`", max(3, longest+1))
	return f + "json\n" + s + "\n" + f
}

// redactContext removes what the child said from a feedback context.
func redactContext(raw string) string {
	var c map[string]any
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return "(Kontext entfernt)"
	}
	if screen, ok := c["screen"].(map[string]any); ok {
		delete(screen, "last")
		delete(screen, "heard")
	}
	out, _ := json.MarshalIndent(c, "", "  ")
	return string(out)
}
