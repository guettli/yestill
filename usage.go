package main

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// usage collects what one turn (or one summary) cost and how long its steps took. It travels in
// the request context so the providers can add to it without changing their interfaces.
type usage struct {
	mu           sync.Mutex
	InputTokens  int64
	CacheRead    int64
	CacheWrite   int64
	OutputTokens int64
	TTSChars     int64
	STTCalls     int64
}

type usageKey struct{}

func withUsage(ctx context.Context, u *usage) context.Context {
	return context.WithValue(ctx, usageKey{}, u)
}

func usageFrom(ctx context.Context) *usage {
	u, _ := ctx.Value(usageKey{}).(*usage)
	return u
}

func (u *usage) addTokens(in, cacheRead, cacheWrite, out int64) {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.InputTokens += in
	u.CacheRead += cacheRead
	u.CacheWrite += cacheWrite
	u.OutputTokens += out
}

func (u *usage) addTTS(chars int) {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.TTSChars += int64(chars)
}

func (u *usage) addSTT() {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.STTCalls++
}

// timings of one turn, stored with the AI's transcript line.
// Upload time is not included: the clock starts when the request has been read.
type timings struct {
	STT        time.Duration // speech-to-text
	FirstToken time.Duration // the model alone: from its request to its first text
	FirstAudio time.Duration // from the start of the turn to the first spoken sentence (cumulative)
}

type usageDay struct {
	Day          string `json:"day"`
	Turns        int64  `json:"turns"`
	InputTokens  int64  `json:"inputTokens"`
	CacheRead    int64  `json:"cacheRead"`
	CacheWrite   int64  `json:"cacheWrite"`
	OutputTokens int64  `json:"outputTokens"`
	TTSChars     int64  `json:"ttsChars"`
	STTCalls     int64  `json:"sttCalls"`
}

// addUsage adds a turn's (turn=1) or a summary's (turn=0) usage to the child's day.
func (s *store) addUsage(userID int64, day string, turn int, u *usage) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO usage_daily(user_id, day, turns, input_tokens, cache_read, cache_write, output_tokens, tts_chars, stt_calls)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, day) DO UPDATE SET
			turns = turns + excluded.turns,
			input_tokens = input_tokens + excluded.input_tokens,
			cache_read = cache_read + excluded.cache_read,
			cache_write = cache_write + excluded.cache_write,
			output_tokens = output_tokens + excluded.output_tokens,
			tts_chars = tts_chars + excluded.tts_chars,
			stt_calls = stt_calls + excluded.stt_calls`,
		userID, day, turn, u.InputTokens, u.CacheRead, u.CacheWrite, u.OutputTokens, u.TTSChars, u.STTCalls)
	return err
}

func (s *store) usageDays(userID int64, days int) ([]usageDay, error) {
	rows, err := s.db.Query(`SELECT day, turns, input_tokens, cache_read, cache_write, output_tokens, tts_chars, stt_calls
		FROM usage_daily WHERE user_id = ? ORDER BY day DESC LIMIT ?`, userID, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []usageDay{}
	for rows.Next() {
		var d usageDay
		if err := rows.Scan(&d.Day, &d.Turns, &d.InputTokens, &d.CacheRead, &d.CacheWrite, &d.OutputTokens, &d.TTSChars, &d.STTCalls); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (a *app) adminUsage(w http.ResponseWriter, r *http.Request, _ *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	days, err := a.db.usageDays(id, 14)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"model": a.cfg.ChatModel, "prices": modelPrices[a.cfg.ChatModel], "days": days})
}

// modelPrices are list prices in USD per million tokens, for the rough estimate in admin.
// Unknown models get no estimate (only token counts); check OpenAI's price list before adding.
var modelPrices = map[string]map[string]float64{}

// sttToday is how many speech recognitions the child used today (talk and games, also the
// ones that heard nothing or failed: each is billed).
func (s *store) sttToday(userID int64) (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COALESCE(SUM(stt_calls), 0) FROM usage_daily WHERE user_id = ? AND day = ?`, userID, dayKey(time.Now())).Scan(&n)
	return n, err
}

// sttAllowed reports whether the child may still use speech recognition today. It guards the
// key against a stuck microphone or noise: such turns end without a transcript row, so the
// turn limit does not see them.
func (a *app) sttAllowed(userID int64) bool {
	n, err := a.db.sttToday(userID)
	if err != nil {
		log.Printf("stt today: %v", err)
		return true
	}
	return n < int64(a.cfg.MaxSTTPerDay)
}
