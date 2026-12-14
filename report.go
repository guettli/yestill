package main

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The report gives parents and the speech therapist a picture of the last days: how much the
// child said, how long its utterances were, which target words it said itself, what the AI did
// not understand, and real examples. Everything is "laut Spracherkennung" (word counts, not
// morphemes) and meant as a conversation starter, not a test.

type dayReport struct {
	Day         string   `json:"day"` // YYYY-MM-DD in the app's time zone
	Spoken      int      `json:"spoken"`
	Tapped      int      `json:"tapped"`
	Unclear     int      `json:"unclear"`
	MedianWords float64  `json:"medianWords"`
	Longest     []string `json:"longest"`    // up to 5, longest first
	TargetHits  []string `json:"targetHits"` // target words the child said itself
	Unclears    []string `json:"unclears"`   // what was not understood
	LatencyP50  float64  `json:"latencyP50"` // seconds to the first audio
	LatencyP90  float64  `json:"latencyP90"`
	ParentNotes []string `json:"parentNotes"`
}

type reportLine struct {
	ts      time.Time
	role    string
	text    string
	latency int64
	unclear bool
}

func (s *store) linesSince(userID int64, since time.Time) ([]reportLine, error) {
	rows, err := s.db.Query(`SELECT ts, role, text, latency_ms, unclear FROM transcript
		WHERE user_id = ? AND ts >= ? ORDER BY id`, userID, since.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []reportLine
	for rows.Next() {
		var l reportLine
		var ts string
		if err := rows.Scan(&ts, &l.role, &l.text, &l.latency, &l.unclear); err != nil {
			return nil, err
		}
		l.ts, _ = time.Parse(time.RFC3339, ts)
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *store) summariesSince(userID int64, since time.Time) ([]summaryRow, error) {
	rows, err := s.db.Query(`SELECT ts, parent_note, new_words, turns, longest FROM summaries
		WHERE user_id = ? AND turns > 0 AND ts >= ? ORDER BY id`, userID, since.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []summaryRow
	for rows.Next() {
		var r summaryRow
		if err := rows.Scan(&r.TS, &r.ParentNote, &r.NewWords, &r.Turns, &r.Longest); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// buildReport groups the transcript by day, newest day first.
func buildReport(lines []reportLine, sums []summaryRow, targetWords string) []dayReport {
	targets := targetList(targetWords)
	byDay := map[string]*dayReport{}
	words := map[string][]int{}
	lat := map[string][]float64{}
	get := func(t time.Time) *dayReport {
		k := dayKey(t)
		if byDay[k] == nil {
			byDay[k] = &dayReport{Day: k}
		}
		return byDay[k]
	}
	for _, l := range lines {
		d := get(l.ts)
		switch l.role {
		case "tap":
			d.Tapped++
		case "assistant":
			if l.latency > 0 {
				lat[d.Day] = append(lat[d.Day], float64(l.latency)/1000)
			}
		case "user":
			if l.unclear {
				d.Unclear++
				d.Unclears = append(d.Unclears, l.text)
				continue
			}
			d.Spoken++
			words[d.Day] = append(words[d.Day], len(strings.Fields(l.text)))
			d.Longest = append(d.Longest, l.text)
			for _, t := range targets {
				if saysWord(l.text, t) && !contains(d.TargetHits, t) {
					d.TargetHits = append(d.TargetHits, t)
				}
			}
		}
	}
	for _, s := range sums {
		ts, _ := time.Parse(time.RFC3339, s.TS)
		d := get(ts)
		d.ParentNotes = append(d.ParentNotes, s.ParentNote)
	}
	var out []dayReport
	for k, d := range byDay {
		d.MedianWords = median(words[k])
		d.LatencyP50 = percentile(lat[k], 50)
		d.LatencyP90 = percentile(lat[k], 90)
		sort.SliceStable(d.Longest, func(i, j int) bool {
			return len(strings.Fields(d.Longest[i])) > len(strings.Fields(d.Longest[j]))
		})
		if len(d.Longest) > 5 {
			d.Longest = d.Longest[:5]
		}
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day > out[j].Day })
	return out
}

func targetList(s string) []string {
	var out []string
	for _, w := range strings.Split(s, "\n") {
		if w = strings.TrimSpace(w); w != "" {
			out = append(out, w)
		}
	}
	return out
}

// saysWord reports whether the utterance contains the target word or phrase: case-insensitive,
// every word of the target must begin a word of the utterance (so "Ball" also matches "Balls").
func saysWord(utterance, target string) bool {
	u := strings.Fields(strings.ToLower(utterance))
	for _, tw := range strings.Fields(strings.ToLower(target)) {
		found := false
		for _, w := range u {
			if strings.HasPrefix(strings.Trim(w, ".,!?;:\"'„“"), tw) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func median(xs []int) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]int(nil), xs...)
	sort.Ints(s)
	m := len(s) / 2
	if len(s)%2 == 1 {
		return float64(s[m])
	}
	return float64(s[m-1]+s[m]) / 2
}

func percentile(xs []float64, p int) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	i := (len(s)*p + 99) / 100
	if i < 1 {
		i = 1
	}
	return s[i-1]
}

func (a *app) adminReport(w http.ResponseWriter, r *http.Request, _ *user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, "bad id", http.StatusBadRequest)
		return
	}
	kid, err := a.db.userByID(id)
	if err != nil {
		httpError(w, "no such user", http.StatusNotFound)
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 90 {
		days = 7
	}
	since := noonDaysAgo(time.Now(), days-1)
	y, m, d := since.Date()
	since = time.Date(y, m, d, 0, 0, 0, 0, appLocation)
	lines, err := a.db.linesSince(id, since)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	sums, err := a.db.summariesSince(id, since)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	rep := buildReport(lines, sums, kid.TargetWords)
	if r.URL.Query().Get("format") != "csv" {
		writeJSON(w, map[string]any{"name": kid.Name, "targetWords": targetList(kid.TargetWords), "days": rep})
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="sprechfreund-%s.csv"`, dayKey(time.Now())))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Tag", "Gesprochen", "Getippt", "Nicht verstanden", "Median Wörter", "Zielwörter selbst gesagt", "Längste Äußerungen", "Elternnotiz"})
	for _, d := range rep {
		_ = cw.Write([]string{d.Day, strconv.Itoa(d.Spoken), strconv.Itoa(d.Tapped), strconv.Itoa(d.Unclear),
			strconv.FormatFloat(d.MedianWords, 'f', 1, 64), csvSafe(strings.Join(d.TargetHits, ", ")),
			csvSafe(strings.Join(d.Longest, " | ")), csvSafe(strings.Join(d.ParentNotes, " | "))})
	}
	cw.Flush()
}

// csvSafe keeps spreadsheet programs from treating transcript text as a formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
