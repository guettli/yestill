package main

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The report gives parents and the speech therapist a picture of the last days: how much the
// child said, how much of it the AI understood, how long its utterances were, which target words
// it said (spontaneously or right after hearing them), and real examples. Everything comes from
// automatic speech recognition, which tends to smooth a child's speech into adult language, so it
// is a conversation starter, not a test.

type dayReport struct {
	Day           string   `json:"day"`  // YYYY-MM-DD in the app's time zone
	Said          int      `json:"said"` // spoken utterances, understood or not
	Understood    int      `json:"understood"`
	Tapped        int      `json:"tapped"` // picture answers tapped instead of spoken
	MedianWords   float64  `json:"medianWords"`
	MedianN       int      `json:"medianN"`     // utterances behind the median
	Longest       []string `json:"longest"`     // up to 5 distinct, longest first
	Spontaneous   []string `json:"spontaneous"` // target words said without just hearing them
	Repeated      []string `json:"repeated"`    // target words said right after hearing them
	Unclears      []string `json:"unclears"`    // what was not understood
	LatencyP50    float64  `json:"latencyP50"`  // seconds to the first audio
	LatencyP90    float64  `json:"latencyP90"`
	AISummaries   []string `json:"aiSummaries"` // written by the AI for the parents
	ParentNote    string   `json:"parentNote"`  // "Heute erlebt", written by the parents
	WordsFromChat []string `json:"wordsFromChat"`
	GameAnswers   int      `json:"gameAnswers"` // game tasks answered (tapped or spoken)
	GameRight     int      `json:"gameRight"`   // of those: right without help
	// Of those: said and recognised as right (a spoken answer is only logged once it is right;
	// tries that were not understood are not counted). Taps without a microphone and a parent's
	// "👍 Gesagt" are not in here.
	GameSpoken int      `json:"gameSpoken"`
	GameHeard  []string `json:"gameHeard"` // up to 8 examples: answer and what was heard
	// Target words in "Was ist das?": said and recognised (right, without help), or not said that
	// day (only tapped, solved with help, or a wrong answer).
	GameTargetSaid    []string `json:"gameTargetSaid"`
	GameTargetNotSaid []string `json:"gameTargetNotSaid"`
	// Answers in games without sound (🔇): only tapped, so not in the numbers above.
	GameSilent int `json:"gameSilent"`
}

type gameLogLine struct {
	ts      time.Time
	key     string
	choice  string
	correct bool
}

func (s *store) gameLogSince(userID int64, since time.Time) ([]gameLogLine, error) {
	rows, err := s.db.Query(`SELECT ts, key, choice, correct FROM game_log WHERE user_id = ? AND ts >= ? ORDER BY ts, id`,
		userID, since.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []gameLogLine
	for rows.Next() {
		var l gameLogLine
		var ts string
		if err := rows.Scan(&ts, &l.key, &l.choice, &l.correct); err != nil {
			return nil, err
		}
		l.ts, _ = time.Parse(time.RFC3339, ts)
		out = append(out, l)
	}
	return out, rows.Err()
}

// spokenGameAnswer reads a game log choice as written by answerTask: "💡 " marks help,
// "🎤 answer („heard“)" a spoken answer. For repeating, the answer is "ok".
func spokenGameAnswer(choice string) (answer, heard string, helped, spoken bool) {
	choice, helped = strings.CutPrefix(choice, "💡 ")
	choice, spoken = strings.CutPrefix(choice, "🎤 ")
	if !spoken {
		return choice, "", helped, false
	}
	answer, rest, _ := strings.Cut(choice, " („")
	heard = strings.TrimSuffix(rest, "“)")
	return answer, heard, helped, heard != ""
}

type reportLine struct {
	ts      time.Time
	role    string
	text    string
	latency int64
	unclear bool
}

const maxChildWords = 12 // longer "utterances" are likely an adult talking or a recognition error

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

// buildReport returns one entry per calendar day from first to last (newest first), also for
// days without practice.
func buildReport(lines []reportLine, games []gameLogLine, sums []summaryRow, notes map[string]string, targetWords string, first, last time.Time) []dayReport {
	targets := targetList(targetWords)
	targetKeys := targetNamingKeys(targetWords)
	byDay := map[string]*dayReport{}
	for d := noonDaysAgo(last, 0); !d.Before(noonDaysAgo(first, 0)); d = d.AddDate(0, 0, -1) {
		k := dayKey(d)
		byDay[k] = &dayReport{Day: k, ParentNote: notes[k], Longest: []string{}, Spontaneous: []string{},
			Repeated: []string{}, Unclears: []string{}, AISummaries: []string{}, WordsFromChat: []string{}, GameHeard: []string{},
			GameTargetSaid: []string{}, GameTargetNotSaid: []string{}}
	}
	words := map[string][]int{}
	lat := map[string][]float64{}
	heard := "" // what the child heard just before: the AI's answer, or a tapped word spoken as a cue
	for _, l := range lines {
		d := byDay[dayKey(l.ts)]
		if d == nil {
			continue
		}
		switch l.role {
		case "assistant":
			heard = l.text
			if l.latency > 0 {
				lat[d.Day] = append(lat[d.Day], float64(l.latency)/1000)
			}
		case "tap":
			if validTap(l.text) { // picture answers; topic cards and goodbye start with an emoji
				d.Tapped++
				heard = l.text
			}
		case "user":
			d.Said++
			if l.unclear {
				d.Unclears = append(d.Unclears, l.text)
				continue
			}
			d.Understood++
			n := len(strings.Fields(l.text))
			if n == 0 || n > maxChildWords {
				continue
			}
			words[d.Day] = append(words[d.Day], n)
			if !contains(d.Longest, l.text) {
				d.Longest = append(d.Longest, l.text)
			}
			for _, t := range targets {
				if !saysWord(l.text, t) {
					continue
				}
				if saysWord(heard, t) {
					if !contains(d.Repeated, t) {
						d.Repeated = append(d.Repeated, t)
					}
					continue
				}
				if !contains(d.Spontaneous, t) {
					d.Spontaneous = append(d.Spontaneous, t)
				}
			}
		}
	}
	for _, g := range games {
		d := byDay[dayKey(g.ts)]
		if d == nil {
			continue
		}
		if s, _, _, _ := parseCardKey(g.key); skillByID(s) != nil && skillByID(s).Silent {
			d.GameSilent++
			continue
		}
		d.GameAnswers++
		answer, heard, helped, spoken := spokenGameAnswer(g.choice)
		if g.correct && !helped {
			d.GameRight++
		}
		if targetKeys[g.key] {
			word := g.key[strings.LastIndex(g.key, ":")+1:]
			switch {
			case spoken && g.correct && !helped:
				if !contains(d.GameTargetSaid, word) {
					d.GameTargetSaid = append(d.GameTargetSaid, word)
				}
			case !contains(d.GameTargetNotSaid, word):
				d.GameTargetNotSaid = append(d.GameTargetNotSaid, word)
			}
		}
		if !spoken {
			continue
		}
		d.GameSpoken++
		ex := "„" + heard + "“"
		if answer != "ok" && !strings.EqualFold(strings.Trim(heard, " .,!?"), answer) {
			ex = answer + ": " + ex // the answer, then what the recognition heard
		}
		if len(d.GameHeard) < 8 && !contains(d.GameHeard, ex) {
			d.GameHeard = append(d.GameHeard, ex)
		}
	}
	for _, s := range sums {
		ts, _ := time.Parse(time.RFC3339, s.TS)
		d := byDay[dayKey(ts)]
		if d == nil {
			continue
		}
		d.AISummaries = append(d.AISummaries, s.ParentNote)
		for _, w := range strings.Split(s.NewWords, ",") {
			if w = strings.TrimSpace(w); w != "" && !contains(d.WordsFromChat, w) {
				d.WordsFromChat = append(d.WordsFromChat, w)
			}
		}
	}
	out := []dayReport{}
	for k, d := range byDay {
		var notSaid []string // said at least once that day: not in both lists
		for _, w := range d.GameTargetNotSaid {
			if !contains(d.GameTargetSaid, w) {
				notSaid = append(notSaid, w)
			}
		}
		d.GameTargetNotSaid = append([]string{}, notSaid...)
		d.MedianN = len(words[k])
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
	out := []string{}
	for _, w := range strings.Split(s, "\n") {
		if w = strings.TrimSpace(w); w != "" {
			out = append(out, w)
		}
	}
	return out
}

// germanEndings are inflection endings allowed after a target word ("Ball" -> "Bälle", "Balls").
var germanEndings = []string{"", "e", "en", "er", "es", "n", "s", "ern"}

// foldWord lowercases and folds umlauts and ß, so "Bälle" can match "Ball".
func foldWord(w string) string {
	w = strings.ToLower(strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }))
	w = strings.NewReplacer("ä", "a", "ö", "o", "ü", "u", "ß", "ss").Replace(w)
	// Runs of the same letter count once ("Muuuh" = "Muh"), on both sides of a comparison.
	// Digits stay as they are.
	var b strings.Builder
	var last rune
	for i, r := range w {
		if i > 0 && r == last && unicode.IsLetter(r) { // not digits: "11" is not "1"
			continue
		}
		b.WriteRune(r)
		last = r
	}
	return b.String()
}

// saysWord reports whether the utterance contains the target word or phrase as whole words,
// allowing German inflection endings; the words of a phrase must be adjacent and in order.
func saysWord(utterance, target string) bool {
	u := strings.Fields(utterance)
	t := strings.Fields(target)
	if len(t) == 0 || len(u) < len(t) {
		return false
	}
	for start := 0; start+len(t) <= len(u); start++ {
		ok := true
		for i, tw := range t {
			if !wordMatches(foldWord(u[start+i]), foldWord(tw)) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func wordMatches(w, t string) bool {
	if t == "" {
		return false
	}
	for _, e := range germanEndings {
		if w == t+e {
			return true
		}
	}
	return false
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
	now := time.Now()
	first := noonDaysAgo(now, days-1)
	y, m, d := first.Date()
	since := time.Date(y, m, d, 0, 0, 0, 0, appLocation)
	lines, err := a.db.linesSince(id, since)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	games, err := a.db.gameLogSince(id, since)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	sums, err := a.db.summariesSince(id, since)
	if err != nil {
		httpError(w, "internal error", http.StatusInternalServerError)
		return
	}
	notes := map[string]string{}
	for i := 0; i < days; i++ {
		k := dayKey(noonDaysAgo(now, i))
		if n, err := a.db.dayNote(id, k); err == nil && n != "" {
			notes[k] = n
		}
	}
	rep := buildReport(lines, games, sums, notes, kid.TargetWords, first, now)
	if r.URL.Query().Get("format") != "csv" {
		writeJSON(w, map[string]any{"name": kid.Name, "targetWords": targetList(kid.TargetWords), "days": rep})
		return
	}
	// For German Excel: UTF-8 byte order mark, semicolons, decimal comma.
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="sprechfreund-%s.csv"`, dayKey(now)))
	_, _ = w.Write([]byte("\xEF\xBB\xBF"))
	cw := csv.NewWriter(w)
	cw.Comma = ';'
	_ = cw.Write([]string{"Tag", "Gesagt", "Verstanden", "Getippt", "Typische Länge (Wörter)", "Anzahl dafür",
		"Zielwörter spontan", "Zielwörter nachgesprochen", "Längste Äußerungen (wie erkannt)", "Nicht verstanden",
		"Notiz der Eltern", "Zusammenfassung der KI", "Spiele: Antworten", "Spiele: richtig ohne Hilfe", "Spiele: richtig gesagt",
		"Spiele: Beispiele (wie erkannt)", "Was ist das?: Zielwörter gesagt", "Was ist das?: Zielwörter noch nicht gesagt (getippt, mit Hilfe oder falsch)", "Spiele ohne Ton: Antworten"})
	for _, d := range rep {
		_ = cw.Write([]string{d.Day, strconv.Itoa(d.Said), strconv.Itoa(d.Understood), strconv.Itoa(d.Tapped),
			strings.Replace(strconv.FormatFloat(d.MedianWords, 'f', 1, 64), ".", ",", 1), strconv.Itoa(d.MedianN),
			csvSafe(strings.Join(d.Spontaneous, ", ")), csvSafe(strings.Join(d.Repeated, ", ")),
			csvSafe(strings.Join(d.Longest, " | ")), csvSafe(strings.Join(d.Unclears, " | ")),
			csvSafe(d.ParentNote), csvSafe(strings.Join(d.AISummaries, " | ")),
			strconv.Itoa(d.GameAnswers), strconv.Itoa(d.GameRight), strconv.Itoa(d.GameSpoken),
			csvSafe(strings.Join(d.GameHeard, " | ")),
			csvSafe(strings.Join(d.GameTargetSaid, ", ")), csvSafe(strings.Join(d.GameTargetNotSaid, ", ")), strconv.Itoa(d.GameSilent)})
	}
	cw.Flush()
}

// csvSafe keeps spreadsheet programs from treating transcript text as a formula.
func csvSafe(s string) string {
	t := strings.TrimLeft(s, " \t")
	if t != "" && strings.ContainsRune("=+-@\t\r＝＋－＠", []rune(t)[0]) {
		return "'" + s
	}
	return s
}
