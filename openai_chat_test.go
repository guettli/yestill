package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAIChatStreams(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("auth: %q", r.Header.Get("Authorization"))
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		for _, part := range []string{"Oh, ", "ein Ball!"} {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", part)
		}
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":7,\"prompt_tokens_details\":{\"cached_tokens\":60}}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	c := &openAIChat{key: "k", model: "m", effort: "low", http: srv.Client(), url: srv.URL}
	use := &usage{}
	var streamed strings.Builder
	full, refused, err := c.Chat(withUsage(t.Context(), use), chatRequest{
		System: []string{"stabil", "Kind"}, History: []chatTurn{{User: "Hallo", Assistant: "Hallo!"}}, User: "Dall",
	}, func(s string) { streamed.WriteString(s) })
	if err != nil || refused || full != "Oh, ein Ball!" || streamed.String() != full {
		t.Fatalf("full=%q refused=%v err=%v", full, refused, err)
	}
	msgs := got["messages"].([]any)
	if len(msgs) != 4 || got["reasoning_effort"] != "low" || got["stream"] != true ||
		msgs[0].(map[string]any)["content"] != "stabil\n\nKind" || msgs[3].(map[string]any)["content"] != "Dall" {
		t.Fatalf("request: %v", got)
	}
	if use.InputTokens != 40 || use.CacheRead != 60 || use.OutputTokens != 7 {
		t.Fatalf("usage: %+v", use)
	}
}

func TestOpenAISummarize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), `"json_schema"`) {
			t.Errorf("no schema: %s", b)
		}
		content, _ := json.Marshal(`{"memories":["Ball"],"parent_note":"Gut.","new_words":["Ball"]}`)
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%s}}],"usage":{"prompt_tokens":5,"completion_tokens":5}}`, content)
	}))
	defer srv.Close()
	c := &openAIChat{key: "k", model: "m", http: srv.Client(), url: srv.URL}
	s, err := c.Summarize(withUsage(t.Context(), &usage{}), "sys", "Kind: Ball")
	if err != nil || s.ParentNote != "Gut." || len(s.Memories) != 1 {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestOpenAIChatError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"code":"model_not_found"}}`, http.StatusNotFound)
	}))
	defer srv.Close()
	c := &openAIChat{key: "k", model: "m", http: srv.Client(), url: srv.URL}
	_, _, err := c.Chat(t.Context(), chatRequest{User: "x"}, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "404") || !strings.Contains(selftestHint(err, "chat"), "CHAT_MODEL") {
		t.Fatalf("err: %v", err)
	}
}

func TestOpenAIChatStreamFailures(t *testing.T) {
	for name, body := range map[string]string{
		"error mid-stream": "data: {\"choices\":[{\"delta\":{\"content\":\"Oh\"}}]}\n\ndata: {\"error\":{\"message\":\"boom\"}}\n\n",
		"no [DONE]":        "data: {\"choices\":[{\"delta\":{\"content\":\"Oh\"}}]}\n\n",
		"length, empty":    "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n",
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		c := &openAIChat{key: "k", model: "m", http: srv.Client(), url: srv.URL}
		if full, _, err := c.Chat(withUsage(t.Context(), &usage{}), chatRequest{User: "x"}, func(string) {}); err == nil {
			t.Errorf("%s: no error, got %q", name, full)
		}
		srv.Close()
	}
	// No space after "data:", content filter = refused.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data:{\"choices\":[{\"delta\":{\"content\":\"Hm.\"},\"finish_reason\":\"content_filter\"}]}\n\ndata:[DONE]\n\n")
	}))
	defer srv.Close()
	c := &openAIChat{key: "k", model: "m", http: srv.Client(), url: srv.URL}
	use := &usage{}
	full, refused, err := c.Chat(withUsage(t.Context(), use), chatRequest{User: "xxxxxxxx"}, func(string) {})
	if err != nil || full != "Hm." || !refused || use.InputTokens == 0 {
		t.Fatalf("full=%q refused=%v err=%v usage=%+v", full, refused, err, use)
	}
}
