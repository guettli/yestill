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

	"github.com/anthropics/anthropic-sdk-go/v2"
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
}

type chatRequest struct {
	System  []string // first block is stable (cached), later blocks vary per child
	History []chatTurn
	User    string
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

// ---- Claude

type claudeChat struct {
	client anthropic.Client
	model  string
}

func (c *claudeChat) Chat(ctx context.Context, req chatRequest, onText func(string)) (string, bool, error) {
	var system []anthropic.TextBlockParam
	for i, s := range req.System {
		b := anthropic.TextBlockParam{Text: s}
		if i == 0 {
			b.CacheControl = anthropic.NewCacheControlEphemeralParam()
		}
		system = append(system, b)
	}
	var messages []anthropic.MessageParam
	for _, t := range req.History {
		messages = append(messages,
			anthropic.NewUserMessage(anthropic.NewTextBlock(t.User)),
			anthropic.NewAssistantMessage(anthropic.NewTextBlock(t.Assistant)),
		)
	}
	messages = append(messages, anthropic.NewUserMessage(anthropic.NewTextBlock(req.User)))

	stream := c.client.Messages.NewStreaming(ctx, anthropic.MessageNewParams{
		// Cache the growing conversation too (the system prompt has its own breakpoint).
		CacheControl: anthropic.NewCacheControlEphemeralParam(),
		Model:        anthropic.Model(c.model),
		MaxTokens:    1024, // answers are short; the spoken part is capped in reply() as well
		System:       system,
		Messages:     messages,
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffortLow},
	})
	var full strings.Builder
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
		onText(td.Text)
	}
	// For an interrupted stream the output count is a lower bound (the final delta never came).
	usageFrom(ctx).addTokens(msg.Usage.InputTokens, msg.Usage.CacheReadInputTokens, msg.Usage.CacheCreationInputTokens, msg.Usage.OutputTokens)
	if err := stream.Err(); err != nil {
		return "", false, err
	}
	return full.String(), msg.StopReason == anthropic.StopReasonRefusal, nil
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

// Summarize asks Claude for a JSON summary (structured output).
func (c *claudeChat) Summarize(ctx context.Context, system, transcript string) (summary, error) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"memories":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"parent_note": map[string]any{"type": "string"},
			"new_words":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
		"required":             []string{"memories", "parent_note", "new_words"},
		"additionalProperties": false,
	}
	msg, err := c.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     anthropic.Model(c.model),
		MaxTokens: 4096,
		System:    []anthropic.TextBlockParam{{Text: system}},
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(transcript))},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffortLow,
			Format: anthropic.JSONOutputFormatParam{Schema: schema},
		},
	})
	if err != nil {
		return summary{}, err
	}
	usageFrom(ctx).addTokens(msg.Usage.InputTokens, msg.Usage.CacheReadInputTokens, msg.Usage.CacheCreationInputTokens, msg.Usage.OutputTokens)
	if msg.StopReason == anthropic.StopReasonRefusal || msg.StopReason == anthropic.StopReasonMaxTokens {
		return summary{}, fmt.Errorf("%w: stop reason %s", errSummaryImpossible, msg.StopReason)
	}
	for _, b := range msg.Content {
		if t, ok := b.AsAny().(anthropic.TextBlock); ok {
			var s summary
			if err := json.Unmarshal([]byte(t.Text), &s); err != nil {
				return summary{}, fmt.Errorf("%w: json: %v", errSummaryImpossible, err)
			}
			return s, nil
		}
	}
	return summary{}, fmt.Errorf("%w: no text block", errSummaryImpossible)
}

func (f *fakeAI) Summarize(ctx context.Context, system, transcript string) (summary, error) {
	return summary{
		Memories:   []string{"Hat von einem Ball erzählt."},
		ParentNote: "Ihr Kind hat vom Ball erzählt. Fragen Sie heute nach seinem Lieblingsspiel.",
		NewWords:   []string{"Ball", "Hund"},
	}, nil
}
