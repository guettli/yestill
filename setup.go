package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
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
	use := &usage{}
	ctx = withUsage(ctx, use)
	defer func() {
		if err := a.db.addUsage(u.ID, dayKey(time.Now()), 0, use); err != nil {
			log.Printf("usage: %v", err)
		}
	}()
	var steps []selftestStep
	run := func(name, provider string, f func() (string, error)) bool {
		start := time.Now()
		detail, err := f()
		st := selftestStep{Name: name, OK: err == nil, MS: time.Since(start).Milliseconds(), Detail: detail}
		if err != nil {
			st.Detail = selftestHint(err, provider)
		}
		steps = append(steps, st)
		return err == nil
	}
	sentence := "Hallo, ich bin dein Sprechfreund."
	var audio []byte
	var mime string
	run("Stimme (OpenAI)", "openai", func() (string, error) {
		var err error
		audio, mime, err = a.talk.tts.Synthesize(ctx, sentence, loc.voice(u.Tempo))
		return mime, err
	})
	if len(audio) > 0 {
		run("Spracherkennung (OpenAI)", "openai", func() (string, error) {
			name := "selftest.mp3"
			if strings.Contains(mime, "wav") {
				name = "selftest.wav"
			}
			text, err := a.talk.stt.Transcribe(ctx, audio, name, loc, loc.STTHint)
			if err != nil {
				return "", err
			}
			// It must understand the app's own clear voice.
			if !strings.Contains(strings.ToLower(text), "sprechfreund") {
				return "", fmt.Errorf("hat die eigene Stimme nicht richtig erkannt: „%s“", strings.TrimSpace(text))
			}
			return "erkannt: „" + strings.TrimSpace(text) + "“", nil
		})
	} else {
		steps = append(steps, selftestStep{Name: "Spracherkennung (OpenAI)", Detail: "übersprungen (keine Stimme)"})
	}
	run("KI (Anthropic, "+a.cfg.ClaudeModel+")", "anthropic", func() (string, error) {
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
func selftestHint(err error, provider string) string {
	msg := err.Error()
	key, model := "OPENAI_API_KEY", "STT_MODEL / TTS_MODEL"
	if provider == "anthropic" {
		key, model = "ANTHROPIC_API_KEY", "CLAUDE_MODEL"
	}
	switch {
	case errors.Is(err, errNotConfigured):
		return "API-Schlüssel fehlen (ANTHROPIC_API_KEY, OPENAI_API_KEY)."
	case errors.Is(err, context.DeadlineExceeded):
		return "Zeitüberschreitung: Netz oder Anbieter gerade langsam. Später nochmal versuchen."
	case strings.Contains(msg, "401 Unauthorized"), strings.Contains(msg, "invalid x-api-key"), strings.Contains(msg, "Incorrect API key"):
		return key + " ungültig: " + firstRunes(msg, 200)
	case strings.Contains(msg, "429 Too Many Requests"), strings.Contains(msg, "insufficient_quota"):
		return "Zu viele Anfragen oder kein Guthaben (" + key + "): " + firstRunes(msg, 200)
	case strings.Contains(msg, "404 Not Found"), strings.Contains(msg, "model_not_found"), strings.Contains(msg, "not_found_error"):
		return "Modell nicht verfügbar (" + model + "): " + firstRunes(msg, 200)
	case strings.Contains(msg, "529"), strings.Contains(msg, "overloaded"), strings.Contains(msg, " 50"):
		return "Anbieter gestört, bitte später erneut versuchen: " + firstRunes(msg, 200)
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
	ev := a.gameSay(r, u, loc.voice(tempo), "Oh, ein großer Hund! Ist er braun oder schwarz?")
	if ev.Audio == "" {
		httpError(w, "Die Stimme konnte nicht erzeugt werden. Selbsttest ausführen.", http.StatusBadGateway)
		return
	}
	writeJSON(w, ev)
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
	use := &usage{}
	text, err := a.talk.stt.Transcribe(withUsage(r.Context(), use), audio, hdr.Filename, loc, loc.STTHint)
	if err := a.db.addUsage(u.ID, dayKey(time.Now()), 0, use); err != nil {
		log.Printf("usage: %v", err)
	}
	if err != nil {
		writeJSON(w, map[string]string{"error": selftestHint(err, "openai")})
		return
	}
	writeJSON(w, map[string]string{"text": strings.TrimSpace(text)})
}
