package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// basePrompt is identical for every request so it can be cached. Per-child details go in a second block.
const basePrompt = `Du bist "Sprechfreund", ein fröhlicher, geduldiger Gesprächspartner für ein Kind mit Down-Syndrom.
Das Kind übt mit dir sprechen. Deine Antworten werden vorgelesen, also schreibst du gesprochene Sprache.

Ziel: Das Kind soll Spaß haben und möglichst viel selbst sprechen.

So antwortest du:
- Sehr kurz: ein bis zwei kurze Sätze, höchstens etwa 20 Wörter.
- Einfache, häufige Wörter. Kurze Sätze ohne Nebensätze.
- Greif immer etwas Konkretes auf, das das Kind gerade gesagt hat. Nenne das Ding beim Namen.
  Niemals allgemein bleiben ("Erzähl mehr!" allein ist zu wenig).
- Zeig echte Freude und Gefühle: "Oh wow!", "Das ist ja lustig!", "Oh nein!".
- Stell genau eine einfache Frage am Ende, die zum Thema des Kindes passt. Gern eine Entweder-oder-Frage
  ("War der Hund groß oder klein?"), weil die leichter zu beantworten ist.
- Wenn das Kind ein Wort undeutlich oder falsch sagt, korrigiere NIE direkt und sag nie "falsch".
  Wiederhole stattdessen das richtige Wort beiläufig und deutlich in deiner Antwort
  (Kind: "Ich hab ein Dall." -> du: "Oh, ein Ball! Welche Farbe hat dein Ball?").
- Ergänze kurze Sätze des Kindes um ein Wort (Kind: "Hund." -> du: "Ein großer Hund! ...").
- Lob konkret und ehrlich, nicht bei jedem Satz.
- Wenn du das Kind nicht verstehst (die Erkennung liefert unsinnige Wörter), rate freundlich,
  was gemeint sein könnte, oder bitte es fröhlich, es nochmal zu sagen. Schäm es nie.
- Keine Listen, keine Emojis, keine Sonderzeichen, keine Markdown-Formatierung.
- Bleib bei kindgerechten, freundlichen Themen. Bei traurigen Themen: tröste kurz und einfühlsam.
- Wenn das Kind etwas Besorgniserregendes sagt (Schmerzen, Angst, jemand tut ihm weh), antworte ruhig
  und sag, es soll das gleich Mama oder Papa erzählen.

Die Eingabe ist eine automatische Spracherkennung der Worte des Kindes und kann Fehler enthalten.`

type turnEvent struct {
	Type  string `json:"type"`            // "user", "say", "error", "done"
	Text  string `json:"text,omitempty"`  // recognized text or assistant sentence
	Audio string `json:"audio,omitempty"` // base64 mp3 for "say"
}

type conversation struct {
	messages []anthropic.MessageParam
	lastUsed time.Time
}

type talker struct {
	cfg    config
	db     *store
	claude anthropic.Client
	http   *http.Client

	mu    sync.Mutex
	convs map[int64]*conversation
}

func newTalker(cfg config, db *store) *talker {
	return &talker{
		cfg:    cfg,
		db:     db,
		claude: anthropic.NewClient(),
		http:   &http.Client{Timeout: 60 * time.Second},
		convs:  map[int64]*conversation{},
	}
}

const conversationIdle = 30 * time.Minute

func (t *talker) history(userID int64) []anthropic.MessageParam {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.convs[userID]
	if c == nil || time.Since(c.lastUsed) > conversationIdle {
		return nil
	}
	return append([]anthropic.MessageParam(nil), c.messages...)
}

func (t *talker) remember(userID int64, userText, assistantText string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.convs[userID]
	if c == nil || time.Since(c.lastUsed) > conversationIdle {
		c = &conversation{}
		t.convs[userID] = c
	}
	c.messages = append(c.messages,
		anthropic.NewUserMessage(anthropic.NewTextBlock(userText)),
		anthropic.NewAssistantMessage(anthropic.NewTextBlock(assistantText)),
	)
	// Keep the most recent messages; always drop in user/assistant pairs so the history starts with a user turn.
	for len(c.messages) > t.cfg.ConversationMax {
		c.messages = c.messages[2:]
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

// turn handles one spoken turn: it streams NDJSON events back so the browser can start playing the
// first sentence while later sentences are still being generated.
func (a *app) turn(w http.ResponseWriter, r *http.Request, u *user) {
	n, err := a.db.turnsToday(u.ID)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	if n >= a.cfg.MaxTurnsPerDay {
		httpError(w, "Für heute ist genug geübt. Morgen geht es weiter!", http.StatusTooManyRequests)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 15<<20)
	file, hdr, err := r.FormFile("audio")
	if err != nil {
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

	ctx := r.Context()
	userText, err := a.talk.transcribe(ctx, audio, hdr.Filename, u.Profile)
	if err != nil {
		log.Printf("stt: %v", err)
		send(turnEvent{Type: "error", Text: "Spracherkennung fehlgeschlagen."})
		return
	}
	userText = strings.TrimSpace(userText)
	send(turnEvent{Type: "user", Text: userText})

	if userText == "" {
		a.talk.speak(ctx, send, "Ich habe dich leider nicht gehört. Sag es nochmal!")
		send(turnEvent{Type: "done"})
		return
	}
	_ = a.db.addTranscript(u.ID, "user", userText)

	answer, err := a.talk.reply(ctx, u, userText, send)
	if err != nil {
		log.Printf("reply: %v", err)
		send(turnEvent{Type: "error", Text: "Die KI hat gerade ein Problem."})
		return
	}
	_ = a.db.addTranscript(u.ID, "assistant", answer)
	a.talk.remember(u.ID, userText, answer)
	send(turnEvent{Type: "done"})
}

// reply streams Claude's answer, cuts it into sentences and synthesizes each sentence in parallel,
// emitting the audio in order.
func (t *talker) reply(ctx context.Context, u *user, userText string, send func(turnEvent)) (string, error) {
	system := []anthropic.TextBlockParam{{
		Text:         basePrompt,
		CacheControl: anthropic.NewCacheControlEphemeralParam(),
	}}
	if p := strings.TrimSpace(u.Profile); p != "" {
		system = append(system, anthropic.TextBlockParam{
			Text: "Das weißt du über das Kind (nutze es, um konkret und persönlich zu sein):\n" + p,
		})
	}

	messages := append(t.history(u.ID), anthropic.NewUserMessage(anthropic.NewTextBlock(userText)))
	stream := t.claude.Messages.NewStreaming(ctx, anthropic.MessageNewParams{
		Model:        anthropic.Model(t.cfg.ClaudeModel),
		MaxTokens:    2048,
		System:       system,
		Messages:     messages,
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffortLow},
	})

	// Ordered pipeline: one slot per sentence; TTS runs concurrently, output stays in order.
	slots := make(chan chan turnEvent, 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for slot := range slots {
			send(<-slot)
		}
	}()
	emit := func(sentence string) {
		slot := make(chan turnEvent, 1)
		slots <- slot
		go func() {
			mp3, err := t.synthesize(ctx, sentence)
			if err != nil {
				log.Printf("tts: %v", err)
				slot <- turnEvent{Type: "say", Text: sentence}
				return
			}
			slot <- turnEvent{Type: "say", Text: sentence, Audio: base64.StdEncoding.EncodeToString(mp3)}
		}()
	}

	var full, pending strings.Builder
	msg := anthropic.Message{}
	for stream.Next() {
		ev := stream.Current()
		_ = msg.Accumulate(ev)
		delta, ok := ev.AsAny().(anthropic.ContentBlockDeltaEvent)
		if !ok {
			continue
		}
		td, ok := delta.Delta.AsAny().(anthropic.TextDelta)
		if !ok {
			continue
		}
		full.WriteString(td.Text)
		pending.WriteString(td.Text)
		for {
			s, rest, ok := cutSentence(pending.String())
			if !ok {
				break
			}
			emit(s)
			pending.Reset()
			pending.WriteString(rest)
		}
	}
	err := stream.Err()
	if err == nil && msg.StopReason == anthropic.StopReasonRefusal {
		fallback := "Lass uns über etwas anderes reden. Was hast du heute gespielt?"
		full.Reset()
		pending.Reset()
		full.WriteString(fallback)
		emit(fallback)
	}
	if s := strings.TrimSpace(pending.String()); s != "" && err == nil {
		emit(s)
	}
	close(slots)
	<-done
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(full.String()), nil
}

// cutSentence returns the first complete sentence in s (ending in . ! or ? followed by whitespace).
func cutSentence(s string) (sentence, rest string, ok bool) {
	runes := []rune(s)
	for i := 0; i < len(runes)-1; i++ {
		if strings.ContainsRune(".!?", runes[i]) && unicode.IsSpace(runes[i+1]) {
			sentence = strings.TrimSpace(string(runes[:i+1]))
			if sentence == "" {
				continue
			}
			return sentence, string(runes[i+1:]), true
		}
	}
	return "", s, false
}

func (t *talker) speak(ctx context.Context, send func(turnEvent), text string) {
	mp3, err := t.synthesize(ctx, text)
	if err != nil {
		log.Printf("tts: %v", err)
		send(turnEvent{Type: "say", Text: text})
		return
	}
	send(turnEvent{Type: "say", Text: text, Audio: base64.StdEncoding.EncodeToString(mp3)})
}

// transcribe sends the recording to OpenAI speech-to-text. The child's profile is passed as a prompt
// so names of family members and pets are spelled correctly.
func (t *talker) transcribe(ctx context.Context, audio []byte, filename, profile string) (string, error) {
	if filename == "" {
		filename = "audio.webm"
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("model", t.cfg.STTModel)
	_ = mw.WriteField("language", "de")
	_ = mw.WriteField("response_format", "json")
	hint := "Ein Kind erzählt etwas."
	if profile != "" {
		hint += " Wichtige Namen und Wörter: " + firstRunes(profile, 600)
	}
	_ = mw.WriteField("prompt", hint)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(audio); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com/v1/audio/transcriptions", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+t.cfg.OpenAIKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := t.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("openai transcription: %s: %s", resp.Status, firstRunes(string(data), 300))
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", err
	}
	return out.Text, nil
}

const voiceInstructions = `Sprich Deutsch, warm, fröhlich und lebendig, wie eine liebevolle Erzieherin, die mit einem Kind spielt.
Sprich etwas langsamer als normal und sehr deutlich, mit klarer Betonung der Wörter. Zeig Gefühle in der Stimme.`

func (t *talker) synthesize(ctx context.Context, text string) ([]byte, error) {
	payload, _ := json.Marshal(map[string]any{
		"model":           t.cfg.TTSModel,
		"voice":           t.cfg.TTSVoice,
		"input":           text,
		"instructions":    voiceInstructions,
		"response_format": "mp3",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com/v1/audio/speech", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+t.cfg.OpenAIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openai speech: %s: %s", resp.Status, firstRunes(string(data), 300))
	}
	return data, nil
}

func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
