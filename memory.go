package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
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
	if a.talk.summarizer == nil || !a.backoff.ready(u.ID) {
		return nil
	}
	// One summary per child at a time (the goodbye and the periodic loop may meet).
	if !a.backoff.start(u.ID) {
		return nil
	}
	defer a.backoff.end(u.ID)
	latest, err := a.db.lastTranscriptTime(u.ID)
	if err != nil || latest.IsZero() || latest.After(quietSince) {
		return err // nothing yet, or the conversation is still going on
	}
	lines, lastID, fromID, err := a.db.unsummarized(u.ID)
	if err != nil || len(lines) == 0 {
		return err
	}
	at := lines[len(lines)-1].TS // memories carry the time of the conversation
	loc := localeFor(u.Lang)
	var b strings.Builder
	turns, longest := 0, ""
	for _, l := range lines {
		who, text := "KI", l.Text
		switch l.Role {
		case "user":
			who = "Kind"
			turns++
			if len(strings.Fields(l.Text)) > len(strings.Fields(longest)) {
				longest = l.Text
			}
		case "tap":
			// Like the report: plain words are a tapped picture; topic cards and the goodbye
			// button start with an emoji, which is not something the child did ("👋").
			who = "Kind (tippt ein Bild)"
			if !validTap(text) {
				_, label, _ := strings.Cut(text, " ") // "👋 Hallo": emoji, then the label
				who, text = "Kind (wählt das Thema)", label
				if label == loc.Goodbye.Label {
					who, text = "Kind (drückt den Knopf)", label
				}
			}
		}
		fmt.Fprintf(&b, "%s: %s\n", who, text)
	}
	if turns == 0 {
		// Nothing the child said; just mark it as done.
		return a.db.addSummary(u.ID, fromID, lastID, at, summary{}, 0, "")
	}
	system := loc.SummaryPrompt
	if p := strings.TrimSpace(u.Profile); p != "" {
		system += "\n\n" + loc.ProfileIntro + p
	}
	known, err := a.db.memories(u.ID, 30)
	if err != nil {
		return err
	}
	if len(known) > 0 {
		system += "\n\n" + loc.KnownMemoriesIntro
		for _, m := range known {
			system += "\n- " + m.Text
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	use := &usage{}
	s, err := a.talk.summarizer.Summarize(withUsage(ctx, use), system, b.String())
	if err := a.db.addUsage(u.ID, dayKey(time.Now()), 0, use); err != nil {
		log.Printf("usage: %v", err)
	}
	if errors.Is(err, errSummaryImpossible) || err != nil && a.backoff.failed(u.ID) {
		// Give up on these lines for good instead of paying for the same call again and again.
		log.Printf("summary user=%d: giving up: %v", u.ID, err)
		return a.db.addSummary(u.ID, fromID, lastID, at, summary{ParentNote: loc.SummaryFailed}, -1, "")
	}
	if err != nil {
		return err // retried later with backoff
	}
	a.backoff.ok(u.ID)
	return a.db.addSummary(u.ID, fromID, lastID, at, s, turns, longest)
}

// summaryBackoff spaces out retries after failed summaries: 2, 4, 8 … minutes, then gives up.
type summaryBackoff struct {
	mu      sync.Mutex
	next    map[int64]time.Time
	n       map[int64]int
	running map[int64]bool
}

// start marks a summary as running for the child; false if one is already running.
func (b *summaryBackoff) start(id int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running[id] {
		return false
	}
	b.running[id] = true
	return true
}

func (b *summaryBackoff) end(id int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.running, id)
}

const summaryMaxFailures = 5

func newSummaryBackoff() *summaryBackoff {
	return &summaryBackoff{next: map[int64]time.Time{}, n: map[int64]int{}, running: map[int64]bool{}}
}

func (b *summaryBackoff) ready(id int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return time.Now().After(b.next[id])
}

// failed records a failure and reports whether it is time to give up.
func (b *summaryBackoff) failed(id int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.n[id]++
	if b.n[id] >= summaryMaxFailures {
		delete(b.n, id)
		delete(b.next, id)
		return true
	}
	b.next[id] = time.Now().Add(time.Minute << b.n[id])
	return false
}

func (b *summaryBackoff) ok(id int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.n, id)
	delete(b.next, id)
}

// memoryContext is the prompt block with the newest memories, oldest first, dated relative to today.
func memoryContext(loc *locale, mems []memory, today time.Time) string {
	if len(mems) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(loc.MemoriesIntro)
	for i := len(mems) - 1; i >= 0; i-- {
		ts, _ := time.Parse(time.RFC3339, mems[i].TS)
		fmt.Fprintf(&b, "- %s: %s\n", loc.relativeDay(ts, today), mems[i].Text)
	}
	return strings.TrimRight(b.String(), "\n")
}

func (a *app) summaryLoop() {
	tick := min(time.Minute, a.cfg.SummaryIdle)
	last := time.Time{}
	for range time.Tick(tick) {
		a.summarizeIdle(context.Background())
		if time.Since(last) > time.Hour { // photos of past days and old data are not kept
			if err := a.db.purgeDayPhotos(time.Now()); err != nil {
				log.Printf("photos: %v", err)
			}
			if n, err := a.purgeExpired(time.Now()); err != nil {
				log.Printf("retention: %v", err)
			} else if n > 0 {
				log.Printf("retention: deleted %d old rows", n)
			}
			last = time.Now()
		}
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
