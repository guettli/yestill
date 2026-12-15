package main

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"time"
)

// Setup helpers for parents: a self-test of the three AI services, a voice preview per tempo
// and a microphone test that shows what the speech recognition understood.

type selftestStep struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	MS     int64  `json:"ms"`
	Detail string `json:"detail"`
}

// adminSelftest: voice -> speech recognition of that voice -> one short model answer.
func (a *app) adminSelftest(w http.ResponseWriter, r *http.Request, u *user) {
	loc := localeFor(u.Lang)
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	var steps []selftestStep
	run := func(name string, f func() (string, error)) bool {
		start := time.Now()
		detail, err := f()
		st := selftestStep{Name: name, OK: err == nil, MS: time.Since(start).Milliseconds(), Detail: detail}
		if err != nil {
			st.Detail = selftestHint(err)
		}
		steps = append(steps, st)
		return err == nil
	}
	sentence := "Hallo, ich bin dein Sprechfreund."
	var audio []byte
	var mime string
	run("Stimme (OpenAI)", func() (string, error) {
		var err error
		audio, mime, err = a.talk.tts.Synthesize(ctx, sentence, loc.voice(u.Tempo))
		return mime, err
	})
	if len(audio) > 0 {
		run("Spracherkennung (OpenAI)", func() (string, error) {
			name := "selftest.mp3"
			if strings.Contains(mime, "wav") {
				name = "selftest.wav"
			}
			text, err := a.talk.stt.Transcribe(ctx, audio, name, loc, loc.STTHint)
			return "erkannt: „" + strings.TrimSpace(text) + "“", err
		})
	}
	run("KI (Anthropic, "+a.cfg.ClaudeModel+")", func() (string, error) {
		var first time.Duration
		start := time.Now()
		full, _, err := a.talk.chat.Chat(ctx, chatRequest{
			System: []string{loc.SystemPrompt, loc.levelInstruction(0)},
			User:   "[Hinweis der App: Selbsttest. Begrüße das Kind kurz.]",
		}, func(string) {
			if first == 0 {
				first = time.Since(start)
			}
		})
		return "„" + stripMarkers(full) + "“, erstes Wort nach " + first.Round(10*time.Millisecond).String(), err
	})
	writeJSON(w, map[string]any{"steps": steps, "audio": base64.StdEncoding.EncodeToString(audio)})
}

// selftestHint turns provider errors into something a parent can act on.
func selftestHint(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "not configured"):
		return "API-Schlüssel fehlen (ANTHROPIC_API_KEY, OPENAI_API_KEY)."
	case strings.Contains(msg, "401"), strings.Contains(msg, "invalid x-api-key"), strings.Contains(msg, "Incorrect API key"):
		return "API-Schlüssel ungültig: " + firstRunes(msg, 200)
	case strings.Contains(msg, "429"):
		return "Zu viele Anfragen oder kein Guthaben: " + firstRunes(msg, 200)
	case strings.Contains(msg, "404") || strings.Contains(msg, "model"):
		return "Modell nicht verfügbar (CLAUDE_MODEL?): " + firstRunes(msg, 200)
	}
	return firstRunes(msg, 300)
}

// adminVoicePreview speaks a sample sentence at the given tempo.
func (a *app) adminVoicePreview(w http.ResponseWriter, r *http.Request, u *user) {
	loc := localeFor(u.Lang)
	tempo := r.URL.Query().Get("tempo")
	if _, ok := loc.Tempos[tempo]; !ok {
		httpError(w, "unknown tempo", http.StatusBadRequest)
		return
	}
	writeJSON(w, a.gameSay(r, u, loc.voice(tempo), "Oh, ein großer Hund! Ist er braun oder schwarz?"))
}

// adminSTTTest transcribes a short recording and returns the text (nothing is stored).
func (a *app) adminSTTTest(w http.ResponseWriter, r *http.Request, u *user) {
	r.Body = http.MaxBytesReader(w, r.Body, 15<<20)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		httpError(w, "bad request", http.StatusBadRequest)
		return
	}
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
	loc := localeFor(u.Lang)
	text, err := a.talk.stt.Transcribe(r.Context(), audio, hdr.Filename, loc, loc.STTHint)
	if err != nil {
		writeJSON(w, map[string]string{"error": selftestHint(err)})
		return
	}
	writeJSON(w, map[string]string{"text": strings.TrimSpace(text)})
}
