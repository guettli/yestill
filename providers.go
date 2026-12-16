package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The three AI building blocks are interfaces so the app can run fully offline with fakes
// (FAKE_AI=1) for development and end-to-end tests.

type transcriber interface {
	Transcribe(ctx context.Context, audio []byte, filename string, loc *locale, hint string) (string, error)
}

type synthesizer interface {
	// Synthesize speaks text in the style described by voice and returns audio bytes and their MIME type.
	Synthesize(ctx context.Context, text, voice string) ([]byte, string, error)
}

type chatTurn struct {
	User      string
	Assistant string
	ID        string // client turn id, to recognise a resent turn
	Unclear   bool   // the answer said it did not understand (not sent to the model)
	Image     *image // the photo of the day with this turn: the model keeps seeing it
}

type chatRequest struct {
	System  []string // first block is stable (cached), later blocks vary per child
	History []chatTurn
	User    string
	Image   *image // shown to the model with User (the photo of the day)
}

type image struct {
	Mime string
	Data []byte
}

type chatter interface {
	// Chat streams the answer via onText and returns the full text. refused reports a safety refusal.
	Chat(ctx context.Context, req chatRequest, onText func(string)) (full string, refused bool, err error)
}

// ---- OpenAI speech-to-text and text-to-speech

type openAIAudio struct {
	key      string
	sttModel string
	ttsModel string
	voice    string
	http     *http.Client
}

func (o *openAIAudio) Transcribe(ctx context.Context, audio []byte, filename string, loc *locale, hint string) (string, error) {
	usageFrom(ctx).addSTT()
	if filename == "" {
		filename = "audio.webm"
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("model", o.sttModel)
	_ = mw.WriteField("language", loc.STTLanguage)
	_ = mw.WriteField("response_format", "json")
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
	req.Header.Set("Authorization", "Bearer "+o.key)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	data, err := o.do(req)
	if err != nil {
		return "", fmt.Errorf("openai transcription: %w", err)
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", err
	}
	return out.Text, nil
}

func (o *openAIAudio) Synthesize(ctx context.Context, text, voice string) ([]byte, string, error) {
	usageFrom(ctx).addTTS(utf8.RuneCountInString(text))
	payload, _ := json.Marshal(map[string]any{
		"model":           o.ttsModel,
		"voice":           o.voice,
		"input":           text,
		"instructions":    voice,
		"response_format": "mp3",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com/v1/audio/speech", bytes.NewReader(payload))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+o.key)
	req.Header.Set("Content-Type", "application/json")
	data, err := o.do(req)
	if err != nil {
		return nil, "", fmt.Errorf("openai speech: %w", err)
	}
	return data, "audio/mpeg", nil
}

func (o *openAIAudio) do(req *http.Request) ([]byte, error) {
	resp, err := o.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", resp.Status, firstRunes(string(data), 300))
	}
	return data, nil
}

// ---- unconfiguredAI is used when API keys are missing.

type unconfiguredAI struct{}

var errNotConfigured = errors.New("AI API keys are not configured")

// errSummaryImpossible means retrying the same summary will not help.
var errSummaryImpossible = errors.New("summary impossible")

func (unconfiguredAI) Transcribe(context.Context, []byte, string, *locale, string) (string, error) {
	return "", errNotConfigured
}

func (unconfiguredAI) Synthesize(context.Context, string, string) ([]byte, string, error) {
	return nil, "", errNotConfigured
}

func (unconfiguredAI) Chat(context.Context, chatRequest, func(string)) (string, bool, error) {
	return "", false, errNotConfigured
}

// ---- Fakes for development and tests (FAKE_AI=1)

type fakeAI struct {
	mu          sync.Mutex
	transcripts []string
	n           int
}

func newFakeAI() *fakeAI {
	return &fakeAI{transcripts: []string{
		"Ich hab einen Dall.",
		"Der Hund heißt Bello.",
		"Ich war im Schwimmbad.",
	}}
}

func (f *fakeAI) Transcribe(ctx context.Context, audio []byte, filename string, loc *locale, hint string) (string, error) {
	usageFrom(ctx).addSTT()
	if len(audio) == 0 {
		return "", nil
	}
	if strings.HasPrefix(filename, "selftest") {
		return "Hallo, ich bin dein Sprechfreund.", nil // the self-test hears its own voice
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.transcripts[f.n%len(f.transcripts)]
	f.n++
	return t, nil
}

func (f *fakeAI) Chat(ctx context.Context, req chatRequest, onText func(string)) (string, bool, error) {
	if strings.Contains(req.User, "Tschüss sagen") {
		answer := "[[🐶|Hund]] Tschüss, Till! Heute hatten wir den Hund. Bis bald!"
		onText(answer)
		return answer, false, nil
	}
	if strings.HasPrefix(req.User, "[Das Kind hat auf das Bild") {
		answer := "[[🐶|Hund]] Ja, Hunde! Ein Hund macht wau."
		onText(answer)
		return answer, false, nil
	}
	if strings.HasPrefix(req.User, "[") {
		answer := "[[👋|Hallo]] Hallo! Magst du Hunde oder Katzen? [[wahl:🐶|Hunde;🐱|Katzen]]"
		onText(answer)
		return answer, false, nil
	}
	words := strings.Fields(strings.Trim(req.User, ".!? "))
	last := "das"
	if len(words) > 0 {
		last = words[len(words)-1]
	}
	answer := fmt.Sprintf("[[⚽|Ball]] Oh, %s! Das ist toll. Erzählst du mir mehr?", last)
	for _, w := range strings.SplitAfter(answer, " ") {
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
		onText(w)
	}
	return answer, false, nil
}

func (f *fakeAI) Synthesize(ctx context.Context, text, voice string) ([]byte, string, error) {
	usageFrom(ctx).addTTS(utf8.RuneCountInString(text))
	return beepWAV(150 * time.Millisecond), "audio/wav", nil
}

// beepWAV returns a short, quiet sine tone as 16-bit mono WAV.
func beepWAV(d time.Duration) []byte {
	const rate = 16000
	n := int(d.Seconds() * rate)
	var buf bytes.Buffer
	w := func(v any) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	buf.WriteString("RIFF")
	w(uint32(36 + n*2))
	buf.WriteString("WAVEfmt ")
	w(uint32(16))
	w(uint16(1))
	w(uint16(1))
	w(uint32(rate))
	w(uint32(rate * 2))
	w(uint16(2))
	w(uint16(16))
	buf.WriteString("data")
	w(uint32(n * 2))
	for i := 0; i < n; i++ {
		w(int16(3000 * math.Sin(2*math.Pi*440*float64(i)/rate)))
	}
	return buf.Bytes()
}

func (f *fakeAI) Summarize(ctx context.Context, system, transcript string) (summary, error) {
	return summary{
		Memories:   []string{"Hat von einem Ball erzählt."},
		ParentNote: "Ihr Kind hat vom Ball erzählt. Fragen Sie heute nach seinem Lieblingsspiel.",
		NewWords:   []string{"Ball", "Hund"},
	}, nil
}
