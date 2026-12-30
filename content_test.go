package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Every card of every game is in its bank, each variant a valid task with its answer among the
// choices: the app plays them without the server.
func TestBanksHoldEveryCard(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, appLocation) // a Monday
	for _, s := range gameSkills {
		b := buildBank(s, now)
		if b.Version == "" || b.RoundLength <= 0 || b.Offline == s.SpeakOnly {
			t.Fatalf("%s: %+v", s.ID, b)
		}
		want := 0
		for level := 1; level <= s.Levels; level++ {
			want += len(s.items(level))
		}
		if len(b.Cards) < want {
			t.Fatalf("%s: %d cards, want at least %d", s.ID, len(b.Cards), want)
		}
		for _, c := range b.Cards {
			if _, _, _, ok := parseCardKey(c.Key); !ok || len(c.Variants) < bankVariants {
				t.Fatalf("%s: %+v", c.Key, c)
			}
			for _, v := range c.Variants {
				if v.Key != c.Key || v.Prompt == "" || v.Said == "" || v.Answer == "" {
					t.Fatalf("%s: variant %+v", c.Key, v)
				}
				if v.Memory == nil && !v.Repeat && !strings.Contains(choiceIDs(v.Choices), "|"+v.Answer+"|") {
					t.Fatalf("%s: answer %q not among %v", c.Key, v.Answer, v.Choices)
				}
			}
		}
	}
}

func choiceIDs(cs []gameChoice) string {
	out := "|"
	for _, c := range cs {
		out += c.ID + "|"
	}
	return out
}

// The same games give the same banks: a version changes only with a game, not with a restart.
// Only "Welcher Tag ist heute?" is a weekday task (random pattern lengths are not).
func TestBanksAreStable(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, appLocation)
	for _, s := range gameSkills {
		a, b := buildBank(s, now), buildBank(s, now.AddDate(0, 0, 3))
		if a.Version != b.Version {
			t.Errorf("%s: version %s, then %s", s.ID, a.Version, b.Version)
		}
		for _, c := range a.Cards {
			if (c.Variants[0].Weekday != nil) != (c.Key == "wochentage:1:heute") {
				t.Errorf("%s: weekday variants", c.Key)
			}
		}
	}
	// The variants differ (distractors, order), and online tasks stay random.
	b := buildBank(skillByID("hoeren"), now)
	if fmt.Sprint(b.Cards[0].Variants[0].Choices) == fmt.Sprint(b.Cards[0].Variants[1].Choices) {
		t.Errorf("variants alike: %v", b.Cards[0].Variants)
	}
	seen := map[string]bool{}
	for range 20 {
		task, _ := buildTask("hoeren:1:Apfel", now)
		seen[fmt.Sprint(task.Choices)] = true
	}
	if len(seen) < 2 {
		t.Error("online tasks are not random any more")
	}
}

// "Welcher Tag ist heute?" has one variant per weekday, each with its own answer.
func TestBankTodayByWeekday(t *testing.T) {
	b := buildBank(skillByID("wochentage"), time.Date(2026, 12, 14, 9, 0, 0, 0, appLocation))
	for _, c := range b.Cards {
		if c.Key != "wochentage:1:heute" {
			for _, v := range c.Variants {
				if v.Weekday != nil {
					t.Fatalf("%s: weekday variant", c.Key)
				}
			}
			continue
		}
		seen := map[int]string{}
		for _, v := range c.Variants {
			if v.Weekday == nil || v.Answer != weekdays[*v.Weekday] {
				t.Fatalf("variant %+v", v)
			}
			seen[*v.Weekday] = v.Answer
		}
		if len(seen) != 7 {
			t.Fatalf("weekdays: %v", seen)
		}
		return
	}
	t.Fatal("no today card")
}

// "Was passt nicht dazu?" needs the category known first: a rule the app can check.
func TestBankRequires(t *testing.T) {
	b := buildBank(skillByID("zusammen"), time.Now())
	for _, c := range b.Cards {
		if (c.Level == 2) != (c.Requires != nil) {
			t.Fatalf("%s: requires %+v", c.Key, c.Requires)
		}
		if c.Requires != nil && !strings.HasPrefix(c.Requires.KeyPrefix, "zusammen:1:") {
			t.Fatalf("%s: %+v", c.Key, c.Requires)
		}
	}
	rule := &cardRule{KeyPrefix: "zusammen:1:essen:", MinBox: 3}
	if rule.met([]gameCard{{Key: "zusammen:1:essen:Brot", Box: 2}}) || !rule.met([]gameCard{{Key: "zusammen:1:essen:Brot", Box: 3}}) {
		t.Fatal("rule")
	}
}

func TestContentAndEventsOverHTTP(t *testing.T) {
	a := testApp(t)
	_, _ = newUser(t, a, "papa")
	kid, c := newUser(t, a, "kid")
	_ = a.db.updateUser(kid.ID, userUpdate{Approved: ptr(true)})
	h := a.routes()
	get := func(path string, hdr ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if len(hdr) == 2 {
			req.Header.Set(hdr[0], hdr[1])
		}
		return do(t, h, req, c)
	}

	var man struct {
		MinApp int             `json:"minApp"`
		Skills []manifestSkill `json:"skills"`
	}
	if rec := get("/api/content/manifest"); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &man) != nil || man.MinApp < 1 || len(man.Skills) != len(gameSkills) {
		t.Fatalf("manifest: %d %s", rec.Code, rec.Body)
	}
	var uhr manifestSkill
	for _, s := range man.Skills {
		if s.ID == "uhr" {
			uhr = s
		}
		if s.ID == "benennen" && s.Offline {
			t.Fatal("speaking games are online only")
		}
	}
	rec := get("/api/content/bank/uhr")
	if zr := get("/api/content/bank/uhr", "Accept-Encoding", "gzip"); zr.Header().Get("Content-Encoding") != "gzip" || zr.Body.Len() > rec.Body.Len()/4 {
		t.Fatalf("gzip: %q, %d of %d bytes", zr.Header().Get("Content-Encoding"), zr.Body.Len(), rec.Body.Len())
	}
	var bank bankSkill
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &bank) != nil || bank.Version != uhr.Version || len(bank.Cards) == 0 ||
		bank.Cards[0].Variants[0].Answer == "" || bank.Cards[0].Variants[0].Clock == nil {
		t.Fatalf("bank: %d %.300s", rec.Code, rec.Body)
	}
	if rec := get("/api/content/bank/uhr", "If-None-Match", `"`+uhr.Version+`"`); rec.Code != http.StatusNotModified {
		t.Fatalf("unchanged bank: %d", rec.Code)
	}
	if rec := get("/api/content/bank/nope"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown game: %d", rec.Code)
	}

	post := func(events ...gameEvent) (out struct {
		Applied, Duplicates int
		Rejected            []int
		Cards               []cardState
	}) {
		body, _ := json.Marshal(map[string]any{"events": events})
		rec := do(t, h, httptest.NewRequest(http.MethodPost, "/api/game/events", strings.NewReader(string(body))), c)
		if rec.Code != 200 {
			t.Fatalf("events: %d %s", rec.Code, rec.Body)
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return
	}
	now := time.Now().UTC()
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	evs := []gameEvent{
		// sent in the wrong order: applied by time, so the right answer comes last
		{ID: "e2", Key: "uhr:1:3", Choice: "drei Uhr", Outcome: answerRight, TS: at(-time.Hour)},
		{ID: "e1", Key: "uhr:1:3", Choice: "vier Uhr", Outcome: answerWrong, TS: at(-2 * time.Hour)},
		{ID: "bad", Key: "nope:1:x", Choice: "x", Outcome: answerRight, TS: at(-time.Hour)},
		{ID: "old", Key: "uhr:1:4", Choice: "vier Uhr", Outcome: answerRight, TS: at(-maxEventAge - time.Hour)},
		{ID: "odd", Key: "uhr:1:4", Choice: "vier Uhr", Outcome: "maybe", TS: at(-time.Hour)},
		// keys of no card (also ones that crashed buildTask) and "helped" where it does not exist
		{ID: "k1", Key: "uhr:99:zzz", Choice: "x", Outcome: answerRight, TS: at(-time.Hour)},
		{ID: "k2", Key: "uhr:1:zzz", Choice: "x", Outcome: answerRight, TS: at(-time.Hour)},
		{ID: "k3", Key: "hoeren:0:", Choice: "x", Outcome: answerRight, TS: at(-time.Hour)},
		{ID: "h", Key: "uhr:1:4", Choice: "vier Uhr", Outcome: answerHelped, TS: at(-time.Hour)},
	}
	res := post(evs...)
	if res.Applied != 2 || res.Duplicates != 0 || fmt.Sprint(res.Rejected) != "[2 3 4 5 6 7 8]" {
		t.Fatalf("first batch: %+v", res)
	}
	var card cardState
	for _, cs := range res.Cards {
		if cs.Key == "uhr:1:3" {
			card = cs
		}
	}
	if card.Reps != 2 || card.Lapses != 1 || card.Correct != 1 || card.Box != nextBox(nextBox(0, false), true) {
		t.Fatalf("card after wrong, then right: %+v", card)
	}
	// The app did not get the answer and sends the batch again: nothing counts twice.
	if res := post(evs[:2]...); res.Applied != 0 || res.Duplicates != 2 {
		t.Fatalf("resent batch: %+v", res)
	}
	// The learning state alone, for a fresh app.
	var st struct{ Cards []cardState }
	if rec := get("/api/game/cards"); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &st) != nil || len(st.Cards) != 1 || st.Cards[0] != card {
		t.Fatalf("cards: %s", rec.Body)
	}
	// A clock ahead is not the future: the answer counts now.
	if res := post(gameEvent{ID: "e3", Key: "uhr:1:5", Choice: "fünf Uhr", Outcome: answerRight, TS: at(48 * time.Hour)}); res.Applied != 1 {
		t.Fatalf("future event: %+v", res)
	}
	// An answer from another device that arrives late counts, but the newer one keeps the box.
	res = post(gameEvent{ID: "e0", Key: "uhr:1:3", Choice: "vier Uhr", Outcome: answerWrong, TS: at(-3 * time.Hour)})
	for _, cs := range res.Cards {
		if cs.Key == "uhr:1:3" && (cs.Box != card.Box || cs.Due != card.Due || cs.Reps != 3 || cs.Lapses != 2) {
			t.Fatalf("late answer: %+v, before %+v", cs, card)
		}
	}
	// Silent games know "helped" (the demo); the parents see it marked 💡, and a choice cannot
	// pretend to be said (🎤).
	if res := post(gameEvent{ID: "s1", Key: "gleich:1:Apfel", Choice: "🎤 Apfel", Outcome: answerHelped, TS: at(-time.Minute)}); res.Applied != 1 {
		t.Fatalf("silent helped: %+v", res)
	}
	var logged string
	_ = a.db.db.QueryRow(`SELECT choice FROM game_log WHERE user_id = ? AND event_id = 's1'`, kid.ID).Scan(&logged)
	if logged != "💡 Apfel" {
		t.Fatalf("logged %q", logged)
	}
	// The parents' report shows offline answers like online ones.
	var n int
	_ = a.db.db.QueryRow(`SELECT count(*) FROM game_log WHERE user_id = ? AND event_id IS NOT NULL`, kid.ID).Scan(&n)
	if n != 5 {
		t.Fatalf("logged events: %d", n)
	}
	if rec := do(t, h, httptest.NewRequest(http.MethodPost, "/api/game/events", strings.NewReader("{")), c); rec.Code != http.StatusBadRequest {
		t.Fatalf("broken body: %d", rec.Code)
	}
	if rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/content/manifest", nil), nil); rec.Code == 200 {
		t.Fatal("manifest without login")
	}
}
