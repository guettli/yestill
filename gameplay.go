package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

type gameCard struct {
	Key     string
	Skill   string
	Level   int
	Box     int
	Due     time.Time
	Reps    int
	Lapses  int
	Correct int
}

func (s *store) gameCards(userID int64) ([]gameCard, error) {
	rows, err := s.db.Query(`SELECT key, skill, level, box, due, reps, lapses, correct FROM game_cards WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []gameCard
	for rows.Next() {
		var c gameCard
		var due string
		if err := rows.Scan(&c.Key, &c.Skill, &c.Level, &c.Box, &due, &c.Reps, &c.Lapses, &c.Correct); err != nil {
			return nil, err
		}
		c.Due, _ = time.Parse(time.RFC3339, due)
		out = append(out, c)
	}
	return out, rows.Err()
}

// Outcomes of a task.
const (
	answerRight  = "right"
	answerWrong  = "wrong"
	answerHelped = "helped" // a speak-only task solved by tapping the help
)

// recordAnswer moves the card to its next box and logs the answer. A reward task (an easy card
// after a miss, answered before it was due) keeps its box so its schedule is not stretched. A
// helped answer moves a card up to box 2 at most: only saying it moves it further.
func (s *store) recordAnswer(userID int64, t gameTask, choice, outcome string, reward bool, now time.Time) error {
	_, err := s.recordAnswerEvent(userID, "", t, choice, outcome, reward, now)
	return err
}

// loggedChoice is an answer as the parents see it: 🎤 with what was heard when it was said, 💡
// when helped. A choice that starts with these marks itself (from the app) loses them.
func loggedChoice(choice, heard string, helped bool) string {
	choice = strings.TrimLeft(choice, "🎤💡 ")
	if heard != "" { // a tap on a device without a microphone is no 🎤 for the parents
		choice = "🎤 " + choice + " („" + firstRunes(heard, 60) + "“)" // what was heard, for the parents
	}
	if helped {
		choice = "💡 " + choice
	}
	return choice
}

// recordAnswerEvent is recordAnswer for an answer the app recorded (offline) under eventID: an
// event already recorded is not applied again (dup). An empty eventID is an answer given online.
func (s *store) recordAnswerEvent(userID int64, eventID string, t gameTask, choice, outcome string, reward bool, now time.Time) (dup bool, err error) {
	correct := outcome == answerRight
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var ev any
	if eventID != "" {
		ev = eventID
	}
	res, err := tx.Exec(`INSERT INTO game_log(user_id, ts, key, choice, correct, event_id) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING`, userID, now.UTC().Format(time.RFC3339), t.Key, choice, outcome != answerWrong, ev)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return true, nil
	}
	box, lastTS := 0, ""
	err = tx.QueryRow(`SELECT box, last_ts FROM game_cards WHERE user_id = ? AND key = ?`, userID, t.Key).Scan(&box, &lastTS)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	c, l := 0, 0
	switch outcome {
	case answerRight:
		c = 1
	case answerWrong:
		l = 1
	}
	if last, err := time.Parse(time.RFC3339, lastTS); err == nil && now.Before(last) {
		// An answer from the app that arrives after a newer one (offline on one device, online on
		// another): it counts, but the newer answer decides the box.
		_, err := tx.Exec(`UPDATE game_cards SET reps = reps + 1, lapses = lapses + ?, correct = correct + ? WHERE user_id = ? AND key = ?`,
			l, c, userID, t.Key)
		if err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	var due string
	if outcome == answerHelped && t.Memory != nil {
		// Memory is helped only when many cards were turned in vain ("tried"): back to box 1, so
		// random tapping never opens the bigger boards (a miss it is not: no lapse).
		box = 1
		due = now.Add(boxIntervals[box]).UTC().Format(time.RFC3339)
	} else if outcome == answerHelped {
		if box < 2 {
			box++
		}
		due = now.Add(boxIntervals[box]).UTC().Format(time.RFC3339)
	} else if reward && correct && box > 0 {
		if err := tx.QueryRow(`SELECT due FROM game_cards WHERE user_id = ? AND key = ?`, userID, t.Key).Scan(&due); err != nil {
			return false, err
		}
	} else {
		box = nextBox(box, correct)
		due = now.Add(boxIntervals[box]).UTC().Format(time.RFC3339)
	}
	if _, err := tx.Exec(`INSERT INTO game_cards(user_id, key, skill, level, box, due, reps, lapses, correct, last_ts)
		VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, ?)
		ON CONFLICT(user_id, key) DO UPDATE SET box = excluded.box, due = excluded.due, reps = reps + 1,
			lapses = lapses + excluded.lapses, correct = correct + excluded.correct, last_ts = excluded.last_ts`,
		userID, t.Key, t.Skill, t.Level, box, due, l, c, now.UTC().Format(time.RFC3339)); err != nil {
		return false, err
	}
	return false, tx.Commit()
}

// ---- choosing the next task

const (
	gameSessionLength = 8 // tasks per round
	unlockAfter       = 3 // secure cards (box >= 3) of a level before the next level opens
	readingAfter      = 5 // secure cards before mixed rounds bring new reading tasks (clock, weekdays)
)

// unlockedLevel is the highest level of a skill the child may get new tasks from.
func unlockedLevel(s *gameSkill, cards []gameCard) int {
	level := 1
	for level < s.Levels {
		secure := 0
		for _, c := range cards {
			if c.Skill == s.ID && c.Level == level && c.Box >= 3 {
				secure++
			}
		}
		if secure < min(unlockAfter, len(s.items(level))) {
			break
		}
		level++
	}
	return level
}

type gameSession struct {
	speakCount int // speak-only tasks in this round
	current    *gameTask
	reward     bool // the current task is an easy one after a miss: does not move its box
	lastMiss   bool
	missesRow  int
	count      int
	skillIdx   int
	recent     []string        // keys of the last tasks, to avoid repeats
	explained  map[string]bool // instructions already spoken in this round
	targets    map[string]bool // card keys of the child's target words (naming, listening): introduced first
	demoKey    string          // a silent task shown with its answer glowing (counts as helped)
	words      []string        // picture words of this round (listening, naming), for the end screen
}

// chooseNext picks the next card: after a miss something the child knows well; otherwise due
// cards first, then a new card from the next skill in turn (variety), at its unlocked level.
func chooseNext(sess *gameSession, cards []gameCard, now time.Time, only string, noSpeak bool) string {
	var skills []*gameSkill
	if s := skillByID(only); s != nil {
		skills = []*gameSkill{s}
	} else {
		for _, s := range gameSkills {
			if !s.Silent && !(noSpeak && s.SpeakOnly) { // silent games only on their own
				skills = append(skills, s)
			}
		}
	}
	speakOnly := func(id string) bool { s := skillByID(id); return s != nil && s.SpeakOnly }
	inSkills := func(c gameCard) bool {
		for _, s := range skills {
			if s.ID == c.Skill {
				return true
			}
		}
		return false
	}
	recent := func(k string) bool { return contains(sess.recent, k) }

	if sess.lastMiss {
		// Success first: the best known card (lowest level, highest box, fewest misses).
		var best *gameCard
		for i, c := range cards {
			if !inSkills(c) || c.Box < 2 || recent(c.Key) || speakOnly(c.Skill) {
				continue
			}
			if best == nil || c.Level < best.Level || c.Level == best.Level && (c.Box > best.Box ||
				c.Box == best.Box && c.Lapses < best.Lapses) {
				best = &cards[i]
			}
		}
		if best != nil {
			sess.reward = true
			return best.Key
		}
		var easy []*gameSkill
		for _, s := range skills {
			if !s.SpeakOnly && !s.Reading {
				easy = append(easy, s)
			}
		}
		if len(easy) == 0 {
			easy = skills
		}
		s := easy[rand.IntN(len(easy))]
		var items []string
		for _, it := range s.items(1) {
			if !recent(cardKey(s.ID, 1, it)) { // not the task just missed
				items = append(items, it)
			}
		}
		if len(items) == 0 {
			items = s.items(1)
		}
		return cardKey(s.ID, 1, items[rand.IntN(len(items))])
	}

	// Due cards, oldest due first.
	var due *gameCard
	for i, c := range cards {
		if inSkills(c) && !c.Due.After(now) && !recent(c.Key) && (due == nil || c.Due.Before(due.Due)) {
			due = &cards[i]
		}
	}
	if due != nil {
		return due.Key
	}

	// A new card from the next skill in turn.
	have := map[string]bool{}
	for _, c := range cards {
		have[c.Key] = true
	}
	secure := 0
	for _, c := range cards {
		if c.Box >= 3 {
			secure++
		}
	}
	for range skills {
		s := skills[sess.skillIdx%len(skills)]
		sess.skillIdx++
		if s.Reading && only == "" && secure < readingAfter {
			continue // a first mixed round: pictures, not written answers
		}
		level := unlockedLevel(s, cards)
		fresh := func(l int, it string) bool {
			k := cardKey(s.ID, l, it)
			return !have[k] && !recent(k) && (s.requires == nil || s.requires(l, it).met(cards))
		}
		// The child's target words first, on any open level.
		var target []string
		for l := 1; l <= level && len(sess.targets) > 0; l++ {
			its := s.items(l)
			if s.targetItems != nil {
				its = append(append([]string{}, its...), s.targetItems(l)...)
			}
			for _, it := range its {
				if k := cardKey(s.ID, l, it); sess.targets[k] && fresh(l, it) {
					target = append(target, k)
				}
			}
		}
		if len(target) > 0 {
			return target[rand.IntN(len(target))]
		}
		if level > 1 && rand.IntN(10) < 3 {
			level = 1 + rand.IntN(level-1) // sometimes new items of an easier level: variety
		}
		for l := level; l >= 1; l-- { // nothing new (or not ready) on this level: an easier one
			var news []string
			for _, it := range s.items(l) {
				if fresh(l, it) {
					news = append(news, cardKey(s.ID, l, it))
				}
			}
			if len(news) > 0 {
				return news[rand.IntN(len(news))]
			}
		}
	}

	// Everything seen and nothing due: practise the card that is due next (as a reward, so its
	// schedule is not stretched).
	var next *gameCard
	for i, c := range cards {
		if inSkills(c) && !recent(c.Key) && (next == nil || c.Due.Before(next.Due)) {
			next = &cards[i]
		}
	}
	if next != nil {
		sess.reward = true
		return next.Key
	}
	// Only recent cards are left (e.g. a skill with a single item): any item, least recent first.
	s := skills[rand.IntN(len(skills))]
	items := s.items(unlockedLevel(s, cards))
	return cardKey(s.ID, unlockedLevel(s, cards), items[rand.IntN(len(items))])
}

// ---- HTTP

type gamer struct {
	mu       sync.Mutex
	sessions map[int64]*gameSession
	cache    map[cueKey]turnEvent
}

func newGamer() *gamer {
	return &gamer{sessions: map[int64]*gameSession{}, cache: map[cueKey]turnEvent{}}
}

func (g *gamer) session(userID int64) *gameSession {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.sessions[userID]
	if s == nil {
		s = &gameSession{skillIdx: rand.IntN(len(gameSkills))}
		g.sessions[userID] = s
	}
	return s
}

// praise is said after a right answer; the right answer as a sentence follows.
var praise = []string{"Super!", "Richtig!", "Toll gemacht!", "Ja, genau!", "Prima!", "Klasse!"}

type gameSkillInfo struct {
	ID     string `json:"id"`
	Emoji  string `json:"emoji"`
	Label  string `json:"label"`
	Silent bool   `json:"silent,omitempty"` // no sound, no microphone
	Speak  bool   `json:"speak,omitempty"`  // answered by speaking (a microphone helps)
}

func (a *app) gameSkillsList(w http.ResponseWriter, r *http.Request, u *user) {
	out := []gameSkillInfo{}
	for _, s := range gameSkills {
		out = append(out, gameSkillInfo{s.ID, s.Emoji, s.Label, s.Silent, s.SpeakOnly})
	}
	writeJSON(w, out)
}

// gameNext returns the next task with its prompt spoken in the child's voice.
func (a *app) gameNext(w http.ResponseWriter, r *http.Request, u *user) {
	cards, err := a.db.gameCards(u.ID)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	now := time.Now()
	sess := a.games.session(u.ID)
	a.games.mu.Lock()
	if r.URL.Query().Get("new") == "1" {
		sess.count, sess.lastMiss, sess.missesRow, sess.recent, sess.speakCount = 0, false, 0, nil, 0
		sess.explained, sess.words = nil, nil
	}
	sess.targets = targetCardKeys(u.TargetWords)
	only := r.URL.Query().Get("skill")
	// No microphone: no naming tasks. Mixed rounds: at most two of them.
	noSpeak := r.URL.Query().Get("mic") == "0" || only == "" && sess.speakCount >= 2
	// A round ends after its tasks, or early after three misses in a row (stop while it's fun).
	of := gameSessionLength
	if s := skillByID(only); s != nil && s.roundLength > 0 {
		of = s.roundLength // Memory: a few boards, each takes a while
	}
	if sess.count >= of || sess.missesRow >= 3 {
		words := append([]string{}, sess.words...)
		a.games.mu.Unlock()
		writeJSON(w, map[string]any{"done": true, "words": a.roundWords(r, u, words)})
		return
	}
	sess.reward = false
	key := chooseNext(sess, cards, now, only, noSpeak)
	t, ok := buildTask(key, now)
	if !ok {
		a.games.mu.Unlock()
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	box := 0
	for _, c := range cards {
		if c.Key == key {
			box = c.Box
		}
	}
	if box <= 1 && t.easyPrompt != "" {
		t.Prompt = t.easyPrompt
	}
	if t.help == "" { // the spoken help names the buttons in their order: keep it
		t.Choices = shuffled(t.Choices)
	}
	sess.current = &t
	if t.SpeakOnly {
		sess.speakCount++
	}
	sess.recent = append(sess.recent, key)
	if len(sess.recent) > 4 {
		sess.recent = sess.recent[1:]
	}
	count := sess.count
	how := howto(t, r.URL.Query().Get("mic") != "0")
	if sess.explained == nil {
		sess.explained = map[string]bool{}
	}
	if t.Silent {
		// Nothing is spoken. The first task of the game in this round shows the answer glowing.
		// Only for a new card: a due card is a real test, its schedule must not move.
		isNew := true
		for _, c := range cards {
			if c.Key == t.Key {
				isNew = false
			}
		}
		demo := isNew && !sess.explained["demo:"+t.Skill]
		if demo {
			sess.explained["demo:"+t.Skill] = true
		}
		sess.demoKey = ""
		out := map[string]any{"task": t, "count": count, "of": of}
		switch {
		case demo && t.Memory != nil:
			out["demo"] = "pair" // the page turns up the first pair itself, slowly (no answer to glow)
		case demo:
			sess.demoKey = t.Key
			out["demo"] = t.answer
		}
		a.games.mu.Unlock()
		writeJSON(w, out)
		return
	}
	explain := !sess.explained[how]
	sess.explained[how] = true
	a.games.mu.Unlock()
	loc := localeFor(u.Lang)
	prompt := a.gameSay(r, u, loc.voice(u.Tempo), t.Prompt)
	out := map[string]any{"task": t, "audio": prompt.Audio, "count": count, "of": of, "howto": how}
	if explain { // the first time in this round: spoken before the question
		out["howtoAudio"] = a.gameSay(r, u, loc.voice(u.Tempo), spokenHowto(how)).Audio
	}
	if t.help != "" {
		out["helpAudio"] = a.gameSay(r, u, loc.voice(u.Tempo), t.help).Audio
	}
	if t.Question != "" {
		out["questionAudio"] = a.gameSay(r, u, loc.voice(u.Tempo), t.Question).Audio
	}
	if wordChoices(t) { // written answers: each card is read while it glows
		audio := map[string]string{}
		for _, c := range t.Choices {
			audio[c.ID] = a.gameSay(r, u, loc.voice(u.Tempo), c.Label).Audio
		}
		out["choiceAudio"] = audio
	}
	writeJSON(w, out)
}

// wordChoices says whether a task's answers are words only (clock, weekdays, opposites): children
// who cannot read hear each one while its card glows. Not for pictures or speak-only tasks.
func wordChoices(t gameTask) bool {
	if t.SpeakOnly || t.ParentConfirm || t.Count != nil || len(t.Choices) < 2 {
		return false
	}
	for _, c := range t.Choices {
		if c.Emoji != "" || c.Scene != nil || c.Label == "" {
			return false
		}
	}
	return true
}

// mixedLabel is the picker's button for a mixed round (skill "").
const mixedLabel = "Alles gemischt"

const pickQuestion = "Was möchtest du spielen?"

// talkLabel is the start page's card for the conversation (talk.html), as in games.html.
const talkLabel = "Erzählen"

// gameCueTexts are short sentences the games page plays itself.
var gameCueTexts = map[string]string{
	"tap":      "Tipp drauf!",                                 // after a miss: tap the right answer
	"notHeard": "Ich habe nichts gehört. Versuch es nochmal!", // "Sag es!" heard nothing
	"end":      "Toll gemacht! Die Runde ist fertig.",
	"words":    "Tipp auf ein Bild, dann hörst du das Wort.", // end screen with the round's pictures
}

func (a *app) gameCues(w http.ResponseWriter, r *http.Request, u *user) {
	voice := localeFor(u.Lang).voice(u.Tempo)
	out := map[string]string{}
	for k, text := range gameCueTexts {
		out[k] = a.gameSay(r, u, voice, text).Audio
	}
	writeJSON(w, out)
}

// gamePickerCues are for 🔊 on the picker: the question and each game's name ("skill:" + id).
// Apart from the cues, so starting a game never waits for them.
func (a *app) gamePickerCues(w http.ResponseWriter, r *http.Request, u *user) {
	voice := localeFor(u.Lang).voice(u.Tempo)
	out := map[string]string{
		"pick":   a.gameSay(r, u, voice, pickQuestion).Audio,
		"skill:": a.gameSay(r, u, voice, mixedLabel).Audio,
	}
	for _, s := range gameSkills {
		out["skill:"+s.ID] = a.gameSay(r, u, voice, s.Label).Audio
	}
	out["skill:talk"] = a.gameSay(r, u, voice, talkLabel).Audio // 💬 Erzählen: the conversation
	writeJSON(w, out)
}

// roundWord is the picture word of a listening or naming task ("Ball"), else "". Silent games
// have no sound, so no words.
func roundWord(t gameTask) string {
	skill, level, item, ok := parseCardKey(t.Key)
	if !ok || level != 1 || skill != "hoeren" && skill != "benennen" {
		return ""
	}
	for _, n := range namingNouns {
		if n.Word == item {
			return item
		}
	}
	return ""
}

type roundWordOut struct {
	Word  string `json:"word"`
	Emoji string `json:"emoji"`
	Audio string `json:"audio"` // "der Ball"
}

// roundWords are the end screen's pictures: tapping one says the word with its article.
func (a *app) roundWords(r *http.Request, u *user, words []string) []roundWordOut {
	voice := localeFor(u.Lang).voice(u.Tempo)
	out := make([]roundWordOut, len(words))
	var wg sync.WaitGroup
	for i, w := range words {
		n := nounByWord(w)
		out[i] = roundWordOut{Word: n.Word, Emoji: n.Emoji}
		wg.Add(1)
		go func() { // in parallel: the end screen should not wait for each voice in turn
			defer wg.Done()
			out[i].Audio = a.gameSay(r, u, voice, n.Article+" "+n.Word).Audio
		}()
	}
	wg.Wait()
	kept := out[:0]
	for _, o := range out {
		if o.Audio != "" { // no voice (service down): a silent picture would only confuse
			kept = append(kept, o)
		}
	}
	return kept
}

func (a *app) gameAnswer(w http.ResponseWriter, r *http.Request, u *user) {
	var req struct {
		Key    string `json:"key"`
		Choice string `json:"choice"`
		NoMic  bool   `json:"noMic"` // the device cannot record: a tap is the only way to answer
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		httpError(w, "bad request", http.StatusBadRequest)
		return
	}
	a.answerTask(w, r, u, req.Key, req.Choice, req.NoMic, "")
}

// answerOf returns the right answer of the child's current task, if key is that task.
func answerOf(a *app, userID int64, key string) string {
	sess := a.games.session(userID)
	a.games.mu.Lock()
	defer a.games.mu.Unlock()
	if sess.current == nil || sess.current.Key != key {
		return ""
	}
	return sess.current.answer
}

// answerTask records the child's answer (tapped, or spoken and recognised) and returns feedback.
func (a *app) answerTask(w http.ResponseWriter, r *http.Request, u *user, key, choice string, spoken bool, heard string) {
	// spoken is also true for a tap on a device without a microphone (it is the child's best way).
	req := struct{ Key, Choice string }{key, choice}
	sess := a.games.session(u.ID)
	a.games.mu.Lock()
	t := sess.current
	if t == nil || t.Key != req.Key {
		a.games.mu.Unlock()
		httpError(w, "no such task", http.StatusConflict)
		return
	}
	correct := req.Choice == t.answer
	// Memory: always found in the end. "tried" (many cards turned in vain) is helped, so the
	// card stays below box 3 and bigger boards open only for a child who remembers the cards.
	tried := t.Memory != nil && req.Choice == memoryTried
	if tried {
		correct = true
	}
	// A speak-only task solved by tapping the help is "helped": friendly, but not yet solved,
	// so it comes back soon to be said.
	helped := t.SpeakOnly && !spoken && correct || tried
	// A silent task with its answer shown glowing (demo) is not a test: helped, never a miss. A
	// wrong tap still gets the right picture glowing, like any miss.
	demo := t.Silent && sess.demoKey == t.Key
	if demo {
		helped = true
	}
	if t.repeat && heard == "" {
		helped = correct // "👍 Gesagt" is always a parent's tap, also without a microphone
	}
	reward := sess.reward
	if word := roundWord(*t); word != "" && !contains(sess.words, word) {
		sess.words = append(sess.words, word)
	}
	sess.current = nil
	sess.lastMiss = !correct && !demo
	sess.count++
	if correct || demo {
		sess.missesRow = 0
	} else {
		sess.missesRow++
	}
	a.games.mu.Unlock()

	logged := loggedChoice(req.Choice, heard, helped)
	outcome := answerWrong
	switch {
	case helped:
		outcome = answerHelped
	case correct:
		outcome = answerRight
	}
	if demo && !correct {
		// A wrong tap while the answer glowed: neither solved nor missed, so not recorded (the
		// card stays new).
	} else if err := a.db.recordAnswer(u.ID, *t, logged, outcome, reward, time.Now()); err != nil {
		log.Printf("game: %v", err)
	}
	if t.Silent { // nothing to say: the page shows a star, or the right picture glowing
		writeJSON(w, map[string]any{"correct": correct, "answer": t.answer, "text": t.said, "clips": []string{}})
		return
	}
	// Always positive. Right: praise, then the answer as a sentence. Not right: "Schau mal: …"
	// with the right picture highlighted; the child taps it and hears the praise ("after").
	loc := localeFor(u.Lang)
	voice := loc.voice(u.Tempo)
	p := praise[rand.IntN(len(praise))]
	var clips []string
	text := p + " " + t.said
	if correct && spoken && heard != "" {
		// Saying it is the real goal: extra praise for speaking.
		p = "Super gesagt!"
		text = p + " " + t.said
		clips = []string{a.gameSay(r, u, voice, p).Audio, a.gameSay(r, u, voice, t.said).Audio}
	} else if helped && t.repeat { // a parent confirmed it was said: praise and the sentence again
		clips = []string{a.gameSay(r, u, voice, p).Audio, a.gameSay(r, u, voice, t.said).Audio}
	} else if helped {
		// Model the word and invite saying it, without pressure.
		invite := "Sag du mal: " + t.answer + "!"
		text = "Ja! " + t.said + " " + invite
		clips = []string{a.gameSay(r, u, voice, "Ja!").Audio, a.gameSay(r, u, voice, t.said).Audio, a.gameSay(r, u, voice, invite).Audio}
	} else if correct {
		clips = []string{a.gameSay(r, u, voice, p).Audio, a.gameSay(r, u, voice, t.said).Audio}
	} else {
		text = "Schau mal: " + t.said
		clips = []string{a.gameSay(r, u, voice, "Schau mal:").Audio, a.gameSay(r, u, voice, t.said).Audio}
	}
	writeJSON(w, map[string]any{"correct": correct, "answer": t.answer, "text": text, "clips": clips,
		"after": a.gameSay(r, u, voice, p).Audio})
}

// gameSay synthesizes text in the child's voice, cached in the games' own cache (prompts and
// feedback repeat a lot; praise and answer are separate clips so they are not multiplied).
func (a *app) gameSay(r *http.Request, u *user, voice, text string) turnEvent {
	key := cueKey{voice, text}
	a.games.mu.Lock()
	ev, ok := a.games.cache[key]
	a.games.mu.Unlock()
	if ok {
		return ev
	}
	use := &usage{}
	ev = a.talk.sayEvent(withUsage(r.Context(), use), voice, text)
	if err := a.db.addUsage(u.ID, dayKey(time.Now()), 0, use); err != nil {
		log.Printf("usage: %v", err)
	}
	if ev.Audio != "" {
		a.games.mu.Lock()
		if len(a.games.cache) > 5000 { // a few voices x all prompts and answers
			a.games.cache = map[cueKey]turnEvent{}
		}
		a.games.cache[key] = ev
		a.games.mu.Unlock()
	}
	return ev
}

// gameProgress is for the admin: per skill the unlocked level and how many tasks are secure.
func (a *app) adminGameProgress(w http.ResponseWriter, r *http.Request, _ *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	cards, err := a.db.gameCards(id)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	type row struct {
		Skill   string `json:"skill"`
		Label   string `json:"label"`
		Level   int    `json:"level"`
		Levels  int    `json:"levels"`
		Seen    int    `json:"seen"`
		Secure  int    `json:"secure"` // box >= 3
		Lapses  int    `json:"lapses"`
		Answers int    `json:"answers"`
	}
	out := []row{}
	for _, s := range gameSkills {
		r := row{Skill: s.ID, Label: s.Emoji + " " + s.Label, Level: unlockedLevel(s, cards), Levels: s.Levels}
		for _, c := range cards {
			if c.Skill != s.ID {
				continue
			}
			r.Seen++
			r.Answers += c.Reps
			r.Lapses += c.Lapses
			if c.Box >= 3 {
				r.Secure++
			}
		}
		out = append(out, r)
	}
	writeJSON(w, out)
}

// gameSpoken takes a spoken answer: speech recognition, then matching against the choices.
// If it is not clear which choice was meant, nothing is recorded and the child may tap instead.
func (a *app) gameSpoken(w http.ResponseWriter, r *http.Request, u *user) {
	r.Body = http.MaxBytesReader(w, r.Body, 15<<20)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		httpError(w, "bad request", http.StatusBadRequest)
		return
	}
	key := r.FormValue("key")
	file, hdr, err := r.FormFile("audio")
	if err != nil {
		httpError(w, "audio missing", http.StatusBadRequest)
		return
	}
	audio, err := io.ReadAll(file)
	file.Close()
	if err != nil {
		httpError(w, "audio unreadable", http.StatusBadRequest)
		return
	}
	if !a.sttAllowed(u.ID) {
		httpError(w, localeFor(u.Lang).ErrSpeechLimit, http.StatusTooManyRequests)
		return
	}
	sess := a.games.session(u.ID)
	a.games.mu.Lock()
	t := sess.current
	if t == nil || t.Key != key {
		a.games.mu.Unlock()
		httpError(w, "no such task", http.StatusConflict)
		return
	}
	choices := append([]gameChoice(nil), t.Choices...)
	repeat, sentence := t.repeat, t.said
	t.tries++
	tries := t.tries
	a.games.mu.Unlock()

	loc := localeFor(u.Lang)
	var labels []string
	for _, c := range choices {
		labels = append(labels, c.Label)
	}
	use := &usage{}
	ctx := withUsage(r.Context(), use)
	hint := loc.STTHint + loc.GameAnswersHint + strings.Join(labels, ", ") + "."
	if repeat {
		hint = loc.STTHint // never the sentence: on silence the model may write out its hint
	}
	heard, err := a.talk.stt.Transcribe(ctx, audio, hdr.Filename, loc, hint)
	if err := a.db.addUsage(u.ID, dayKey(time.Now()), 0, use); err != nil {
		log.Printf("usage: %v", err)
	}
	if err != nil {
		log.Printf("game stt: %v", err)
	}
	if repeat {
		said, needed := repeatMatch(heard, sentence)
		// The second try counts with one word missing: no endless "nochmal".
		if repeatOK(said, needed) || tries >= 2 && needed >= 2 && said >= needed-1 {
			a.answerTask(w, r, u, key, "ok", true, strings.TrimSpace(heard))
			return
		}
		// Part of it: praise what was there and model the whole sentence again (recast).
		again := "Hör mal: " + sentence
		if said > 0 {
			again = "Super! Hör nochmal: " + sentence
		}
		writeJSON(w, map[string]any{"understood": false, "heard": strings.TrimSpace(heard),
			"audio": a.gameSay(r, u, loc.voice(u.Tempo), again).Audio})
		return
	}
	// Only a right spoken answer counts. Anything else (unclear, another choice, a repeated word
	// from the prompt, a sibling in the background) gets the same gentle hint to tap instead.
	if id, ok := matchSpokenChoice(heard, choices); ok && id == answerOf(a, u.ID, key) {
		a.answerTask(w, r, u, key, id, true, strings.TrimSpace(heard))
		return
	}
	tapHint := loc.GameTapHint
	a.games.mu.Lock()
	if cur := sess.current; cur != nil && cur.help != "" {
		tapHint = "Hör mal: " + cur.help // naming: the two words, said
	}
	a.games.mu.Unlock()
	writeJSON(w, map[string]any{"understood": false, "heard": strings.TrimSpace(heard),
		"audio": a.gameSay(r, u, loc.voice(u.Tempo), tapHint).Audio})
}

// matchSpokenChoice returns the choice the utterance names, if exactly one matches.
func matchSpokenChoice(heard string, choices []gameChoice) (string, bool) {
	heard = strings.TrimSpace(heard)
	if heard == "" {
		return "", false
	}
	// "drei viertel vier", "3 Viertel 4" or "¾ 4" is "dreiviertel vier" (quarter to four, in the
	// south). Not rewritten, "3 Viertel" would contain "viertel vier" (quarter past three).
	heard = threeQuarters.ReplaceAllString(heard, "dreiviertel")
	found := ""
	for _, c := range choices {
		// "halb drei", "Viertel nach drei" or "kurz vor drei" is not "drei Uhr" (only the hour
		// would match).
		if strings.HasSuffix(c.Label, " Uhr") && notFullHour(heard) {
			continue
		}
		for _, n := range spokenForms(c) {
			if n != "" && saysWord(heard, n) {
				if found != "" && found != c.ID {
					return "", false // several choices named: not clear
				}
				found = c.ID
			}
		}
	}
	return found, found != ""
}

var threeQuarters = regexp.MustCompile(`(?i)\b(drei|3)\s*viertel\b|\b3/4|¾`)

// notFullHourWords say a time is before or after the full hour ("kurz vor drei", "zehn nach drei").
var notFullHourWords = []string{"halb", "viertel", "dreiviertel", "vor", "nach", "kurz", "fast", "gleich"}

// notFullHour checks whole words without endings: "der kurze Zeiger" is no "kurz".
func notFullHour(heard string) bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(heard), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if contains(notFullHourWords, w) {
			return true
		}
	}
	return false
}

// spokenForms are the ways a child (as transcribed) may say a choice: the label, the id, digits for
// number words ("halb 4", "3 Uhr"), the hour without "Uhr" ("drei" for "drei Uhr", but not "ein",
// which is in many sentences), and "ein"/"eine" for one thing when counting.
func spokenForms(c gameChoice) []string {
	forms := append([]string{c.Label, c.ID}, c.Alt...)
	// A doubled sound ("Wau wau") may be said once or written together.
	if f := strings.Fields(c.Label); len(f) == 2 && strings.EqualFold(f[0], f[1]) {
		forms = append(forms, f[0], f[0]+strings.ToLower(f[1]))
	}
	if strings.HasSuffix(c.Label, " Uhr") && c.Label != "ein Uhr" {
		forms = append(forms, strings.TrimSuffix(c.Label, " Uhr"))
	}
	if c.Label == "ein Uhr" { // "eins" alone (not "halb eins": see matchSpokenChoice)
		forms = append(forms, "eins")
	}
	for _, phrase := range append([]string{c.Label}, c.Alt...) { // also "viertel 3"
		words := strings.Fields(phrase)
		for i, w := range words {
			for n, nw := range numberWords {
				if strings.EqualFold(w, nw) || (w == "ein" && n == 1) {
					d := append(append(append([]string{}, words[:i]...), strconv.Itoa(n)), words[i+1:]...)
					forms = append(forms, strings.Join(d, " "))
				}
			}
		}
	}
	if c.Label == "1" {
		forms = append(forms, "eins", "ein", "eine", "einen")
	} else if n, err := strconv.Atoi(c.Label); err == nil && n >= 0 && n < len(numberWords) {
		forms = append(forms, numberWords[n])
	}
	return forms
}
