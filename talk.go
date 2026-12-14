package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
)

type turnEvent struct {
	Type  string `json:"type"`            // "user", "say", "error", "done"
	Text  string `json:"text,omitempty"`  // recognized text or assistant sentence
	Audio string `json:"audio,omitempty"` // base64 audio for "say"
	Mime  string `json:"mime,omitempty"`  // MIME type of Audio
}

type conversation struct {
	turns    []chatTurn
	lastUsed time.Time
}

type talker struct {
	cfg  config
	stt  transcriber
	tts  synthesizer
	chat chatter

	ttsSlots chan struct{} // limits concurrent TTS requests per process

	mu    sync.Mutex
	convs map[int64]*conversation
}

func newTalker(cfg config, stt transcriber, tts synthesizer, chat chatter) *talker {
	return &talker{
		cfg: cfg, stt: stt, tts: tts, chat: chat,
		ttsSlots: make(chan struct{}, 8),
		convs:    map[int64]*conversation{},
	}
}

const turnTimeout = 60 * time.Second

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
	if over := len(c.turns) - t.cfg.ConversationMaxTurns; over > 0 {
		c.turns = c.turns[over:]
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
	n, err := a.db.turnsToday(u.ID)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	if n >= a.cfg.MaxTurnsPerDay {
		httpError(w, loc.ErrDailyLimit, http.StatusTooManyRequests)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 15<<20)
	file, hdr, err := r.FormFile("audio")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			httpError(w, "audio too large", http.StatusRequestEntityTooLarge)
			return
		}
		httpError(w, "audio missing", http.StatusBadRequest)
		return
	}
	audio, err := io.ReadAll(file)
	file.Close()
	if err != nil {
		httpError(w, "audio too large", http.StatusBadRequest)
		return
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

	ctx, cancel := context.WithTimeout(r.Context(), turnTimeout)
	defer cancel()
	hint := loc.STTHint
	if p := strings.TrimSpace(u.Profile); p != "" {
		hint += loc.STTNamesHint + firstRunes(p, 600)
	}
	userText, err := a.talk.stt.Transcribe(ctx, audio, hdr.Filename, loc, hint)
	if err != nil {
		log.Printf("stt: %v", err)
		send(turnEvent{Type: "error", Text: loc.ErrSTT})
		return
	}
	userText = strings.TrimSpace(userText)
	send(turnEvent{Type: "user", Text: userText})

	if userText == "" {
		a.talk.say(ctx, send, loc, loc.NotHeard)
		send(turnEvent{Type: "done"})
		return
	}
	if err := a.db.addTranscript(u.ID, "user", userText); err != nil {
		log.Printf("transcript: %v", err)
	}

	answer, err := a.talk.reply(ctx, u, loc, userText, send)
	if err != nil {
		log.Printf("reply: %v", err)
		if answer == "" {
			send(turnEvent{Type: "error", Text: loc.ErrLLM})
			return
		}
		// Part of the answer was already spoken: keep it so the next turn has the right context.
	}
	if err := a.db.addTranscript(u.ID, "assistant", answer); err != nil {
		log.Printf("transcript: %v", err)
	}
	a.talk.remember(u.ID, chatTurn{User: userText, Assistant: answer})
	send(turnEvent{Type: "done"})
}

// reply streams the chat answer, cuts it into sentences and synthesizes them concurrently while
// emitting them in order.
func (t *talker) reply(ctx context.Context, u *user, loc *locale, userText string, send func(turnEvent)) (string, error) {
	req := chatRequest{System: []string{loc.SystemPrompt}, History: t.history(u.ID), User: userText}
	if p := strings.TrimSpace(u.Profile); p != "" {
		req.System = append(req.System, loc.ProfileIntro+p)
	}

	slots := make(chan chan turnEvent, 32)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for slot := range slots {
			send(<-slot)
		}
	}()
	var spoken []string
	emit := func(sentence string) {
		spoken = append(spoken, sentence)
		slot := make(chan turnEvent, 1)
		slots <- slot
		go func() { slot <- t.sayEvent(ctx, loc, sentence) }()
	}

	var pending strings.Builder
	full, refused, err := t.chat.Chat(ctx, req, func(text string) {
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
	})
	if err == nil && (refused || strings.TrimSpace(full) == "") {
		// A refused or empty answer must never end up in the history (an empty assistant turn
		// would make every following request fail). Redirect the conversation in a friendly way.
		full = loc.RefusalFallback
		pending.Reset()
		emit(full)
	}
	if s := strings.TrimSpace(pending.String()); s != "" && err == nil {
		emit(s)
	}
	close(slots)
	<-done
	if err != nil {
		// Return what was spoken so far, if anything.
		return strings.Join(spoken, " "), err
	}
	return strings.TrimSpace(full), nil
}

func (t *talker) sayEvent(ctx context.Context, loc *locale, text string) turnEvent {
	select {
	case t.ttsSlots <- struct{}{}:
		defer func() { <-t.ttsSlots }()
	case <-ctx.Done():
		return turnEvent{Type: "say", Text: text}
	}
	audio, mime, err := t.tts.Synthesize(ctx, text, loc)
	if err != nil {
		log.Printf("tts: %v", err)
		return turnEvent{Type: "say", Text: text}
	}
	return turnEvent{Type: "say", Text: text, Audio: base64.StdEncoding.EncodeToString(audio), Mime: mime}
}

func (t *talker) say(ctx context.Context, send func(turnEvent), loc *locale, text string) {
	send(t.sayEvent(ctx, loc, text))
}

// cutSentence returns the first complete sentence in s (ending in . ! or ? followed by whitespace).
func cutSentence(s string) (sentence, rest string, ok bool) {
	runes := []rune(s)
	for i := 0; i < len(runes)-1; i++ {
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
