package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

type turnEvent struct {
	Type    string     `json:"type"`              // "user", "say", "error", "done"
	Text    string     `json:"text,omitempty"`    // recognized text or assistant sentence
	Audio   string     `json:"audio,omitempty"`   // base64 audio for "say"
	Mime    string     `json:"mime,omitempty"`    // MIME type of Audio
	Emoji   string     `json:"emoji,omitempty"`   // for "picture"; Text holds the written word
	Choices []choiceEv `json:"choices,omitempty"` // for "choices"
}

type choiceEv struct {
	Emoji string `json:"emoji"`
	Word  string `json:"word"`
}

type conversation struct {
	choices  []picture // offered with the last answer
	turns    []chatTurn
	lastUsed time.Time
}

type talker struct {
	cfg        config
	stt        transcriber
	tts        synthesizer
	chat       chatter
	summarizer summarizer

	ttsSlots chan struct{} // limits concurrent TTS requests per process

	mu       sync.Mutex
	convs    map[int64]*conversation
	cueCache map[cueKey]turnEvent
	inflight map[int64]*inflightTurn
	stored   map[int64]string // turn id of the last stored child utterance
	goodbyes map[int64]string // turn id of the last goodbye
}

func newTalker(cfg config, stt transcriber, tts synthesizer, chat chatter) *talker {
	sum, _ := chat.(summarizer)
	return &talker{
		cfg: cfg, stt: stt, tts: tts, chat: chat, summarizer: sum,
		ttsSlots: make(chan struct{}, 8),
		convs:    map[int64]*conversation{},
		cueCache: map[cueKey]turnEvent{},
		inflight: map[int64]*inflightTurn{},
		stored:   map[int64]string{},
		goodbyes: map[int64]string{},
	}
}

const turnTimeout = 60 * time.Second

// What is spoken of one answer at most, whatever the model writes.
const (
	maxSpokenSentences = 3
	maxSpokenWords     = 45
)

func (t *talker) dropIdle() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, c := range t.convs {
		if time.Since(c.lastUsed) > conversationIdle {
			delete(t.convs, id)
		}
	}
}

const conversationIdle = 30 * time.Minute

func (t *talker) history(userID int64) []chatTurn {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.convs[userID]
	if c == nil || time.Since(c.lastUsed) > conversationIdle {
		return nil
	}
	return append([]chatTurn(nil), c.turns...)
}

func (t *talker) remember(userID int64, turn chatTurn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.convs[userID]
	if c == nil || time.Since(c.lastUsed) > conversationIdle {
		c = &conversation{}
		t.convs[userID] = c
	}
	c.turns = append(c.turns, turn)
	// Trim in chunks, not one turn per turn: a stable history prefix keeps the prompt cache warm.
	if len(c.turns) > t.cfg.ConversationMaxTurns {
		drop := len(c.turns) - t.cfg.ConversationMaxTurns + t.cfg.ConversationMaxTurns/3
		c.turns = c.turns[min(drop, len(c.turns)-1):]
	}
	c.lastUsed = time.Now()
}

func (t *talker) forget(userID int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.convs, userID)
}

func (a *app) reset(w http.ResponseWriter, r *http.Request, u *user) {
	a.talk.forget(u.ID)
	writeJSON(w, map[string]bool{"ok": true})
}

// turn handles one spoken turn. It streams NDJSON events so the browser can play the first sentence
// while later sentences are still being generated.
func (a *app) turn(w http.ResponseWriter, r *http.Request, u *user) {
	loc := localeFor(u.Lang)
	r.Body = http.MaxBytesReader(w, r.Body, 15<<20)
	// The body is capped above, so keep everything in memory (no temp files on a read-only root).
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) || errors.Is(err, multipart.ErrMessageTooLarge) {
			httpError(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
		log.Printf("turn form: %v", err)
		httpError(w, "bad request", http.StatusBadRequest)
		return
	}
	// A turn is either a recording, a tapped topic card, or a tapped word (picture choice).
	in, msg := a.turnInput(r, u, loc)
	if msg != "" {
		httpError(w, msg, http.StatusBadRequest)
		return
	}
	n, err := a.db.turnsToday(u.ID)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	// Saying goodbye always works, also at the daily limit.
	if n >= a.cfg.MaxTurnsPerDay && !in.goodbye {
		httpError(w, loc.ErrDailyLimit, http.StatusTooManyRequests)
		return
	}
	if in.audio != nil && !a.sttAllowed(u.ID) { // a goodbye never carries audio
		httpError(w, loc.ErrSpeechLimit, http.StatusTooManyRequests)
		return
	}
	// One turn per child at a time: a new turn (e.g. a resend while the first try is still running
	// on a half-open connection) cancels the old one and waits for it to finish.
	ctx, cancel := context.WithTimeout(r.Context(), turnTimeout)
	defer cancel()
	finish := a.talk.beginTurn(u.ID, cancel)
	defer finish()
	use := &usage{}
	ctx = withUsage(ctx, use)
	defer func() {
		if err := a.db.addUsage(u.ID, dayKey(time.Now()), 1, use); err != nil {
			log.Printf("usage: %v", err)
		}
	}()

	// A resent turn (the answer to the first try got lost) replaces the earlier one.
	turnID := firstRunes(r.FormValue("turn_id"), 64)
	resent := turnID != "" && a.talk.isLastTurn(u.ID, turnID)
	if resent {
		a.talk.dropLastTurn(u.ID)
	}
	storedBefore := turnID != "" && a.talk.storedTurn(u.ID) == turnID
	if in.newConversation && !resent {
		a.talk.forget(u.ID) // a topic card starts a new conversation
	}
	if in.tapped != "" {
		// Use the offered spelling. A stale tap (after a restart or a long pause) is still the
		// child's answer; validTap already limits it to a few plain words.
		if word, ok := a.talk.offered(u.ID, in.tapped); ok {
			in.tapped, in.shown, in.model = word, word, fmt.Sprintf(loc.TapFormat, word)
		} else {
			log.Printf("tap user=%d: %q was not offered", u.ID, in.tapped)
		}
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher, _ := w.(http.Flusher)
	var writeMu sync.Mutex
	send := func(ev turnEvent) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = json.NewEncoder(w).Encode(ev)
		if flusher != nil {
			flusher.Flush()
		}
	}

	started := time.Now()
	var tm timings
	days := a.recentDayNotes(u.ID, time.Now())
	userText, role, modelText := in.shown, "tap", in.model
	if in.audio != nil {
		role = "user"
		sttStart := time.Now()
		userText, err = a.talk.transcribe(ctx, u, loc, in.audio, in.filename, days)
		tm.STT = time.Since(sttStart)
		if err != nil {
			log.Printf("stt: %v", err)
			send(turnEvent{Type: "error", Text: loc.ErrSTT})
			return
		}
		modelText = userText
	}
	send(turnEvent{Type: "user", Text: userText})

	voice := loc.voice(u.Tempo)
	if userText == "" {
		send(a.talk.sayEvent(ctx, voice, loc.NotHeard))
		if cs := a.talk.currentChoices(u.ID); cs != nil {
			send(choicesEvent(cs)) // offer the pictures again
		}
		send(turnEvent{Type: "done"})
		return
	}
	if !resent && !storedBefore {
		if err := a.db.addTranscript(u.ID, role, userText, 0); err != nil {
			log.Printf("transcript: %v", err)
		}
		a.talk.setStoredTurn(u.ID, turnID)
	}

	mlu, err := a.db.recentUtteranceLength(u.ID, 20)
	if err != nil {
		log.Printf("utterance length: %v", err)
	}
	mems, err := a.db.memories(u.ID, memoriesInPrompt)
	if err != nil {
		log.Printf("memories: %v", err)
	}
	now := time.Now().In(appLocation)
	req := chatRequest{
		System:  append([]string{loc.SystemPrompt}, childContext(loc, u, mlu, mems, now, days)...),
		History: a.talk.history(u.ID),
		User:    modelText,
		Image:   in.image,
	}
	if h := req.History; in.audio != nil && len(h) > 0 && isRepeat(h[len(h)-1], modelText) {
		// Children often repeat on purpose (safe ground, or not sure they were heard): a fresh
		// answer, never "you said that already".
		req.User = modelText + "\n" + loc.RepeatHint
	}
	if in.goodbye {
		if turnID != "" && a.talk.goodbyeDone(u.ID, turnID) {
			// The goodbye was already said (its answer got lost): no second call, no second summary.
			send(a.talk.sayEvent(ctx, voice, loc.GoodbyeShort))
			send(turnEvent{Type: "done"})
			return
		}
		if len(req.History) == 0 {
			req.User = loc.GoodbyeEmpty.Prompt // nothing to recall: don't let the model invent things
		}
	}
	var echo string
	if in.tapped != "" {
		// The tapped word is spoken first as a cue (not as part of the answer).
		echo = in.tapped
	}
	var firstAudio time.Duration
	res, err := a.talk.reply(ctx, req, loc, voice, echo, in.goodbye, func(ev turnEvent) {
		if firstAudio == 0 && ev.Type == "say" {
			firstAudio = time.Since(started)
		}
		send(ev)
	})
	if res.Alert && !in.goodbye {
		// Record a safety flag no matter what happens to the answer.
		log.Printf("turn user=%d: the parents should know about this", u.ID)
		if err := a.db.markLastChildLineAlert(u.ID); err != nil {
			log.Printf("transcript: %v", err)
		}
	}
	answer := res.Spoken
	if err != nil {
		log.Printf("reply: %v", err)
		if answer == "" {
			send(turnEvent{Type: "error", Text: loc.ErrLLM})
			return
		}
		// Part of the answer was already spoken: keep it so the next turn has the right context.
	}
	stored := answer
	if err != nil {
		stored += " (unterbrochen)" // for the admin: the child may not have heard all of it
	}
	if res.Capped {
		stored += " (gekürzt)"
	}
	if res.Picture != nil {
		stored = res.Picture.Emoji + " " + stored
	}
	tm.FirstAudio = firstAudio
	if !res.FirstText.IsZero() {
		tm.FirstToken = res.FirstText.Sub(res.ChatStart) // the model alone
	}
	log.Printf("turn user=%d stt=%s first-token=%s first-audio=%s tokens in=%d cached=%d out=%d",
		u.ID, tm.STT.Round(time.Millisecond), tm.FirstToken.Round(time.Millisecond), tm.FirstAudio.Round(time.Millisecond),
		use.InputTokens, use.CacheRead, use.OutputTokens)
	if err := a.db.addAnswer(u.ID, stored, tm); err != nil {
		log.Printf("transcript: %v", err)
	}
	if res.Unclear && role == "user" {
		if err := a.db.markLastUtteranceUnclear(u.ID); err != nil {
			log.Printf("transcript: %v", err)
		}
	}
	// The history keeps the marker so the model sees its own format and can keep the picture.
	// If the model forgot it, the picture still on screen stands in.
	pic := res.Picture
	if pic == nil && !res.Fallback {
		pic = a.talk.lastPicture(u.ID)
	}
	remembered := answer
	if pic != nil {
		remembered = pic.marker() + " " + answer
	}
	if res.Choices != nil {
		remembered += " " + choicesMarker(res.Choices)
	}
	a.talk.remember(u.ID, chatTurn{User: modelText, Assistant: remembered, ID: turnID, Unclear: res.Unclear, Image: in.image})
	a.talk.setChoices(u.ID, res.Choices)
	send(turnEvent{Type: "done"})
	if in.goodbye {
		// The conversation is over: start the next one fresh and write the parents' note now.
		a.talk.setGoodbyeDone(u.ID, turnID)
		a.talk.forget(u.ID)
		go func() {
			if err := a.summarizeUser(context.Background(), u, time.Now().Add(time.Second)); err != nil {
				log.Printf("summary user=%d: %v", u.ID, err)
			}
		}()
	}
}

// transcribe turns the recording into text. Names from the profile help spelling, but the hint
// asks for a literal transcript so that mispronounced words stay visible to the model.
func (t *talker) transcribe(ctx context.Context, u *user, loc *locale, audio []byte, filename string, days []dayNote) (string, error) {
	hint := loc.STTHint
	// Only single nouns and names from the day notes ("Zoo, Oma"): whole sentences in the hint
	// make the transcriber echo them when the child mumbles.
	var words []string
	for _, d := range days {
		words = append(words, nounsOf(d.Text)...)
	}
	if len(words) > 10 {
		words = words[:10]
	}
	if len(words) > 0 {
		hint += loc.STTNamesHint + strings.Join(words, ", ") + "."
	}
	if p := strings.TrimSpace(u.Profile); p != "" {
		hint += loc.STTProfileHint + firstRunes(p, 600)
	}
	text, err := t.stt.Transcribe(ctx, audio, filename, loc, hint)
	return strings.TrimSpace(text), err
}

// childContext returns the per-child system prompt blocks: profile, memories, target words and level.
func childContext(loc *locale, u *user, mlu float64, mems []memory, today time.Time, days []dayNote) []string {
	out := []string{loc.todayLine(today)}
	if p := strings.TrimSpace(u.Profile); p != "" {
		out = append(out, loc.ProfileIntro+p)
	}
	if len(days) > 0 {
		var b strings.Builder
		b.WriteString(loc.DayNotesIntro)
		for _, d := range days {
			fmt.Fprintf(&b, "- %s: %s\n", loc.relativeDay(d.Day, today), d.Text)
		}
		out = append(out, strings.TrimRight(b.String(), "\n"))
	}
	if !u.UseMemories {
		mems = nil
	}
	if m := memoryContext(loc, mems, today); m != "" {
		out = append(out, m)
	}
	var words []string
	for _, w := range strings.Split(u.TargetWords, "\n") {
		if w = strings.TrimSpace(w); w != "" {
			words = append(words, "- "+w)
		}
	}
	if len(words) > 0 {
		out = append(out, loc.TargetWordsIntro+strings.Join(words, "\n"))
	}
	return append(out, loc.levelInstruction(mlu))
}

type replyResult struct {
	Spoken    string   // the text that was (or is being) spoken, without picture marker
	Picture   *picture // nil if the model sent none
	Fallback  bool     // the answer was replaced by the friendly fallback
	Choices   []picture
	Unclear   bool      // the model said it did not understand the child
	Alert     bool      // the parents should know about what the child said
	Capped    bool      // the answer was cut after maxSpokenSentences / maxSpokenWords
	FirstText time.Time // when the model's first text arrived
	ChatStart time.Time // when the model request started
}

// reply streams the chat answer, cuts it into sentences and synthesizes them concurrently while
// emitting them in order. A leading picture marker is sent as a "picture" event first.
func (t *talker) reply(ctx context.Context, req chatRequest, loc *locale, voice, echo string, noChoices bool, send func(turnEvent)) (replyResult, error) {
	slots := make(chan chan turnEvent, 32)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for slot := range slots {
			send(<-slot)
		}
	}()
	if echo != "" {
		// Synthesized while the model is already thinking.
		slot := make(chan turnEvent, 1)
		slots <- slot
		go func() {
			ev := t.sayEvent(ctx, voice, echo)
			ev.Type = "echo"
			slot <- ev
		}()
	}
	var res replyResult
	sendPicture := func(p *picture) {
		slot := make(chan turnEvent, 1)
		if p == nil {
			slot <- turnEvent{Type: "picture"} // hide the picture
		} else {
			slot <- turnEvent{Type: "picture", Emoji: p.Emoji, Text: p.Word}
		}
		slots <- slot
	}
	var spoken []string
	// A hard cap on what is spoken, whatever the model writes: a rambling answer is cut.
	chatCtx, stopChat := context.WithCancel(ctx)
	defer stopChat()
	words := 0
	emit := func(sentence string) {
		// Flags count even after the cap.
		if unclearRe.MatchString(sentence) {
			res.Unclear = true
		}
		if alertRe.MatchString(sentence) {
			res.Alert = true
		}
		if res.Capped {
			return
		}
		if cs := parseChoices(sentence); cs != nil && res.Choices == nil && echo == "" && !noChoices {
			// No choices on the answer to a tap: speech stays the first channel.
			res.Choices = cs
			slot := make(chan turnEvent, 1)
			slot <- choicesEvent(cs)
			slots <- slot
		}
		if res.Picture == nil {
			// The model may put the marker later than asked; still show it.
			if p := parseMarker(choicesRe.ReplaceAllString(sentence, "")); p != nil {
				res.Picture = p
				sendPicture(p)
			}
		}
		if sentence = stripMarkers(sentence); sentence == "" {
			return
		}
		spoken = append(spoken, sentence)
		slot := make(chan turnEvent, 1)
		slots <- slot
		go func() { slot <- t.sayEvent(ctx, voice, sentence) }()
		words += len(strings.Fields(sentence))
		// An answer for the parents' attention may be longer: the advice must not be cut off.
		limitS, limitW := maxSpokenSentences, maxSpokenWords
		if res.Alert {
			limitS, limitW = 5, 80
		}
		if len(spoken) >= limitS || words >= limitW {
			res.Capped = true
			stopChat()
		}
	}

	var filter markerFilter
	var pending strings.Builder
	split := func(text string) {
		if filter.unclear {
			res.Unclear = true
		}
		if filter.alert {
			res.Alert = true
		}
		if filter.pic != nil && res.Picture == nil {
			res.Picture = filter.pic
			sendPicture(filter.pic)
		}
		pending.WriteString(text)
		for {
			s, rest, ok := cutSentence(pending.String())
			if !ok {
				return
			}
			emit(s)
			pending.Reset()
			pending.WriteString(rest)
		}
	}
	res.ChatStart = time.Now()
	full, refused, err := t.chat.Chat(chatCtx, req, func(text string) {
		if res.FirstText.IsZero() {
			res.FirstText = time.Now()
		}
		split(filter.feed(text))
	})
	if res.Capped && ctx.Err() == nil {
		log.Printf("answer capped after %d sentences / %d words", len(spoken), words)
		err = nil // we stopped it on purpose
		pending.Reset()
	}
	split(filter.flush())
	if err == nil && (refused || len(spoken) == 0 && stripMarkers(pending.String()) == "") {
		// A refused or empty answer must never end up in the history (an empty assistant turn
		// would make every following request fail). Redirect the conversation in a friendly way.
		pending.Reset()
		res.Fallback = true
		if res.Choices != nil {
			res.Choices = nil
			slot := make(chan turnEvent, 1)
			slot <- turnEvent{Type: "choices"} // clear
			slots <- slot
		}
		if res.Picture != nil {
			// Never leave the picture of a refused topic on screen or in the history.
			res.Picture = nil
			sendPicture(nil)
		}
		emit(loc.RefusalFallback)
	}
	if s := strings.TrimSpace(pending.String()); s != "" && err == nil {
		emit(s)
	}
	close(slots)
	<-done
	_ = full
	res.Spoken = strings.Join(spoken, " ")
	return res, err
}

func (t *talker) sayEvent(ctx context.Context, voice, text string) turnEvent {
	select {
	case t.ttsSlots <- struct{}{}:
		defer func() { <-t.ttsSlots }()
	case <-ctx.Done():
		return turnEvent{Type: "say", Text: text}
	}
	audio, mime, err := t.tts.Synthesize(ctx, text, voice)
	if err != nil {
		log.Printf("tts: %v", err)
		return turnEvent{Type: "say", Text: text}
	}
	return turnEvent{Type: "say", Text: text, Audio: base64.StdEncoding.EncodeToString(audio), Mime: mime}
}

// cutSentence returns the first complete sentence in s (ending in . ! or ? followed by whitespace).
// It never cuts inside a [[…]] marker.
func cutSentence(s string) (sentence, rest string, ok bool) {
	runes := []rune(s)
	inMarker := false
	for i := 0; i < len(runes)-1; i++ {
		if runes[i] == '[' && runes[i+1] == '[' {
			inMarker = true
		}
		if inMarker {
			if runes[i] == ']' && runes[i+1] == ']' {
				inMarker = false
			}
			continue
		}
		if !strings.ContainsRune(".!?", runes[i]) || !unicode.IsSpace(runes[i+1]) {
			continue
		}
		sentence = strings.TrimSpace(string(runes[:i+1]))
		if sentence == "" {
			continue
		}
		return sentence, string(runes[i+1:]), true
	}
	return "", s, false
}

func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// lastPicture returns the picture of the most recent answer in the conversation, if any.
func (t *talker) lastPicture(userID int64) *picture {
	h := t.history(userID)
	for i := len(h) - 1; i >= 0; i-- {
		if p := parseMarker(h[i].Assistant); p != nil {
			return p
		}
	}
	return nil
}

type turnInput struct {
	audio           []byte
	filename        string
	shown           string // what the child "said", for the transcript and the bubble
	model           string // what the model gets as the user message
	newConversation bool
	goodbye         bool   // the child said goodbye: end the conversation
	tapped          string // a picture choice the child tapped
	image           *image // the photo of the day, shown to the model
}

func (a *app) turnInput(r *http.Request, u *user, loc *locale) (turnInput, string) {
	if r.FormValue("goodbye") == "1" {
		g := loc.Goodbye
		return turnInput{shown: g.Emoji + " " + g.Label, model: g.Prompt, goodbye: true}, ""
	}
	if id := r.FormValue("topic"); id != "" && id == loc.PhotoTopic.ID {
		t := loc.PhotoTopic
		img, ago := a.recentPhoto(u.ID)
		if img == nil {
			// Deleted meanwhile (or a card left over on the screen): talk about the day anyway.
			return turnInput{shown: t.Emoji + " " + t.Label, model: loc.PhotoGone, newConversation: true}, ""
		}
		note, _ := a.db.dayNote(u.ID, dayKey(noonDaysAgo(time.Now(), ago)))
		if note == "" {
			note = loc.PhotoNoNote
		}
		when := loc.relativeDay(noonDaysAgo(time.Now(), ago), time.Now().In(appLocation))
		return turnInput{shown: t.Emoji + " " + t.Label, model: fmt.Sprintf(loc.PhotoFormat, when, note), newConversation: true, image: img}, ""
	}
	if id := r.FormValue("topic"); id != "" {
		t := loc.topic(id)
		if t == nil {
			return turnInput{}, "unknown topic"
		}
		return turnInput{shown: t.Emoji + " " + t.Label, model: fmt.Sprintf(loc.TopicFormat, t.Label, t.Prompt), newConversation: true}, ""
	}
	if word := strings.TrimSpace(r.FormValue("tap")); word != "" {
		if !validTap(word) {
			return turnInput{}, "invalid tap"
		}
		return turnInput{shown: word, model: fmt.Sprintf(loc.TapFormat, word), tapped: word}, ""
	}
	file, hdr, err := r.FormFile("audio")
	if err != nil {
		return turnInput{}, "audio missing"
	}
	defer file.Close()
	audio, err := io.ReadAll(file)
	if err != nil {
		return turnInput{}, "audio unreadable"
	}
	return turnInput{audio: audio, filename: hdr.Filename}, ""
}

func (a *app) topics(w http.ResponseWriter, r *http.Request, u *user) {
	loc := localeFor(u.Lang)
	if loc.PhotoTopic.ID == "" || !a.hasRecentPhoto(u.ID) {
		writeJSON(w, loc.Topics)
		return
	}
	// The photo of the day comes first: the child's own day is the best topic.
	writeJSON(w, append([]topic{loc.PhotoTopic}, loc.Topics...))
}

// validTap accepts a short word or phrase as shown on a picture: letters, spaces and hyphens,
// at most 3 words and 40 characters. It keeps app hints in the model input unambiguous.
func validTap(s string) bool {
	if utf8.RuneCountInString(s) > 40 || len(strings.Fields(s)) > 3 {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && r != ' ' && r != '-' {
			return false
		}
	}
	return true
}

// setChoices remembers the picture choices offered with the last answer.
func (t *talker) setChoices(userID int64, cs []picture) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c := t.convs[userID]; c != nil {
		c.choices = cs
	}
}

// offered returns the offered spelling of word if it is one of the last offered choices.
func (t *talker) offered(userID int64, word string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.convs[userID]
	if c == nil || time.Since(c.lastUsed) > conversationIdle {
		return "", false
	}
	for _, p := range c.choices {
		if strings.EqualFold(p.Word, word) {
			return p.Word, true
		}
	}
	return "", false
}

func choicesEvent(cs []picture) turnEvent {
	ev := turnEvent{Type: "choices"}
	for _, c := range cs {
		ev.Choices = append(ev.Choices, choiceEv{Emoji: c.Emoji, Word: c.Word})
	}
	return ev
}

// currentChoices returns the choices offered with the last answer, if the conversation is active.
func (t *talker) currentChoices(userID int64) []picture {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.convs[userID]
	if c == nil || time.Since(c.lastUsed) > conversationIdle {
		return nil
	}
	return c.choices
}

type dayNote struct {
	Day  time.Time
	Text string
}

// nounsOf returns the capitalised words of a German text (nouns and names), without duplicates.
func nounsOf(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && r != '-' }) {
		r := []rune(w)
		if len(r) < 2 || !unicode.IsUpper(r[0]) || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	return out
}

// noonDaysAgo returns noon of the calendar day n days before now, in the app's time zone
// (noon keeps daylight-saving changes away from the day boundary).
func noonDaysAgo(now time.Time, n int) time.Time {
	y, m, d := now.In(appLocation).Date()
	return time.Date(y, m, d-n, 12, 0, 0, 0, appLocation)
}

// recentDayNotes returns the parents' notes for yesterday and today, oldest first.
func (a *app) recentDayNotes(userID int64, now time.Time) []dayNote {
	var out []dayNote
	for _, d := range []time.Time{noonDaysAgo(now, 1), noonDaysAgo(now, 0)} {
		text, err := a.db.dayNote(userID, dayKey(d))
		if err != nil {
			log.Printf("day note: %v", err)
			continue
		}
		if text != "" {
			out = append(out, dayNote{Day: d, Text: text})
		}
	}
	return out
}

func (a *app) adminSetDayNote(w http.ResponseWriter, r *http.Request, _ *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	var req struct {
		Text      string `json:"text"`
		Yesterday bool   `json:"yesterday"` // edit yesterday's note (e.g. written after midnight)
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || utf8.RuneCountInString(req.Text) > 500 {
		httpError(w, "Höchstens 500 Zeichen.", http.StatusBadRequest)
		return
	}
	if _, err := a.db.userByID(id); err != nil {
		httpError(w, "no such user", http.StatusNotFound)
		return
	}
	day := noonDaysAgo(time.Now(), 0)
	if req.Yesterday {
		day = noonDaysAgo(time.Now(), 1)
	}
	if err := a.db.setDayNote(id, dayKey(day), req.Text); err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// isLastTurn reports whether id is the id of the last remembered turn.
func (t *talker) isLastTurn(userID int64, id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.convs[userID]
	return c != nil && len(c.turns) > 0 && c.turns[len(c.turns)-1].ID == id
}

func (t *talker) dropLastTurn(userID int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c := t.convs[userID]; c != nil && len(c.turns) > 0 {
		c.turns = c.turns[:len(c.turns)-1]
		c.choices = nil
	}
}

type inflightTurn struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// beginTurn makes the new turn the only one running for this child: a turn still in flight is
// cancelled and awaited (bounded). The returned func must be called when the turn ends.
func (t *talker) beginTurn(userID int64, cancel context.CancelFunc) func() {
	me := &inflightTurn{cancel: cancel, done: make(chan struct{})}
	t.mu.Lock()
	old := t.inflight[userID]
	t.inflight[userID] = me
	t.mu.Unlock()
	if old != nil {
		old.cancel()
		select {
		case <-old.done:
		case <-time.After(10 * time.Second):
			log.Printf("turn user=%d: previous turn did not stop in time", userID)
		}
	}
	return func() {
		t.mu.Lock()
		if t.inflight[userID] == me {
			delete(t.inflight, userID)
		}
		t.mu.Unlock()
		close(me.done)
	}
}

// storedTurn is the id of the last turn whose child utterance is already in the transcript.
func (t *talker) storedTurn(userID int64) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stored[userID]
}

func (t *talker) setStoredTurn(userID int64, id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stored[userID] = id
}

type cueKey struct{ voice, text string }

// cues returns the locale's short messages as audio in the child's voice (cached).
func (a *app) cues(w http.ResponseWriter, r *http.Request, u *user) {
	loc := localeFor(u.Lang)
	voice := loc.voice(u.Tempo)
	out := map[string]turnEvent{}
	for name, text := range loc.Cues {
		key := cueKey{voice, text}
		a.talk.mu.Lock()
		ev, ok := a.talk.cueCache[key]
		a.talk.mu.Unlock()
		if !ok {
			ev = a.talk.sayEvent(r.Context(), voice, text)
			if ev.Audio == "" {
				continue // TTS failed; the page falls back to the browser voice
			}
			a.talk.mu.Lock()
			a.talk.cueCache[key] = ev
			a.talk.mu.Unlock()
		}
		out[name] = ev
	}
	writeJSON(w, out)
}

// say speaks a single word or short phrase in the child's app voice (pictures on the goodbye strip).
func (a *app) say(w http.ResponseWriter, r *http.Request, u *user) {
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || !validTap(strings.TrimSpace(req.Text)) {
		httpError(w, "bad request", http.StatusBadRequest)
		return
	}
	if !a.sayLimit.allow(strconv.FormatInt(u.ID, 10)) {
		httpError(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	loc := localeFor(u.Lang)
	key := cueKey{loc.voice(u.Tempo), strings.TrimSpace(req.Text)}
	a.talk.mu.Lock()
	ev, ok := a.talk.cueCache[key]
	a.talk.mu.Unlock()
	if !ok {
		use := &usage{}
		ev = a.talk.sayEvent(withUsage(r.Context(), use), key.voice, key.text)
		if err := a.db.addUsage(u.ID, dayKey(time.Now()), 0, use); err != nil {
			log.Printf("usage: %v", err)
		}
		if ev.Audio != "" {
			a.talk.mu.Lock()
			if len(a.talk.cueCache) > 500 {
				a.talk.cueCache = map[cueKey]turnEvent{} // simple bound
			}
			a.talk.cueCache[key] = ev
			a.talk.mu.Unlock()
		}
	}
	writeJSON(w, ev)
}

// goodbyeDone reports whether the goodbye with this turn id was already handled.
func (t *talker) goodbyeDone(userID int64, id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.goodbyes[userID] == id
}

func (t *talker) setGoodbyeDone(userID int64, id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.goodbyes[userID] = id
}

// isRepeat says whether the child said the same as in the last turn. Not after an answer that did
// not understand (saying it again is the right thing then), and not for a one-word answer to a
// new question ("Ja." to two different questions).
func isRepeat(last chatTurn, now string) bool {
	if last.Unclear || !sameWords(last.User, now) {
		return false
	}
	return len(strings.Fields(now)) >= 2 || !strings.Contains(last.Assistant, "?")
}

// sameWords compares two utterances by their words (case and punctuation do not matter).
func sameWords(a, b string) bool {
	norm := func(s string) string {
		var ws []string
		for _, w := range strings.Fields(s) {
			if f := foldWord(w); f != "" {
				ws = append(ws, f)
			}
		}
		return strings.Join(ws, " ")
	}
	x := norm(a)
	return x != "" && x == norm(b)
}
