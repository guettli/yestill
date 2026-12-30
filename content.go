package main

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Content for the app (app/): every game as data, so it can be played offline and updated before
// it is played, without a new app release.
//
//   GET  /api/content/manifest       the games, their version and whether they work offline
//   GET  /api/content/bank/{skill}   all cards of a game, each with a few prepared variants
//   GET  /api/game/cards             the child's learning state (boxes)
//   POST /api/game/events            answers given in the app (offline), applied once each
//
// The game code stays here: the server builds the tasks, the app only plays them. A bank is built
// once per server start; its version is the hash of its content, so it changes with every deploy
// that changes a game (and, as distractors are random, with every restart: the app then simply
// loads the bank again before the next round).

// contentMinApp is the oldest app version that understands the banks. Raise it when a bank needs
// an engine feature older apps lack; they keep playing their last bank and ask for an update.
const contentMinApp = 1

// bankVariants is how many versions of each task the bank holds (other distractors, other order).
const bankVariants = 4

// bankSkill is one game for the app.
type bankSkill struct {
	ID          string     `json:"id"`
	Emoji       string     `json:"emoji"`
	Label       string     `json:"label"`
	Levels      int        `json:"levels"`
	Silent      bool       `json:"silent,omitempty"`
	SpeakOnly   bool       `json:"speakOnly,omitempty"`
	Reading     bool       `json:"reading,omitempty"`
	RoundLength int        `json:"roundLength"`
	Offline     bool       `json:"offline"`
	Version     string     `json:"version"`
	Cards       []bankCard `json:"cards"`
}

type bankCard struct {
	Key   string `json:"key"`
	Level int    `json:"level"`
	Item  string `json:"item"`
	// Target: only for a child who practises this word (target words), like targetItems.
	Target   bool       `json:"target,omitempty"`
	Requires *cardRule  `json:"requires,omitempty"`
	Variants []bankTask `json:"variants"`
}

// bankTask is a task as the page gets it, plus what the server otherwise keeps to itself: the
// right answer and the sentence said after it.
type bankTask struct {
	gameTask
	Answer     string `json:"answer"`
	Said       string `json:"said"`
	EasyPrompt string `json:"easyPrompt,omitempty"`
	Help       string `json:"help,omitempty"`
	Repeat     bool   `json:"repeat,omitempty"`
	// Weekday (0 = Sunday): the task is only right on that day ("Welcher Tag ist heute?").
	Weekday *int `json:"weekday,omitempty"`
}

func newBankTask(t gameTask) bankTask {
	return bankTask{gameTask: t, Answer: t.answer, Said: t.said, EasyPrompt: t.easyPrompt, Help: t.help, Repeat: t.repeat}
}

// offlineSkill: answered by tapping, so it works without the server. Speaking needs speech
// recognition, which is online for now.
func offlineSkill(s *gameSkill) bool { return !s.SpeakOnly }

func roundLength(s *gameSkill) int {
	if s.roundLength > 0 {
		return s.roundLength
	}
	return gameSessionLength
}

// buildBank prepares all cards of a skill. now only fixes the week used for weekday tasks. The
// randomness is seeded per task (rnd), so the same games always give the same bank.
func buildBank(s *gameSkill, now time.Time) bankSkill {
	b := bankSkill{ID: s.ID, Emoji: s.Emoji, Label: s.Label, Levels: s.Levels, Silent: s.Silent, SpeakOnly: s.SpeakOnly,
		Reading: s.Reading, RoundLength: roundLength(s), Offline: offlineSkill(s), Cards: []bankCard{}}
	for level := 1; level <= s.Levels; level++ {
		add := func(item string, target bool) {
			c := bankCard{Key: cardKey(s.ID, level, item), Level: level, Item: item, Target: target}
			if s.requires != nil {
				c.Requires = s.requires(level, item)
			}
			build := func(variant uint64, day time.Time) bankTask {
				return newBankTask(finishTask(seeded(c.Key, variant, func() gameTask { return s.make(level, item, day) }), c.Key, s.ID, level))
			}
			// A task whose answer depends on the day ("Welcher Tag ist heute?") gets one variant per
			// weekday, Sunday first. Same seed each day: only the day can change the answer.
			var week []bankTask
			byDay := false
			for d := range 7 {
				day := now.AddDate(0, 0, d)
				for int(day.In(appLocation).Weekday()) != d {
					day = day.AddDate(0, 0, 1)
				}
				t := build(0, day)
				t.Weekday = &d
				week = append(week, t)
				byDay = byDay || t.Answer != week[0].Answer
			}
			if byDay {
				c.Variants = week
			} else {
				for v := range uint64(bankVariants) {
					c.Variants = append(c.Variants, build(v, now))
				}
			}
			b.Cards = append(b.Cards, c)
		}
		for _, it := range s.items(level) {
			add(it, false)
		}
		if s.targetItems != nil {
			for _, it := range s.targetItems(level) {
				if !slices.Contains(s.items(level), it) {
					add(it, true)
				}
			}
		}
	}
	// The version covers everything the app gets, and the bank format.
	body, _ := json.Marshal(struct {
		MinApp int
		Bank   bankSkill
	}{contentMinApp, b})
	sum := sha256.Sum256(body)
	b.Version = hex.EncodeToString(sum[:6])
	return b
}

func finishTask(t gameTask, key, skill string, level int) gameTask {
	t.Key, t.Skill, t.Level = key, skill, level
	if t.Choices == nil {
		t.Choices = []gameChoice{}
	}
	return t
}

// banks are built once, before the server serves (main): see rnd.
var banks = sync.OnceValue(func() map[string]bankSkill {
	out := map[string]bankSkill{}
	for _, s := range gameSkills {
		out[s.ID] = buildBank(s, time.Now())
	}
	return out
})

// bankCards are all cards of all banks by key: only these are answered in the app.
var bankCards = sync.OnceValue(func() map[string]bankCard {
	out := map[string]bankCard{}
	for _, b := range banks() {
		for _, c := range b.Cards {
			out[c.Key] = c
		}
	}
	return out
})

type manifestSkill struct {
	ID          string `json:"id"`
	Emoji       string `json:"emoji"`
	Label       string `json:"label"`
	Levels      int    `json:"levels"`
	Silent      bool   `json:"silent,omitempty"`
	SpeakOnly   bool   `json:"speakOnly,omitempty"`
	Reading     bool   `json:"reading,omitempty"`
	RoundLength int    `json:"roundLength"`
	Offline     bool   `json:"offline"`
	Version     string `json:"version"`
}

func (a *app) contentManifest(w http.ResponseWriter, r *http.Request, u *user) {
	bs := banks()
	skills := []manifestSkill{}
	for _, s := range gameSkills { // in the order of the games page
		b := bs[s.ID]
		skills = append(skills, manifestSkill{b.ID, b.Emoji, b.Label, b.Levels, b.Silent, b.SpeakOnly, b.Reading, b.RoundLength, b.Offline, b.Version})
	}
	writeJSON(w, map[string]any{"minApp": contentMinApp, "skills": skills})
}

func (a *app) contentBank(w http.ResponseWriter, r *http.Request, u *user) {
	b, ok := banks()[r.PathValue("skill")]
	if !ok {
		httpError(w, "no such game", http.StatusNotFound)
		return
	}
	etag := `"` + b.Version + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		writeJSON(w, b)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Add("Vary", "Accept-Encoding")
	zw := gzip.NewWriter(w)
	_ = json.NewEncoder(zw).Encode(b)
	_ = zw.Close()
}

// cardState is a card's learning state for the app.
type cardState struct {
	Key     string `json:"key"`
	Box     int    `json:"box"`
	Due     string `json:"due"`
	Reps    int    `json:"reps"`
	Lapses  int    `json:"lapses"`
	Correct int    `json:"correct"`
}

func (a *app) cardStates(userID int64) ([]cardState, error) {
	cards, err := a.db.gameCards(userID)
	if err != nil {
		return nil, err
	}
	out := []cardState{}
	for _, c := range cards {
		out = append(out, cardState{c.Key, c.Box, c.Due.UTC().Format(time.RFC3339), c.Reps, c.Lapses, c.Correct})
	}
	return out, nil
}

func (a *app) gameCardsList(w http.ResponseWriter, r *http.Request, u *user) {
	cs, err := a.cardStates(u.ID)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"cards": cs})
}

// gameEvent is one answer given in the app.
type gameEvent struct {
	ID      string `json:"id"` // made by the app (a UUID): a resent event counts once
	Key     string `json:"key"`
	Choice  string `json:"choice"`
	Outcome string `json:"outcome"` // right, wrong or helped
	Reward  bool   `json:"reward"`  // the easy task after a miss (keeps its schedule)
	TS      string `json:"ts"`      // RFC 3339, when it was answered
}

const (
	maxEvents   = 500
	maxEventAge = 60 * 24 * time.Hour // older answers are dropped: the device was offline too long
)

// gameEvents applies answers the app recorded, oldest first, each once, and returns the child's
// learning state afterwards (the app replaces its own with it).
func (a *app) gameEvents(w http.ResponseWriter, r *http.Request, u *user) {
	var req struct {
		Events []gameEvent `json:"events"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&req); err != nil || len(req.Events) > maxEvents {
		httpError(w, "bad request", http.StatusBadRequest)
		return
	}
	now := time.Now()
	oldest := now.Add(-maxEventAge)
	if a.cfg.RetentionDays > 0 { // the event ids of older answers are deleted: they could count twice
		oldest = maxTime(oldest, now.AddDate(0, 0, -a.cfg.RetentionDays))
	}
	type timed struct {
		e  gameEvent
		ts time.Time
	}
	var valid []timed
	rejected := []int{} // indexes into events
	for i, e := range req.Events {
		ts, err := time.Parse(time.RFC3339, e.TS)
		card, known := bankCards()[e.Key] // a card removed since: its answer is dropped
		if err != nil || !known || e.ID == "" || len(e.ID) > 64 || len(e.Choice) > 200 || ts.Before(oldest) ||
			!validOutcome(skillByID(card.Variants[0].Skill), e.Outcome) {
			rejected = append(rejected, i)
			continue
		}
		valid = append(valid, timed{e, minTime(ts, now)}) // a clock ahead is not the future
	}
	slices.SortStableFunc(valid, func(x, y timed) int { return x.ts.Compare(y.ts) })
	applied, dups := 0, 0
	for _, v := range valid {
		t := bankCards()[v.e.Key].Variants[0].gameTask
		dup, err := a.db.recordAnswerEvent(u.ID, v.e.ID, t, loggedChoice(v.e.Choice, "", v.e.Outcome == answerHelped), v.e.Outcome, v.e.Reward, v.ts)
		if err != nil {
			httpError(w, "internal error", http.StatusInternalServerError)
			return
		}
		if dup {
			dups++
		} else {
			applied++
		}
	}
	cs, err := a.cardStates(u.ID)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"applied": applied, "duplicates": dups, "rejected": rejected, "cards": cs})
}

// validOutcome: "helped" exists only where the server would say so too (a speaking game solved
// by tapping the help, a silent game's demo or memory with many turns in vain).
func validOutcome(s *gameSkill, outcome string) bool {
	switch outcome {
	case answerRight, answerWrong:
		return true
	case answerHelped:
		return s.SpeakOnly || s.Silent
	}
	return false
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
