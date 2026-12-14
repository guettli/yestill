package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// After a conversation has been quiet for a while, a summary is written from the transcript:
//   - memories: facts the child told (experiences, likes) that later conversations can pick up
//     ("Gestern hast du vom Zoo erzählt"). Talking about past events builds narrative skills.
//   - a short note for the parents ("talk about X at dinner"): practice sticks when it moves
//     into everyday talk.
//   - new words the child used, plus simple numbers (turns, longest utterance).
// Admins see and can delete memories; only the newest ones go into the prompt.

type summary struct {
	Memories   []string `json:"memories"`
	ParentNote string   `json:"parent_note"`
	NewWords   []string `json:"new_words"`
}

type summarizer interface {
	Summarize(ctx context.Context, system, transcript string) (summary, error)
}

const memoriesInPrompt = 10

// summarizeIdle writes summaries for all conversations that have been quiet long enough.
func (a *app) summarizeIdle(ctx context.Context) {
	users, err := a.db.listUsers()
	if err != nil {
		log.Printf("summaries: %v", err)
		return
	}
	for _, u := range users {
		if !u.Approved {
			continue
		}
		if err := a.summarizeUser(ctx, u, time.Now().Add(-a.cfg.SummaryIdle)); err != nil {
			log.Printf("summary user=%d: %v", u.ID, err)
		}
	}
}

// summarizeUser summarizes the transcript lines that are newer than the last summary, if the last
// line is older than quietSince.
func (a *app) summarizeUser(ctx context.Context, u *user, quietSince time.Time) error {
	lines, lastID, err := a.db.unsummarized(u.ID)
	if err != nil || len(lines) == 0 {
		return err
	}
	last, _ := time.Parse(time.RFC3339, lines[len(lines)-1].TS)
	if last.After(quietSince) {
		return nil // still going on
	}
	var b strings.Builder
	turns, longest := 0, ""
	for _, l := range lines {
		who := "KI"
		switch l.Role {
		case "user":
			who = "Kind"
			turns++
			if len(strings.Fields(l.Text)) > len(strings.Fields(longest)) {
				longest = l.Text
			}
		case "tap":
			who = "Kind (tippt)"
		}
		fmt.Fprintf(&b, "%s: %s\n", who, l.Text)
	}
	if turns == 0 {
		// Nothing the child said; just mark it as done.
		return a.db.addSummary(u.ID, lastID, summary{}, 0, "")
	}
	loc := localeFor(u.Lang)
	system := loc.SummaryPrompt
	if p := strings.TrimSpace(u.Profile); p != "" {
		system += "\n\n" + loc.ProfileIntro + p
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	s, err := a.talk.summarizer.Summarize(ctx, system, b.String())
	if err != nil {
		return err
	}
	return a.db.addSummary(u.ID, lastID, s, turns, longest)
}

// memoryContext is the prompt block with the newest memories, oldest first.
func memoryContext(loc *locale, mems []memory) string {
	if len(mems) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(loc.MemoriesIntro)
	for i := len(mems) - 1; i >= 0; i-- {
		ts, _ := time.Parse(time.RFC3339, mems[i].TS)
		fmt.Fprintf(&b, "- %s: %s\n", ts.Local().Format("02.01."), mems[i].Text)
	}
	return strings.TrimRight(b.String(), "\n")
}

func (a *app) summaryLoop() {
	tick := min(time.Minute, a.cfg.SummaryIdle)
	for range time.Tick(tick) {
		a.summarizeIdle(context.Background())
	}
}

func (a *app) adminMemories(w http.ResponseWriter, r *http.Request, _ *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	mems, err := a.db.memories(id, 100)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	sums, err := a.db.summaries(id, 30)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"memories": mems, "summaries": sums})
}

func (a *app) adminDeleteMemory(w http.ResponseWriter, r *http.Request, _ *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	if err := a.db.deleteMemory(id); err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}
