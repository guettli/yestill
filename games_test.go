package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEveryTaskIsValid(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	for _, s := range gameSkills {
		for level := 1; level <= s.Levels; level++ {
			items := s.items(level)
			if len(items) == 0 {
				t.Fatalf("%s level %d has no items", s.ID, level)
			}
			for _, it := range items {
				for range 5 { // distractors are random
					task, ok := buildTask(cardKey(s.ID, level, it), now)
					if !ok || task.Prompt == "" || task.said == "" || len(task.Choices) < 2 && !task.repeat && task.Memory == nil {
						t.Fatalf("%s/%d/%s: %+v", s.ID, level, it, task)
					}
					found, ids := 0, map[string]bool{}
					for _, c := range task.Choices {
						if ids[c.ID] {
							t.Fatalf("%s/%d/%s: duplicate choice %q", s.ID, level, it, c.ID)
						}
						ids[c.ID] = true
						if c.ID == task.answer {
							found++
						}
					}
					if found != 1 {
						t.Fatalf("%s/%d/%s: answer %q not among choices %+v", s.ID, level, it, task.answer, task.Choices)
					}
					// Tap games offer four answers, never an either-or: two would be guessing. Feelings
					// leave out look-alikes, which can leave three.
					want := 4
					if s.ID == "gefuehle" {
						want = 3
					}
					if !task.Silent && !task.SpeakOnly && !task.ParentConfirm && len(task.Choices) < want {
						t.Fatalf("%s/%d/%s: only %d choices", s.ID, level, it, len(task.Choices))
					}
				}
			}
		}
	}
}

func TestSomeTasksReadWell(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, appLocation) // a Monday
	for key, want := range map[string][2]string{
		"wochentage:1:heute":   {"Welcher Tag ist heute?", "Heute ist Montag."},
		"wochentage:2:Montag":  {"Heute ist Montag. Welcher Tag ist morgen?", "Nach Montag kommt Dienstag."},
		"wochentage:3:Sonntag": {"Heute ist Sonntag. Welcher Tag war gestern?", "Vor Sonntag kommt Samstag."},
		"uhr:1:3":              {"Wie spät ist es?", "Es ist drei Uhr."},
		"uhr:1:1":              {"Wie spät ist es?", "Es ist ein Uhr."},
		"uhr:2:3":              {"Wie spät ist es?", "Es ist halb vier."},
		"uhr:3:12":             {"Wie spät ist es?", "Es ist Viertel nach zwölf."},
		"hoeren:1:Apfel":       {"Zeig mir den Apfel.", "Das ist der Apfel."},
		"hoeren:1:Katze":       {"Zeig mir die Katze.", "Das ist die Katze."},
		"wo:2:unter:Katze":     {"Zeig mir: Die Katze ist unter dem Stuhl.", "Die Katze ist unter dem Stuhl."},
		"wo:1:in:Ball":         {"Zeig mir: Der Ball ist in der Kiste.", "Der Ball ist in der Kiste."},
		"wo:1:auf:Ente":        {"Zeig mir: Die Ente ist auf der Kiste.", "Die Ente ist auf der Kiste."},
		"wo:3:hinter:Hund":     {"Zeig mir: Der Hund ist hinter dem Baum.", "Der Hund ist hinter dem Baum."},
	} {
		task, ok := buildTask(key, now)
		if !ok || task.Prompt != want[0] || task.said != want[1] {
			t.Errorf("%s: %q / %q", key, task.Prompt, task.said)
		}
	}
}

func TestLeitnerBoxes(t *testing.T) {
	if nextBox(0, true) != 2 || nextBox(1, true) != 2 || nextBox(5, false) != 1 || nextBox(len(boxIntervals)-1, true) != len(boxIntervals)-1 {
		t.Fatal("box arithmetic")
	}
}

func TestAfterAMissComesSomethingKnown(t *testing.T) {
	now := time.Now()
	cards := []gameCard{
		{Key: "hoeren:1:Apfel", Skill: "hoeren", Level: 1, Box: 4, Due: now.Add(48 * time.Hour)},
		{Key: "uhr:1:3", Skill: "uhr", Level: 1, Box: 1, Due: now.Add(-time.Minute)},
	}
	for range 20 {
		sess := &gameSession{lastMiss: true}
		if got := chooseNext(sess, cards, now, "", false); got != "hoeren:1:Apfel" {
			t.Fatalf("after a miss: %s", got)
		}
	}
	// Otherwise the due card comes first.
	if got := chooseNext(&gameSession{}, cards, now, "", false); got != "uhr:1:3" {
		t.Fatalf("due first: %s", got)
	}
}

func TestLevelsUnlock(t *testing.T) {
	s := skillByID("uhr")
	var cards []gameCard
	if unlockedLevel(s, cards) != 1 {
		t.Fatal("start at level 1")
	}
	for _, h := range []string{"1", "2", "3"} {
		cards = append(cards, gameCard{Key: "uhr:1:" + h, Skill: "uhr", Level: 1, Box: 3})
	}
	if unlockedLevel(s, cards) != 2 {
		t.Fatal("three secure cards open level 2")
	}
}

func TestGameRoundOverHTTP(t *testing.T) {
	a := testApp(t)
	_, adminCookie := newUser(t, a, "papa")
	kid, c := newUser(t, a, "kid")
	_ = a.db.updateUser(kid.ID, userUpdate{Approved: ptr(true)})
	h := a.routes()
	next := func(q string) map[string]any {
		rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next"+q, nil), c)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("next: %s", rec.Body)
		}
		return out
	}
	answer := func(key, choice string) map[string]any {
		body, _ := json.Marshal(map[string]string{"key": key, "choice": choice})
		rec := do(t, h, httptest.NewRequest(http.MethodPost, "/api/game/answer", strings.NewReader(string(body))), c)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	first := next("?new=1")
	task := first["task"].(map[string]any)
	if first["audio"] == "" || task["prompt"] == "" {
		t.Fatalf("task: %+v", first)
	}
	// A new task has all its answers, never just two (except repeating: one parent button; "Was ist
	// das?" is answered by speaking, its help is an either-or; feelings can leave out look-alikes).
	n, k := len(task["choices"].([]any)), task["key"].(string)
	switch {
	case task["parentConfirm"] == true:
		if n != 1 {
			t.Fatalf("%s: %d choices", k, n)
		}
	case task["speakOnly"] == true:
	case strings.HasPrefix(k, "gefuehle:") && n >= 3:
	case n < 4:
		t.Fatalf("new task %s: %d choices", k, n)
	}
	// A wrong answer shows the right one ("Schau mal: …"), never "falsch", with praise to follow.
	res := answer(task["key"].(string), "nonsense")
	if res["correct"] != false || !strings.HasPrefix(res["text"].(string), "Schau mal:") || strings.Contains(res["text"].(string), "falsch") ||
		len(res["clips"].([]any)) != 2 || res["after"] == "" {
		t.Fatalf("miss: correct=%v text=%q", res["correct"], res["text"])
	}
	// The same task cannot be answered twice.
	if rec := do(t, h, httptest.NewRequest(http.MethodPost, "/api/game/answer", strings.NewReader(`{"key":"x","choice":"y"}`)), c); rec.Code != http.StatusConflict {
		t.Fatalf("stale answer: %d", rec.Code)
	}
	for i := 1; i < gameSessionLength; i++ {
		n := next("")
		tk := n["task"].(map[string]any)
		r := answer(tk["key"].(string), a.games.session(kid.ID).current.answer)
		if r["correct"] != true {
			t.Fatalf("right answer not accepted: %q", r["text"])
		}
	}
	if done := next(""); done["done"] != true {
		t.Fatalf("round should end after %d tasks: %+v", gameSessionLength, done)
	}
	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/admin/users/2/games", nil), adminCookie)
	if !strings.Contains(rec.Body.String(), `"answers"`) {
		t.Fatalf("progress: %s", rec.Body)
	}
}

func TestWeekdaysLeaveLevelOne(t *testing.T) {
	s := skillByID("wochentage")
	cards := []gameCard{{Key: "wochentage:1:heute", Skill: "wochentage", Level: 1, Box: 3}}
	if unlockedLevel(s, cards) != 2 {
		t.Fatal("a level with one item opens the next one when that item is secure")
	}
}

func TestWhereChoicesShareTheReference(t *testing.T) {
	for range 20 {
		task, _ := buildTask("wo:1:in:Katze", time.Now())
		for _, c := range task.Choices {
			if c.Scene.Ref != "📦" {
				t.Fatalf("all choices must show the box: %v", c.Scene)
			}
		}
	}
}

func TestRoundEndsAfterThreeMissesInARow(t *testing.T) {
	a := testApp(t)
	_, c := newUser(t, a, "kid")
	h := a.routes()
	for i := 0; i < 3; i++ {
		rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next", nil), c)
		var n map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &n)
		key := n["task"].(map[string]any)["key"].(string)
		body := `{"key":"` + key + `","choice":"nonsense"}`
		do(t, h, httptest.NewRequest(http.MethodPost, "/api/game/answer", strings.NewReader(body)), c)
	}
	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next", nil), c)
	if !strings.Contains(rec.Body.String(), `"done":true`) {
		t.Fatal("round should end after three misses in a row")
	}
}

func TestMoreGamesReadWell(t *testing.T) {
	now := time.Now()
	for key, want := range map[string][2]string{
		"zaehlen:1:3:Apfel":  {"Wie viele Äpfel sind das?", "Das sind drei Äpfel."},
		"zaehlen:1:1:Ente":   {"Wie viele Enten sind das?", "Das ist eine Ente."},
		"gegenteil:1:klein":  {"Der Elefant ist groß. Die Maus ist …", "Die Maus ist klein."},
		"gegenteil:1:hell":   {"In der Nacht ist es dunkel. Am Tag ist es …", "Am Tag ist es hell."},
		"geschichte:1:katze": {"Die Katze ist müde. Sie liegt auf dem Sofa. Was macht die Katze?", "Die Katze schläft."},
	} {
		task, ok := buildTask(key, now)
		if !ok || task.Prompt != want[0] || task.said != want[1] {
			t.Errorf("%s: %q / %q", key, task.Prompt, task.said)
		}
	}
	if task, _ := buildTask("zaehlen:1:2:Ente", now); task.Count == nil || task.Count.N != 2 || task.Choices[1].Emoji != "●●●●" {
		t.Errorf("counting: %+v / far distractor first: %+v", task.Count, task.Choices)
	}
}

func TestMatchSpokenChoice(t *testing.T) {
	cs := []gameChoice{{ID: "drei", Label: "3"}, {ID: "vier", Label: "4"}}
	for heard, want := range map[string]string{"drei": "drei", "Das sind 4.": "vier", "Drei!": "drei", "fünf": "", "": "", "drei oder vier": ""} {
		got, ok := matchSpokenChoice(heard, cs)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v", heard, got, ok)
		}
	}
	clock := []gameChoice{{ID: "drei Uhr", Label: "drei Uhr"}, {ID: "fünf Uhr", Label: "fünf Uhr"}}
	if got, _ := matchSpokenChoice("drei", clock); got != "drei Uhr" {
		t.Errorf("clock without 'Uhr': %q", got)
	}
	half := []gameChoice{{ID: "halb vier", Label: "halb vier"}, {ID: "halb drei", Label: "halb drei"}}
	if got, _ := matchSpokenChoice("halb vier", half); got != "halb vier" {
		t.Errorf("half: %q", got)
	}
	animals := []gameChoice{{ID: "Hund", Label: "Hund"}, {ID: "Katze", Label: "Katze"}}
	if got, _ := matchSpokenChoice("Hunde", animals); got != "Hund" {
		t.Errorf("plural: %q", got)
	}
	// "1" is not "11" (repeated letters fold, digits don't).
	for heard, want := range map[string]string{"1 Uhr": "ein Uhr", "Es ist 11 Uhr": "elf Uhr", "elf": "elf Uhr"} {
		if got, _ := matchSpokenChoice(heard, []gameChoice{{ID: "ein Uhr", Label: "ein Uhr"}, {ID: "elf Uhr", Label: "elf Uhr"}}); got != want {
			t.Errorf("%q: %q, want %q", heard, got, want)
		}
	}
	for heard, want := range map[string]string{"halb 1": "halb eins", "halb 11": "halb elf"} {
		if got, _ := matchSpokenChoice(heard, []gameChoice{{ID: "halb eins", Label: "halb eins"}, {ID: "halb elf", Label: "halb elf"}}); got != want {
			t.Errorf("%q: %q, want %q", heard, got, want)
		}
	}
	if got, _ := matchSpokenChoice("11 Uhr", []gameChoice{{ID: "ein Uhr", Label: "ein Uhr"}, {ID: "zwei Uhr", Label: "zwei Uhr"}}); got != "" {
		t.Errorf("11 Uhr taken as %q", got)
	}
	// One o'clock as "eins"; a half or quarter hour is not the full hour.
	hours := []gameChoice{{ID: "ein Uhr", Label: "ein Uhr"}, {ID: "zwei Uhr", Label: "zwei Uhr"}}
	for heard, want := range map[string]string{
		"eins": "ein Uhr", "1 Uhr": "ein Uhr", "Es ist ein Uhr.": "ein Uhr", "halb eins": "", "Viertel vor eins": "",
		"halb drei": "", "eins oder zwei": "", "dreiviertel eins": "", "drei viertel eins": "", "kurz vor eins": "",
		"fünf nach eins": "", "fast eins": "", "gleich zwei Uhr": "", "3 Viertel eins": "",
		"Der kurze Zeiger ist auf der eins.": "ein Uhr", "Es ist vorne ein Uhr.": "ein Uhr",
	} {
		if got, _ := matchSpokenChoice(heard, hours); got != want {
			t.Errorf("%q: %q, want %q", heard, got, want)
		}
	}
}

// The southern German quarters: "viertel drei" is 2:15, "dreiviertel drei" is 2:45.
func TestClockQuartersInSouthernWords(t *testing.T) {
	uhr := skillByID("uhr")
	for i := 0; i < 50; i++ {
		task := uhr.make(3, "2", time.Now()) // 2:15, with "Viertel vor drei" among the choices
		for heard, want := range map[string]string{
			"viertel drei": "Viertel nach zwei", "Viertel 3": "Viertel nach zwei", "Viertel nach zwei": "Viertel nach zwei",
			"dreiviertel drei": "Viertel vor drei", "drei viertel drei": "Viertel vor drei", "Dreiviertel 3": "Viertel vor drei",
			"3 Viertel drei": "Viertel vor drei", "3 Viertel 3": "Viertel vor drei", "3/4 3": "Viertel vor drei", "¾ drei": "Viertel vor drei",
		} {
			if !strings.Contains(fmt.Sprint(task.Choices), want) {
				t.Fatalf("%s not in %v", want, task.Choices)
			}
			if got, _ := matchSpokenChoice(heard, task.Choices); got != want {
				t.Errorf("%q: %q, want %q (choices %v)", heard, got, want, task.Choices)
			}
		}
		// 12 wraps to 1: 12:15 is "viertel eins", 12:45 "dreiviertel eins"; digits up to 12.
		twelve := uhr.make(3, "12", time.Now())
		for heard, want := range map[string]string{"viertel eins": "Viertel nach zwölf", "Viertel nach 12": "Viertel nach zwölf",
			"dreiviertel 1": "Viertel vor eins", "3 Viertel eins": "Viertel vor eins"} {
			if got, _ := matchSpokenChoice(heard, twelve.Choices); got != want {
				t.Errorf("12: %q: %q, want %q", heard, got, want)
			}
		}
		// "viertel 1" is 12:15, not 10:15 ("viertel 11").
		ten := uhr.make(3, "10", time.Now())
		if got, _ := matchSpokenChoice("viertel 1", ten.Choices); got == "Viertel nach zehn" {
			t.Errorf("viertel 1 taken as 10:15")
		}
		if got, _ := matchSpokenChoice("viertel 11", ten.Choices); got != "Viertel nach zehn" {
			t.Errorf("viertel 11: %q", got)
		}
		// "Viertel nach drei" (3:15) is not "viertel drei" (2:15).
		for _, c := range task.Choices {
			if c.ID == "Viertel nach drei" {
				if got, _ := matchSpokenChoice("viertel drei", task.Choices); got == "Viertel nach drei" {
					t.Errorf("viertel drei taken as 3:15")
				}
			}
		}
	}
}

// What children say instead of the preposition in "Wo ist …?".
func TestWhereAnswersInChildWords(t *testing.T) {
	var pools [][]string
	for _, p := range wherePools {
		pools = append(pools, p)
	}
	for _, c := range []struct{ heard, want string }{
		{"Die Katze ist drin.", "in"}, {"im Karton", "in"}, {"drauf", "auf"}, {"Da drunter!", "unter"},
		{"unterm Stuhl", "unter"}, {"daneben", "neben"}, {"hinten", "hinter"}, {"hinterm Baum", "hinter"},
		{"davor", "vor"}, {"vorm Baum", "vor"}, {"unter dem Stuhl", "unter"},
		{"Der Hund ist unten neben dem Stuhl.", "neben"}, {"Nein!", ""}, {"Rein!", ""},
		{"hinterm Stuhl", "hinter"}, {"auf dem Baum", "auf"}, {"unter der Kiste", "unter"},
	} {
		for _, pool := range pools {
			if !contains(pool, c.want) && c.want != "" {
				continue
			}
			var cs []gameChoice
			for _, r := range pool {
				cs = append(cs, gameChoice{ID: r, Label: r, Alt: whereAlts[r]})
			}
			if got, _ := matchSpokenChoice(c.heard, cs); got != c.want {
				t.Errorf("%q in %v: %q, want %q", c.heard, pool, got, c.want)
			}
		}
	}
	task, ok := buildTask("wo:1:in:Katze", time.Now())
	if !ok || len(task.Choices[0].Alt) == 0 {
		t.Fatalf("scene choices without child words: %+v", task.Choices)
	}
	// Four different scenes with the same reference object, also for a new task.
	wo := skillByID("wo")
	for level := 1; level <= wo.Levels; level++ {
		for _, it := range wo.items(level) {
			key := cardKey("wo", level, it)
			task, _ := buildTask(key, time.Now())
			cs := task.Choices
			ids := map[string]bool{}
			for _, c := range cs {
				ids[c.ID] = true
				if c.Scene == nil || c.Scene.Rel != c.ID || c.Scene.Ref != cs[0].Scene.Ref || !contains(wherePools[whereRef(task.answer).Word], c.ID) {
					t.Errorf("%s: scene %+v", key, c.Scene)
				}
			}
			if len(cs) != 4 || len(ids) != 4 || !ids[task.answer] {
				t.Errorf("%s: choices %+v, answer %q", key, cs, task.answer)
			}
		}
	}
}

type fixedSTT struct {
	fakeAI
	text string
}

func (f *fixedSTT) Transcribe(ctx context.Context, audio []byte, filename string, loc *locale, hint string) (string, error) {
	return f.text, nil
}

func TestSpokenGameAnswer(t *testing.T) {
	a := testApp(t)
	_, c := newUser(t, a, "kid")
	h := a.routes()
	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next?skill=hoeren", nil), c)
	var n map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &n)
	key := n["task"].(map[string]any)["key"].(string)
	answer := a.games.session(1).current.answer
	spoken := func(text string) map[string]any {
		a.talk.stt = &fixedSTT{text: text}
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		_ = mw.WriteField("key", key)
		fw, _ := mw.CreateFormFile("audio", "a.webm")
		_, _ = fw.Write([]byte("x"))
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/api/game/spoken", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		var out map[string]any
		_ = json.Unmarshal(do(t, h, req, c).Body.Bytes(), &out)
		return out
	}
	// Not understood: a gentle hint, nothing recorded, the task stays open.
	if out := spoken("ähm"); out["understood"] != false {
		t.Fatalf("unclear: %v", out["text"])
	}
	// Said the right word: extra praise for speaking.
	out := spoken("Das ist " + answer)
	if out["correct"] != true || !strings.HasPrefix(out["text"].(string), "Super gesagt!") {
		t.Fatalf("spoken right: correct=%v text=%v", out["correct"], out["text"])
	}
}

func TestSpokenFormsWithDigits(t *testing.T) {
	clock := []gameChoice{{ID: "drei Uhr", Label: "drei Uhr"}, {ID: "sieben Uhr", Label: "sieben Uhr"}}
	for heard, want := range map[string]string{"Es ist 3 Uhr.": "drei Uhr", "sieben": "sieben Uhr"} {
		if got, _ := matchSpokenChoice(heard, clock); got != want {
			t.Errorf("%q: %q", heard, got)
		}
	}
	half := []gameChoice{{ID: "halb vier", Label: "halb vier"}, {ID: "halb acht", Label: "halb acht"}}
	if got, _ := matchSpokenChoice("halb 4", half); got != "halb vier" {
		t.Errorf("halb 4: %q", got)
	}
	one := []gameChoice{{ID: "eins", Label: "1", Emoji: "●"}, {ID: "drei", Label: "3", Emoji: "●●●"}}
	if got, _ := matchSpokenChoice("ein Apfel", one); got != "eins" {
		t.Errorf("ein Apfel: %q", got)
	}
	// "ein" alone is in too many sentences to stand for "ein Uhr".
	oneClock := []gameChoice{{ID: "ein Uhr", Label: "ein Uhr"}, {ID: "fünf Uhr", Label: "fünf Uhr"}}
	if got, _ := matchSpokenChoice("ein Hund", oneClock); got != "" {
		t.Errorf("ein Hund: %q", got)
	}
}

func TestSpokenWrongAnswerIsNotCounted(t *testing.T) {
	a := testApp(t)
	_, c := newUser(t, a, "kid")
	h := a.routes()
	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next?skill=hoeren", nil), c)
	var n map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &n)
	key := n["task"].(map[string]any)["key"].(string)
	cur := a.games.session(1).current
	wrong := ""
	for _, ch := range cur.Choices {
		if ch.ID != cur.answer {
			wrong = ch.Label
		}
	}
	a.talk.stt = &fixedSTT{text: wrong}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("key", key)
	fw, _ := mw.CreateFormFile("audio", "a.webm")
	_, _ = fw.Write([]byte("x"))
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/game/spoken", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if !strings.Contains(do(t, h, req, c).Body.String(), `"understood":false`) {
		t.Fatal("a wrong spoken answer must only give the hint")
	}
	if cards, _ := a.db.gameCards(1); len(cards) != 0 {
		t.Fatalf("nothing may be recorded: %+v", cards)
	}
}

func TestThirdBatchReadsWell(t *testing.T) {
	now := time.Now()
	for key, want := range map[string][2]string{
		"gefuehle:1:traurig":        {"Wer ist traurig?", "Dieses Kind ist traurig."},
		"gefuehle:2:traurig":        {"Lea hat ihr Eis fallen lassen. Wie fühlt sich Lea?", "Lea ist traurig."},
		"gefuehle:2:Angst":          {"Plötzlich macht es neben Ben ganz laut BUMM! Wie fühlt sich Ben?", "Ben hat Angst."},
		"gefuehle:2:überrascht":     {"Lea macht die Tür auf. Da steht Oma! Wie fühlt sich Lea?", "Lea ist überrascht."},
		"tiere:1:Kuh":               {"Wer macht Muh?", "Die Kuh macht Muh."},
		"tiere:1:Schaf":             {"Wer macht Mäh?", "Das Schaf macht Mäh."},
		"zusammen:1:essen:Apfel":    {"Was kann man essen?", "Einen Apfel kann man essen."},
		"zusammen:1:essen:Käse":     {"Was kann man essen?", "Käse kann man essen."},
		"zusammen:1:anziehen:Jacke": {"Was kann man anziehen?", "Eine Jacke kann man anziehen."},
		"zusammen:1:anziehen:Socke": {"Was kann man anziehen?", "Socken kann man anziehen."},
		"zusammen:1:tier:Pferd":     {"Was ist ein Tier?", "Ein Pferd ist ein Tier."},
		"zusammen:1:fahren:Bus":     {"Womit kann man fahren?", "Mit dem Bus kann man fahren."},
		"zusammen:1:fahren:Fahrrad": {"Womit kann man fahren?", "Mit dem Fahrrad kann man fahren."},
	} {
		task, ok := buildTask(key, now)
		if !ok || task.Prompt != want[0] || task.said != want[1] {
			t.Errorf("%s: %q / %q", key, task.Prompt, task.said)
		}
	}
}

// Every feeling task must have exactly one fair answer.
func TestFeelingsAreUnambiguous(t *testing.T) {
	for _, f := range feelings {
		if !strings.Contains(f.Situation, f.Name) {
			t.Errorf("%s: %q is not in the situation", f.Word, f.Name)
		}
		for level := f.Level; level <= 2; level++ {
			for range 30 {
				task, _ := buildTask(cardKey("gefuehle", level, f.Word), time.Now())
				for _, c := range task.Choices {
					if c.ID != f.Word && contains(f.Not, c.ID) {
						t.Fatalf("%s level %d: %q would also be fair", f.Word, level, c.ID)
					}
					if level == 1 && (c.ID == "Angst" || c.ID == "überrascht") {
						t.Fatalf("level 1 must not show %q", c.ID)
					}
				}
			}
		}
	}
}

func TestNamingByTapIsHelpedNotSolved(t *testing.T) {
	a := testApp(t)
	_, c := newUser(t, a, "kid")
	h := a.routes()
	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next?skill=benennen", nil), c)
	var n map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &n)
	task := n["task"].(map[string]any)
	if task["speakOnly"] != true {
		t.Fatalf("naming must be speak-only: %v", task["prompt"])
	}
	answer := a.games.session(1).current.answer
	body := `{"key":"` + task["key"].(string) + `","choice":"` + answer + `"}`
	var res map[string]any
	_ = json.Unmarshal(do(t, h, httptest.NewRequest(http.MethodPost, "/api/game/answer", strings.NewReader(body)), c).Body.Bytes(), &res)
	if res["correct"] != true || !strings.Contains(res["text"].(string), "Sag du mal: "+answer) {
		t.Fatalf("helped: correct=%v text=%v", res["correct"], res["text"])
	}
	cards, _ := a.db.gameCards(1)
	if len(cards) != 1 || cards[0].Box != 1 || cards[0].Lapses != 0 {
		t.Fatalf("a tapped naming task must come back soon, without a lapse: %+v", cards)
	}
	if n["helpAudio"] == nil || n["helpAudio"] == "" {
		t.Fatal("naming tasks bring their spoken help")
	}
}

func TestNamingTasksRead(t *testing.T) {
	for key, want := range map[string][2]string{
		"benennen:1:Löffel": {"Was ist das?", "Das ist ein Löffel."},
		"benennen:1:Sonne":  {"Was ist das?", "Das ist eine Sonne."},
		"benennen:2:Kuh":    {"Was sagt die Kuh?", "Die Kuh sagt Muh."},
	} {
		task, ok := buildTask(key, time.Now())
		if !ok || task.Prompt != want[0] || task.said != want[1] || !task.SpeakOnly {
			t.Errorf("%s: %q / %q", key, task.Prompt, task.said)
		}
	}
}

func TestHelpedNamingClimbsToBoxTwoOnly(t *testing.T) {
	a := testApp(t)
	u, _ := newUser(t, a, "kid")
	task, _ := buildTask("benennen:1:Hund", time.Now())
	for i, want := range []int{1, 2, 2, 2} {
		if err := a.db.recordAnswer(u.ID, task, "💡 Hund", answerHelped, false, time.Now()); err != nil {
			t.Fatal(err)
		}
		cards, _ := a.db.gameCards(u.ID)
		if cards[0].Box != want || cards[0].Lapses != 0 {
			t.Fatalf("helped #%d: box %d lapses %d, want box %d", i+1, cards[0].Box, cards[0].Lapses, want)
		}
	}
	// Saying it moves it on.
	_ = a.db.recordAnswer(u.ID, task, "🎤 Hund", answerRight, false, time.Now())
	if cards, _ := a.db.gameCards(u.ID); cards[0].Box != 3 {
		t.Fatalf("spoken: box %d", cards[0].Box)
	}
}

func TestSoundsSaidOnce(t *testing.T) {
	cs := []gameChoice{{ID: "Wau wau", Label: "Wau wau"}, {ID: "Muh", Label: "Muh"}}
	for heard, want := range map[string]string{"Wau": "Wau wau", "Wauwau!": "Wau wau", "Muuuh": "Muh", "Wau wau": "Wau wau"} {
		if got, _ := matchSpokenChoice(heard, cs); got != want {
			t.Errorf("%q: %q", heard, got)
		}
	}
	alt := []gameChoice{{ID: "Hund", Label: "Hund", Alt: []string{"Wauwau"}}, {ID: "Katze", Label: "Katze"}}
	if got, _ := matchSpokenChoice("Ein Wauwau!", alt); got != "Hund" {
		t.Errorf("alt word: %q", got)
	}
}

func TestSpeakOnlyIsLimitedInMixedRounds(t *testing.T) {
	now := time.Now()
	var cards []gameCard
	for _, n := range namingNouns {
		cards = append(cards, gameCard{Key: cardKey("benennen", 1, n.Word), Skill: "benennen", Level: 1, Box: 1, Due: now.Add(-time.Hour)})
	}
	// Without a microphone (or after two in a round) no naming task, even when many are due.
	for range 20 {
		if k := chooseNext(&gameSession{}, cards, now, "", true); strings.HasPrefix(k, "benennen:") {
			t.Fatalf("naming chosen without speech: %s", k)
		}
	}
	// Never the easy task after a miss.
	cards = append(cards, gameCard{Key: "uhr:1:3", Skill: "uhr", Level: 1, Box: 2, Due: now.Add(time.Hour)})
	for i := range cards {
		if cards[i].Skill == "benennen" {
			cards[i].Box = 5
		}
	}
	for range 20 {
		if k := chooseNext(&gameSession{lastMiss: true}, cards, now, "", false); k != "uhr:1:3" {
			t.Fatalf("after a miss: %s", k)
		}
	}
}

func TestOddOneOut(t *testing.T) {
	for _, c := range categories {
		for _, o := range c.Others {
			task, ok := buildTask(cardKey("zusammen", 2, c.ID+":"+o.Word), time.Now())
			if !ok || task.Prompt != "Was passt nicht dazu?" || task.answer != o.Word || len(task.Choices) != 4 {
				t.Fatalf("%s/%s: %+v", c.ID, o.Word, task)
			}
			for _, ch := range task.Choices[1:] {
				for _, x := range c.Others {
					if ch.ID == x.Word {
						t.Fatalf("%s: two odd ones: %v", c.ID, task.Choices)
					}
				}
			}
			if task.easyPrompt != c.Not || c.Not == "" {
				t.Fatalf("easy prompt: %q", task.easyPrompt)
			}
		}
	}
	task, _ := buildTask("zusammen:2:essen:Schuh", time.Now())
	if task.said != "Der Schuh passt nicht. Die anderen kann man essen." {
		t.Errorf("said: %q", task.said)
	}
}

func TestOddOneOutOnlyForKnownCategories(t *testing.T) {
	now := time.Now()
	var cards []gameCard
	// All level-1 cards seen, "essen" well known: level 2 is open, but only for "essen".
	for _, c := range categories {
		for _, m := range c.Members {
			box := 2
			if c.ID == "essen" {
				box = 3
			}
			cards = append(cards, gameCard{Key: cardKey("zusammen", 1, c.ID+":"+m.Word), Skill: "zusammen", Level: 1, Box: box, Due: now.Add(time.Hour)})
		}
	}
	for range 30 {
		k := chooseNext(&gameSession{}, cards, now, "zusammen", false)
		if strings.HasPrefix(k, "zusammen:2:") && !strings.HasPrefix(k, "zusammen:2:essen:") {
			t.Fatalf("odd one out for an unknown category: %s", k)
		}
	}
}

func TestRepeatMatch(t *testing.T) {
	for _, c := range []struct {
		heard, sentence string
		said, needed    int
	}{
		{"Der Hund bellt", "Der Hund bellt.", 2, 2},
		{"Hund bellt!", "Der Hund bellt.", 2, 2}, // small words are not required
		{"Hund", "Der Hund bellt.", 1, 2},
		{"ich spiel mit ball", "Ich spiele mit dem Ball.", 3, 3},
		{"", "Mama lacht.", 0, 2},
		{"i esse", "Ich esse.", 2, 2},
		{"Hun bell", "Der Hund bellt.", 2, 2},
		{"atze schläf", "Die Katze schläft.", 2, 2},
		{"mal", "Ich male.", 0, 2},
		{"und", "Der Hund bellt.", 0, 2},
	} {
		said, needed := repeatMatch(c.heard, c.sentence)
		if said != c.said || needed != c.needed {
			t.Errorf("%q / %q: %d/%d", c.heard, c.sentence, said, needed)
		}
	}
}

func TestRepeatTasks(t *testing.T) {
	s := skillByID("nachsprechen")
	for level := 1; level <= s.Levels; level++ {
		for _, it := range s.items(level) {
			task, ok := buildTask(cardKey("nachsprechen", level, it), time.Now())
			if !ok || !task.repeat || !task.SpeakOnly || !task.ParentConfirm || task.said != it+"." || task.Question != task.said {
				t.Fatalf("%d/%s: %+v", level, it, task)
			}
			if _, needed := repeatMatch("", task.said); needed < level || needed > level+1 {
				t.Errorf("level %d sentence %q has %d required words", level, task.said, needed)
			}
		}
	}
}

func TestRepeatOK(t *testing.T) {
	if repeatOK(1, 2) || !repeatOK(2, 2) || !repeatOK(2, 3) || repeatOK(1, 3) {
		t.Fatal("two words: both; three or more: all but one")
	}
}

func TestEveryGameExplainsItself(t *testing.T) {
	for _, s := range gameSkills {
		if gameIntro[s.ID] == "" && !s.Silent { // silent games show the answer once instead
			t.Errorf("skill %s has no intro", s.ID)
		}
	}
	pics := []gameChoice{{ID: "a", Emoji: "🍎"}, {ID: "b", Emoji: "🍌"}}
	words := []gameChoice{{ID: "a", Label: "drei Uhr"}, {ID: "b", Label: "vier Uhr"}}
	for _, c := range []struct {
		t    gameTask
		mic  bool
		want string
	}{
		{gameTask{Skill: "hoeren", Choices: pics}, true, "Hör gut zu. Dann tipp auf das richtige Bild."},
		{gameTask{Skill: "uhr", Choices: words}, true, "Schau auf die Uhr. Dann tipp auf die richtige Antwort. Oder tipp auf 🎤 und sag es."},
		{gameTask{Skill: "benennen", SpeakOnly: true, Choices: words}, true, "Schau das Bild an. Tipp auf 🎤. Dann sag es laut."},
		{gameTask{Skill: "nachsprechen", SpeakOnly: true, ParentConfirm: true}, false, "Hör gut zu. Sag den Satz nach. Mama oder Papa tippen dann auf 👍."},
		{gameTask{Skill: "zaehlen", Count: &gameCount{N: 3}, Choices: pics}, true, "Tipp auf jedes Ding und zähl mit. Dann tipp auf die richtige Zahl. Oder tipp auf 🎤 und sag es."},
		{gameTask{Skill: "hoeren", Choices: pics}, false, "Hör gut zu. Dann tipp auf das richtige Bild."},
	} {
		if got := howto(c.t, c.mic); got != c.want {
			t.Errorf("%s: %q", c.t.Skill, got)
		}
	}
}

func TestInstructionSpokenOncePerRound(t *testing.T) {
	a := testApp(t)
	_, c := newUser(t, a, "kid")
	h := a.routes()
	get := func(q string) map[string]any {
		rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next?skill=hoeren"+q, nil), c)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	first := get("&new=1")
	if first["howto"] == "" || first["howtoAudio"] == nil {
		t.Fatalf("first task: %v %v", first["howto"], first["howtoAudio"] != nil)
	}
	if second := get(""); second["howto"] != first["howto"] || second["howtoAudio"] != nil {
		t.Fatalf("second task: %v %v", second["howto"], second["howtoAudio"] != nil)
	}
	if again := get("&new=1"); again["howtoAudio"] == nil {
		t.Fatal("a new round explains again")
	}
}

func TestTargetNamingKeys(t *testing.T) {
	got := targetNamingKeys("Schuhe anziehen\nder Ball\n  Kühe \nBagger\n\n")
	want := map[string]bool{"benennen:1:Schuh": true, "benennen:1:Ball": true, "benennen:1:Kuh": true}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k := range want {
		if !got[k] {
			t.Errorf("missing %s in %v", k, got)
		}
	}
	if len(targetNamingKeys("")) != 0 {
		t.Error("no target words: no keys")
	}
}

// New naming cards start with the child's target words; without them every word can come.
func TestNamingStartsWithTargetWords(t *testing.T) {
	now := time.Now()
	for i := 0; i < 30; i++ {
		sess := &gameSession{targets: targetNamingKeys("Ball")}
		if k := chooseNext(sess, nil, now, "benennen", false); k != "benennen:1:Ball" {
			t.Fatalf("got %s, want the target word first", k)
		}
	}
	// A target word already seen: the other new words come as before.
	cards := []gameCard{{Key: "benennen:1:Ball", Skill: "benennen", Level: 1, Box: 2, Due: now.Add(time.Hour)}}
	sess := &gameSession{targets: targetNamingKeys("Ball")}
	if k := chooseNext(sess, cards, now, "benennen", false); k == "benennen:1:Ball" || !strings.HasPrefix(k, "benennen:1:") {
		t.Fatalf("got %s", k)
	}
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		seen[chooseNext(&gameSession{}, nil, now, "benennen", false)] = true
	}
	if len(seen) < 5 {
		t.Errorf("without target words the new words vary: %v", seen)
	}
}

func TestNamingAPIUsesTheChildsTargetWords(t *testing.T) {
	a := testApp(t)
	u, c := newUser(t, a, "kid")
	words := "Pferd reiten"
	if err := a.db.updateUser(u.ID, userUpdate{TargetWords: &words}); err != nil {
		t.Fatal(err)
	}
	rec := do(t, a.routes(), httptest.NewRequest(http.MethodGet, "/api/game/next?skill=benennen", nil), c)
	var n map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &n)
	task, _ := n["task"].(map[string]any)
	if task == nil || task["key"] != "benennen:1:Pferd" {
		t.Fatalf("first naming task: %s", rec.Body)
	}
}

// Level 2 is open (three secure naming words): a target word still comes first.
func TestTargetWordFirstAfterLevelTwoOpens(t *testing.T) {
	now := time.Now()
	var cards []gameCard
	for _, w := range []string{"Apfel", "Hund", "Katze"} {
		cards = append(cards, gameCard{Key: cardKey("benennen", 1, w), Skill: "benennen", Level: 1, Box: 3, Due: now.Add(72 * time.Hour)})
	}
	if l := unlockedLevel(skillByID("benennen"), cards); l != 2 {
		t.Fatalf("level %d, want 2", l)
	}
	for i := 0; i < 50; i++ {
		sess := &gameSession{targets: targetNamingKeys("Pferd")}
		if k := chooseNext(sess, cards, now, "benennen", false); k != "benennen:1:Pferd" {
			t.Fatalf("got %s, want the target word first", k)
		}
	}
}

// No naming word (or other word for it) may count as another picture: a child saying "Eis"
// must not solve "Ei". Pictures must be unique too.
func TestNamingWordsAreDistinct(t *testing.T) {
	said := map[string][]string{}
	emojis := map[string]string{}
	for _, n := range namingNouns {
		if _, dup := said[n.Word]; dup {
			t.Errorf("%s is twice in namingNouns", n.Word)
		}
		said[n.Word] = append([]string{n.Word}, namingAlts[n.Word]...)
		if other, ok := emojis[n.Emoji]; ok {
			t.Errorf("%s and %s share the picture %s", n.Word, other, n.Emoji)
		}
		emojis[n.Emoji] = n.Word
		if n.Article != "der" && n.Article != "die" && n.Article != "das" {
			t.Errorf("%s: article %q", n.Word, n.Article)
		}
	}
	for a, words := range said {
		for b, other := range said {
			if a == b {
				continue
			}
			for _, w := range words {
				for _, o := range other {
					if saysWord(w, o) {
						t.Errorf("saying %q (for %s) would also count as %s (%q)", w, a, b, o)
					}
				}
			}
		}
	}
	for alt := range namingAlts {
		if _, ok := said[alt]; !ok {
			t.Errorf("namingAlts has %s, which is not a naming word", alt)
		}
	}
}

func TestSoundAlikesAreNotOfferedTogether(t *testing.T) {
	var pool []string
	for _, n := range namingNouns {
		pool = append(pool, n.Word)
	}
	for _, pair := range [][2]string{{"Brot", "Boot"}, {"Tasse", "Tasche"}, {"Hase", "Hose"}, {"Hase", "Nase"},
		{"Maus", "Haus"}, {"Hand", "Hund"}, {"Bus", "Fuß"}} {
		if !contains(soundAlikes(pair[0], pool), pair[1]) || !contains(soundAlikes(pair[1], pool), pair[0]) {
			t.Errorf("%s and %s sound alike", pair[0], pair[1])
		}
	}
	for _, pair := range [][2]string{{"Apfel", "Ball"}, {"Hose", "Nase"}, {"Hund", "Katze"}} {
		if contains(soundAlikes(pair[0], []string{pair[1]}), pair[1]) {
			t.Errorf("%s and %s are different enough", pair[0], pair[1])
		}
	}
	for i := 0; i < 300; i++ {
		task, _ := buildTask("benennen:1:Brot", time.Now())
		for _, c := range task.Choices {
			if c.ID == "Boot" {
				t.Fatal("the help offers Brot and Boot together")
			}
		}
	}
}

// A new child's first mixed round brings picture tasks, not the clock or weekdays (written
// answers). Chosen on purpose (or after a few secure tasks) they come as before.
func TestReadingSkillsWaitInMixedRounds(t *testing.T) {
	now := time.Now()
	sess := &gameSession{}
	for i := 0; i < 40; i++ {
		k := chooseNext(sess, nil, now, "", false)
		if s := skillByID(strings.Split(k, ":")[0]); s == nil || s.Reading {
			t.Fatalf("first mixed round offered %s", k)
		}
		sess.recent = nil
	}
	if k := chooseNext(&gameSession{}, nil, now, "uhr", false); !strings.HasPrefix(k, "uhr:") {
		t.Fatalf("chosen on purpose: got %s", k)
	}
	var cards []gameCard
	for i, w := range []string{"Apfel", "Hund", "Katze", "Ball", "Haus"} {
		cards = append(cards, gameCard{Key: cardKey("benennen", 1, w), Skill: "benennen", Level: 1, Box: 3, Due: now.Add(time.Duration(i+1) * 24 * time.Hour)})
	}
	reading := false
	sess = &gameSession{}
	for i := 0; i < 40 && !reading; i++ {
		k := chooseNext(sess, cards, now, "", true)
		reading = skillByID(strings.Split(k, ":")[0]).Reading
	}
	if !reading {
		t.Error("after five secure tasks the reading games come in mixed rounds too")
	}
	// After a miss the easy task is never a reading task.
	for i := 0; i < 40; i++ {
		k := chooseNext(&gameSession{lastMiss: true}, nil, now, "", false)
		if skillByID(strings.Split(k, ":")[0]).Reading {
			t.Fatalf("easy task after a miss: %s", k)
		}
	}
}

func TestWordChoices(t *testing.T) {
	clock := gameTask{Choices: []gameChoice{{ID: "a", Label: "drei Uhr"}, {ID: "b", Label: "fünf Uhr"}}}
	if !wordChoices(clock) {
		t.Error("clock answers are words")
	}
	pics := gameTask{Choices: []gameChoice{{Label: "Hund", Emoji: "🐶"}, {Label: "Katze", Emoji: "🐱"}}}
	if wordChoices(pics) {
		t.Error("pictures need no reading")
	}
	if wordChoices(gameTask{SpeakOnly: true, Choices: clock.Choices}) {
		t.Error("speak-only tasks keep their own help")
	}
}

func TestGameNextReadsWrittenAnswersAndCues(t *testing.T) {
	a := testApp(t)
	_, c := newUser(t, a, "kid")
	h := a.routes()
	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next?new=1&skill=uhr", nil), c)
	var n map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &n)
	task, _ := n["task"].(map[string]any)
	audio, _ := n["choiceAudio"].(map[string]any)
	choices, _ := task["choices"].([]any)
	if len(choices) < 2 || len(audio) != len(choices) {
		t.Fatalf("every clock answer must be read aloud: %s", rec.Body)
	}
	for _, c := range choices {
		if s, _ := audio[c.(map[string]any)["id"].(string)].(string); s == "" {
			t.Errorf("no audio for %v", c)
		}
	}
	rec = do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next?new=1&skill=tiere", nil), c)
	n = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &n)
	if _, ok := n["choiceAudio"]; ok {
		t.Fatalf("pictures are not read: %s", rec.Body)
	}
	rec = do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/cues", nil), c)
	var cues map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &cues)
	for _, k := range []string{"tap", "notHeard", "end", "words"} {
		if cues[k] == "" {
			t.Errorf("cue %s missing: %s", k, rec.Body)
		}
	}
	rec = do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/picker-cues", nil), c)
	cues = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &cues)
	for _, k := range []string{"pick", "skill:", "skill:benennen"} {
		if cues[k] == "" {
			t.Errorf("picker cue %s missing: %s", k, rec.Body)
		}
	}
}

// The spoken help ("Ist das ein Hund oder eine Katze?") names the two buttons in their order;
// gameNext does not shuffle choices of a task with a help.
func TestHelpOrderMatchesButtons(t *testing.T) {
	first := map[string]bool{}
	for i := 0; i < 40; i++ {
		for _, key := range []string{"benennen:1:Hund", "benennen:2:Hund"} {
			task, ok := buildTask(key, time.Now())
			if !ok || len(task.Choices) != 2 {
				t.Fatalf("%s: %+v", key, task)
			}
			a, b := strings.Index(task.help, task.Choices[0].Label), strings.LastIndex(task.help, task.Choices[1].Label)
			if a < 0 || b < 0 || a > b {
				t.Fatalf("%s: help %q, buttons %s / %s", key, task.help, task.Choices[0].Label, task.Choices[1].Label)
			}
			first[key+task.Choices[0].ID] = true
		}
	}
	if len(first) < 4 { // the right answer is not always the first button
		t.Errorf("order never changes: %v", first)
	}
}

// Silent games: every picture differs (two "same" pictures would make "Gleiches finden" unfair),
// nothing is spoken, and they never come up in a mixed round.
func TestSilentGames(t *testing.T) {
	for name, pool := range map[string][]noun{"namingNouns": namingNouns, "shadowNouns": shadowNouns} {
		seen := map[string]string{}
		for _, n := range pool {
			if w, ok := seen[n.Emoji]; ok {
				t.Errorf("%s: %s and %s share %s", name, w, n.Word, n.Emoji)
			}
			seen[n.Emoji] = n.Word
		}
	}
	for i := 0; i < 50; i++ {
		for _, key := range []string{"farbe:1:rot:Apfel", "farbe:2:blau:Wal"} {
			task, _ := buildTask(key, time.Now())
			for _, c := range task.Choices[1:] {
				for color, things := range colorThings {
					for _, x := range things {
						if x.Word == c.ID && (color == "rot" || color == "orange") && strings.HasPrefix(key, "farbe:1:rot") {
							t.Errorf("%s: %s is %s", key, c.ID, color)
						}
						if x.Word == c.ID && (color == "blau" || color == "lila") && strings.Contains(key, "blau") {
							t.Errorf("%s: %s is %s", key, c.ID, color)
						}
					}
				}
			}
		}
	}
	a := testApp(t)
	_, c := newUser(t, a, "kid")
	h := a.routes()
	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next?new=1&skill=schatten", nil), c)
	var n map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &n)
	task := n["task"].(map[string]any)
	if n["audio"] != nil || n["howto"] != nil || task["silent"] != true || task["shadow"] != true || n["demo"] == nil {
		t.Fatalf("first silent task: %s", rec.Body)
	}
	rec = do(t, h, httptest.NewRequest(http.MethodPost, "/api/game/answer", strings.NewReader(`{"key":"`+task["key"].(string)+`","choice":"`+n["demo"].(string)+`"}`)), c)
	var res map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res["correct"] != true || len(res["clips"].([]any)) != 0 || res["after"] != nil {
		t.Fatalf("silent answer: %s", rec.Body)
	}
	rec = do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next?skill=schatten", nil), c)
	n = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &n)
	if n["demo"] != nil {
		t.Fatalf("the demo is only once per round: %s", rec.Body)
	}
	// A wrong tap on the demo is not a miss (a new round: a new card gets the demo again).
	rec = do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next?new=1&skill=gleich", nil), c)
	n = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &n)
	task = n["task"].(map[string]any)
	wrong := ""
	for _, ch := range task["choices"].([]any) {
		if id := ch.(map[string]any)["id"].(string); id != n["demo"] {
			wrong = id
		}
	}
	rec = do(t, h, httptest.NewRequest(http.MethodPost, "/api/game/answer", strings.NewReader(`{"key":"`+task["key"].(string)+`","choice":"`+wrong+`"}`)), c)
	res = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res["correct"] != false || a.games.session(1).lastMiss || a.games.session(1).missesRow != 0 {
		t.Fatalf("wrong tap on the demo: %s, lastMiss %v", rec.Body, a.games.session(1).lastMiss)
	}
	if cards, _ := a.db.gameCards(1); func() bool {
		for _, c := range cards {
			if c.Key == task["key"] {
				return true
			}
		}
		return false
	}() {
		t.Fatal("a wrong tap on the demo is not recorded")
	}
	sess := &gameSession{}
	for i := 0; i < 200; i++ {
		if s, _, _, _ := parseCardKey(chooseNext(sess, nil, time.Now(), "", false)); skillByID(s).Silent {
			t.Fatalf("silent game %s in a mixed round", s)
		}
	}
}

// "Muster": the row repeats AB (level 1) or AAB (level 2), and the answer is what comes next.
func TestPatternTasks(t *testing.T) {
	emoji := map[string]string{}
	for _, n := range patternThings {
		emoji[n.Word] = n.Emoji
	}
	nexts := map[string]bool{}
	for i := 0; i < 100; i++ {
		for level, period := range map[int]int{1: 2, 2: 3} {
			task := patternTask(level, "Apfel+Banane")
			row := append(append([]string{}, task.Row...), emoji[task.answer])
			for j := period; j < len(row); j++ {
				if row[j] != row[j-period] {
					t.Fatalf("level %d: %v then %s", level, task.Row, task.answer)
				}
			}
			if len(task.Row) < 2*period || len(task.Choices) != 3 || !task.Silent {
				t.Fatalf("level %d: %+v", level, task)
			}
			nexts[task.answer] = true
		}
	}
	for _, pair := range patternPairs() { // the third picture is neither A nor B nor of their color
		task := patternTask(1, pair)
		a, b, _ := strings.Cut(pair, "+")
		for _, c := range task.Choices {
			if c.ID != a && c.ID != b && patternLooks[c.ID] != "" && (patternLooks[c.ID] == patternLooks[a] || patternLooks[c.ID] == patternLooks[b]) {
				t.Errorf("%s: %s looks alike", pair, c.ID)
			}
		}
	}
	if !nexts["Apfel"] || !nexts["Banane"] {
		t.Errorf("the next picture is always the same: %v", nexts)
	}
}

// Zuhören starts with the child's target words too, also those only the naming game has.
func TestListeningStartsWithTargetWords(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct{ words, want string }{{"Pferd reiten", "hoeren:1:Pferd"}, {"der Ball", "hoeren:1:Ball"}} {
		for i := 0; i < 30; i++ {
			sess := &gameSession{targets: targetCardKeys(tc.words)}
			if k := chooseNext(sess, nil, now, "hoeren", false); k != tc.want {
				t.Fatalf("%s: got %s, want %s", tc.words, k, tc.want)
			}
		}
	}
	task := skillByID("hoeren").make(1, "Pferd", now)
	if task.Prompt != "Zeig mir das Pferd." || task.answer != "Pferd" || len(task.Choices) != 4 {
		t.Fatalf("task: %+v", task)
	}
	for _, c := range task.Choices {
		if c.Emoji == "" || c.ID == "Pferd" && c.Emoji != "🐴" {
			t.Errorf("choice %+v", c)
		}
	}
	// No sound-alike picture next to a target word: Kuh never with Schuh.
	for i := 0; i < 100; i++ {
		for _, c := range skillByID("hoeren").make(1, "Kuh", now).Choices {
			if c.ID == "Schuh" {
				t.Fatal("Kuh next to Schuh")
			}
		}
	}
	// Without target words only the listening pictures come.
	listen := map[string]bool{}
	for _, n := range listenNouns {
		listen[cardKey("hoeren", 1, n.Word)] = true
	}
	for i := 0; i < 200; i++ {
		if k := chooseNext(&gameSession{}, nil, now, "hoeren", false); !listen[k] {
			t.Fatalf("got %s without target words", k)
		}
	}
	// The report still counts only the naming game as "said".
	if targetNamingKeys("Pferd")["hoeren:1:Pferd"] {
		t.Error("listening cards are not naming cards")
	}
}

// The end screen shows the round's picture words; a tap says "der Ball". Silent rounds: none.
func TestRoundEndWords(t *testing.T) {
	a := testApp(t)
	_, c := newUser(t, a, "kid")
	h := a.routes()
	play := func(skill string) map[string]any {
		q := "?new=1&skill=" + skill
		for i := 0; i < 20; i++ {
			rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next"+q, nil), c)
			q = "?skill=" + skill
			var n map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &n); err != nil {
				t.Fatalf("next: %s", rec.Body)
			}
			if n["done"] == true {
				return n
			}
			task := n["task"].(map[string]any)
			choice := task["choices"].([]any)[0].(map[string]any)["id"].(string)
			body, _ := json.Marshal(map[string]string{"key": task["key"].(string), "choice": choice})
			do(t, h, httptest.NewRequest(http.MethodPost, "/api/game/answer", strings.NewReader(string(body))), c)
		}
		t.Fatal("round did not end")
		return nil
	}
	end := play("hoeren")
	words, _ := end["words"].([]any)
	if len(words) == 0 || len(words) > gameSessionLength {
		t.Fatalf("words: %v", end["words"])
	}
	seen := map[string]bool{}
	for _, x := range words {
		w := x.(map[string]any)
		if w["emoji"] == "" || w["audio"] == "" || seen[w["word"].(string)] {
			t.Errorf("word %v", w)
		}
		seen[w["word"].(string)] = true
	}
	if end := play("benennen"); len(end["words"].([]any)) == 0 {
		t.Errorf("naming round: no words")
	}
	if end := play("schatten"); len(end["words"].([]any)) != 0 {
		t.Errorf("silent round: %v", end["words"])
	}
	if end := play("uhr"); len(end["words"].([]any)) != 0 {
		t.Errorf("clock round: %v", end["words"])
	}
	if roundWord(gameTask{Key: "benennen:1:Pferd"}) != "Pferd" || roundWord(gameTask{Key: "hoeren:2:rot"}) != "" {
		t.Error("roundWord")
	}
}

// "Paare finden": pairs of one theme, shuffled; three boards per round; no demo glow.
func TestMemoryGame(t *testing.T) {
	for level, pairs := range map[int]int{1: 3, 2: 4, 3: 6} {
		for _, theme := range memoryThemes {
			task := memoryTask(level, theme)
			count := map[string]int{}
			for _, e := range task.Memory {
				count[e]++
			}
			if len(task.Memory) != 2*pairs || len(count) != pairs || !task.Silent || task.answer != "done" {
				t.Fatalf("level %d %s: %+v", level, theme, task)
			}
			for e, n := range count {
				if n != 2 || !contains(memoryPictures[theme], e) {
					t.Errorf("%s: %d times", e, n)
				}
			}
		}
	}
	a := testApp(t)
	u, c := newUser(t, a, "kid")
	h := a.routes()
	q := "?new=1&skill=memory"
	for i := 0; ; i++ {
		rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/game/next"+q, nil), c)
		q = "?skill=memory"
		var n map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &n)
		if n["done"] == true {
			if i != 3 {
				t.Fatalf("round ended after %d boards", i)
			}
			break
		}
		// The first board: the page turns up one pair itself (no answer glows, nothing counts as helped).
		if i >= 3 || n["of"] != float64(3) || (i == 0) != (n["demo"] == "pair") {
			t.Fatalf("board %d: %s", i, rec.Body)
		}
		task := n["task"].(map[string]any)
		if len(task["memory"].([]any)) != 6 {
			t.Fatalf("level 1 has 6 cards: %v", task["memory"])
		}
		choice := "done"
		if i == 2 {
			choice = memoryTried // many cards turned in vain: found, but helped
		}
		body, _ := json.Marshal(map[string]string{"key": task["key"].(string), "choice": choice})
		rec = do(t, h, httptest.NewRequest(http.MethodPost, "/api/game/answer", strings.NewReader(string(body))), c)
		var res map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &res)
		if res["correct"] != true {
			t.Fatalf("answer: %s", rec.Body)
		}
	}
	cards, _ := a.db.gameCards(u.ID)
	helped := 0
	for _, c := range cards {
		if c.Box > 2 {
			t.Errorf("%s: box %d", c.Key, c.Box)
		}
		if c.Correct == 0 {
			helped++
		}
	}
	if len(cards) != 3 || helped != 1 {
		t.Errorf("cards: %+v", cards)
	}
	// "done" moves a card up (box 3 opens the next level only after a later "done"); "tried"
	// sends it back to box 1, also from box 2.
	task, _ := buildTask("memory:1:Essen", time.Now())
	now := time.Now()
	u, _ = newUser(t, a, "kid2") // no cards yet
	for i, step := range []struct {
		outcome string
		box     int
	}{{answerRight, 2}, {answerHelped, 1}, {answerRight, 2}, {answerRight, 3}, {answerHelped, 1}} {
		if err := a.db.recordAnswer(u.ID, task, "x", step.outcome, false, now); err != nil {
			t.Fatal(err)
		}
		cards, _ := a.db.gameCards(u.ID)
		for _, c := range cards {
			if c.Key == task.Key && c.Box != step.box {
				t.Errorf("step %d (%s): box %d, want %d", i, step.outcome, c.Box, step.box)
			}
			if c.Key == task.Key && c.Lapses != 0 {
				t.Errorf("tried is no lapse")
			}
		}
	}
	// Not in mixed rounds.
	for i := 0; i < 200; i++ {
		if k := chooseNext(&gameSession{}, nil, time.Now(), "", false); strings.HasPrefix(k, "memory:") {
			t.Fatal("memory in a mixed round")
		}
	}
}
