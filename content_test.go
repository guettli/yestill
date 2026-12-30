package main

import (
	"encoding/json"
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
		Rejected            []string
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
	}
	res := post(evs...)
	if res.Applied != 2 || res.Duplicates != 0 || strings.Join(res.Rejected, ",") != "bad,old,odd" {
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
	// The parents' report shows offline answers like online ones.
	var n int
	_ = a.db.db.QueryRow(`SELECT count(*) FROM game_log WHERE user_id = ? AND event_id IS NOT NULL`, kid.ID).Scan(&n)
	if n != 3 {
		t.Fatalf("logged events: %d", n)
	}
	if rec := do(t, h, httptest.NewRequest(http.MethodPost, "/api/game/events", strings.NewReader("{")), c); rec.Code != http.StatusBadRequest {
		t.Fatalf("broken body: %d", rec.Code)
	}
	if rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/content/manifest", nil), nil); rec.Code == 200 {
		t.Fatal("manifest without login")
	}
}
