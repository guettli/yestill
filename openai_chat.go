package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ---- OpenAI chat (Chat Completions over raw HTTP, like the speech calls): the conversation and
// the day summaries. One API key for everything.

type openAIChat struct {
	key    string
	model  string
	effort string // reasoning effort ("low"); empty leaves the model's default
	http   *http.Client
	url    string // https://api.openai.com/v1/chat/completions (tests point it elsewhere)
}

func newOpenAIChat(cfg config) *openAIChat {
	return &openAIChat{key: cfg.OpenAIKey, model: cfg.ChatModel, effort: cfg.ReasoningEffort,
		http: &http.Client{}, url: "https://api.openai.com/v1/chat/completions"}
}

type oaMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"` // text, or parts with an image
}

type oaUsage struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	PromptTokensDetails struct {
		CachedTokens int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func (u *oaUsage) record(ctx context.Context) {
	if u == nil {
		return
	}
	cached := u.PromptTokensDetails.CachedTokens
	usageFrom(ctx).addTokens(u.PromptTokens-cached, cached, 0, u.CompletionTokens)
}

func (c *openAIChat) body(system []string, history []chatTurn, user string, img *image, extra map[string]any) map[string]any {
	// One system message; the stable part first so OpenAI's automatic prompt caching can reuse it.
	msgs := []oaMessage{{Role: "system", Content: strings.Join(system, "\n\n")}}
	for _, t := range history {
		msgs = append(msgs, userMessage(t.User, t.Image), oaMessage{"assistant", t.Assistant})
	}
	msgs = append(msgs, userMessage(user, img))
	b := map[string]any{"model": c.model, "messages": msgs}
	if c.effort != "" {
		b["reasoning_effort"] = c.effort
	}
	for k, v := range extra {
		b[k] = v
	}
	return b
}

func (c *openAIChat) post(ctx context.Context, body map[string]any) (*http.Response, error) {
	payload, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, fmt.Errorf("openai chat: %s: %s", resp.Status, firstRunes(string(data), 300))
	}
	return resp, nil
}

// Chat streams the answer (server-sent events) and returns the full text.
func (c *openAIChat) Chat(ctx context.Context, req chatRequest, onText func(string)) (string, bool, error) {
	resp, err := c.post(ctx, c.body(req.System, req.History, req.User, req.Image, map[string]any{
		"stream":                true,
		"stream_options":        map[string]any{"include_usage": true},
		"max_completion_tokens": 2048, // answers are short; reasoning tokens count too. reply() caps the spoken part
	}))
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	var full strings.Builder
	refused, done, finish := false, false, ""
	var usage *oaUsage
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line, ok := strings.CutPrefix(sc.Text(), "data:")
		if !ok {
			continue
		}
		line = strings.TrimPrefix(line, " ")
		if line == "[DONE]" {
			done = true
			break
		}
		var ev struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
					Refusal string `json:"refusal"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *oaUsage `json:"usage"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev.Error != nil {
			c.estimate(ctx, req, full.String())
			return "", false, fmt.Errorf("openai chat stream: %s", ev.Error.Message)
		}
		if ev.Usage != nil {
			usage = ev.Usage
		}
		for _, ch := range ev.Choices {
			if ch.FinishReason != "" {
				finish = ch.FinishReason
			}
			if ch.Delta.Refusal != "" || ch.FinishReason == "content_filter" {
				refused = true
			}
			if ch.Delta.Content != "" {
				full.WriteString(ch.Delta.Content)
				onText(ch.Delta.Content)
			}
		}
	}
	if usage != nil {
		usage.record(ctx)
	} else {
		c.estimate(ctx, req, full.String()) // stopped early (capped answer): no usage chunk
	}
	if err := sc.Err(); err != nil {
		return "", false, err
	}
	if !done {
		return "", false, fmt.Errorf("openai chat stream: %w", io.ErrUnexpectedEOF)
	}
	if finish == "length" && full.Len() == 0 {
		return "", false, fmt.Errorf("openai chat: token limit reached before any answer (reasoning too long?)")
	}
	return full.String(), refused, nil
}

// estimate records rough token counts (about four characters per token) when OpenAI sent none.
func (c *openAIChat) estimate(ctx context.Context, req chatRequest, out string) {
	n := len(strings.Join(req.System, "")) + len(req.User)
	if req.Image != nil {
		n += 85 * 4 // a low-detail image is about 85 tokens
	}
	for _, t := range req.History {
		n += len(t.User) + len(t.Assistant)
	}
	usageFrom(ctx).addTokens(int64(n/4), 0, 0, int64(len(out)/4))
}

// Summarize asks for a JSON summary (structured output with a strict schema).
func (c *openAIChat) Summarize(ctx context.Context, system, transcript string) (summary, error) {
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
	resp, err := c.post(ctx, c.body([]string{system}, nil, transcript, nil, map[string]any{
		"max_completion_tokens": 8192,
		"response_format": map[string]any{"type": "json_schema", "json_schema": map[string]any{
			"name": "summary", "strict": true, "schema": schema}},
	}))
	if err != nil {
		return summary{}, err
	}
	defer resp.Body.Close()
	var out struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
				Refusal string `json:"refusal"`
			} `json:"message"`
		} `json:"choices"`
		Usage *oaUsage `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return summary{}, err
	}
	out.Usage.record(ctx)
	if len(out.Choices) == 0 {
		return summary{}, fmt.Errorf("%w: no choice", errSummaryImpossible)
	}
	ch := out.Choices[0]
	if ch.Message.Refusal != "" || ch.FinishReason == "length" || ch.FinishReason == "content_filter" {
		return summary{}, fmt.Errorf("%w: finish %s %s", errSummaryImpossible, ch.FinishReason, firstRunes(ch.Message.Refusal, 100))
	}
	var s summary
	if err := json.Unmarshal([]byte(ch.Message.Content), &s); err != nil {
		return summary{}, fmt.Errorf("%w: json: %v", errSummaryImpossible, err)
	}
	return s, nil
}

// userMessage is plain text, or text with a photo ("low" detail: a small, cheap version is enough
// to talk about it, about 85 tokens).
func userMessage(text string, img *image) oaMessage {
	if img == nil {
		return oaMessage{"user", text}
	}
	url := "data:" + img.Mime + ";base64," + base64.StdEncoding.EncodeToString(img.Data)
	return oaMessage{"user", []map[string]any{
		{"type": "text", "text": text},
		{"type": "image_url", "image_url": map[string]any{"url": url, "detail": "low"}},
	}}
}
