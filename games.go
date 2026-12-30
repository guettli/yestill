package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
)

// Games: short tasks with a picture to tap (or later a word to say). Tasks are generated here,
// not by the AI, so the right answer is always certain. Every task is a "card" with a Leitner box:
// solved -> next box (seen again much later), not solved -> box 1 (seen again soon). After a miss
// the next task is one the child already knows well, so it succeeds again. Feedback is always
// positive: praise, or "Fast! Schau mal: …" with the right answer shown and spoken.

type gameChoice struct {
	ID    string     `json:"id"`
	Label string     `json:"label"`
	Emoji string     `json:"emoji,omitempty"`
	Scene *gameScene `json:"scene,omitempty"` // for "where" tasks
	Alt   []string   `json:"-"`               // other words a child may say for it ("Wauwau")
	Clock *gameClock `json:"clock,omitempty"`
}

type gameScene struct {
	Object string `json:"object"` // emoji
	Ref    string `json:"ref"`    // emoji
	Rel    string `json:"rel"`    // auf, unter, neben, in, vor, hinter
}

type gameCount struct {
	Emoji string `json:"emoji"`
	N     int    `json:"n"`
}

type gameClock struct {
	Hour   int `json:"hour"`
	Minute int `json:"minute"`
}

// gameTask is one task as the page shows it.
type gameTask struct {
	Key    string     `json:"key"`
	Skill  string     `json:"skill"`
	Level  int        `json:"level"`
	Prompt string     `json:"prompt"`          // spoken and shown
	Big    string     `json:"big,omitempty"`   // big text or emoji above the choices
	Clock  *gameClock `json:"clock,omitempty"` // clock to read
	Count  *gameCount `json:"count,omitempty"` // things to count, shown in a dice-like pattern
	// SpeakOnly tasks are answered by speaking; the choices are a help shown on request, and a
	// tapped answer counts as "helped", not as solved.
	SpeakOnly bool `json:"speakOnly,omitempty"`
	// ParentConfirm: the only button is a small "👍 Gesagt" for a parent (repeating sentences).
	ParentConfirm bool `json:"parentConfirm,omitempty"`
	// Silent tasks are shown, not spoken (see games_silent.go). Shadow: Big as a black silhouette.
	Silent bool `json:"silent,omitempty"`
	Shadow bool `json:"shadow,omitempty"`
	// Row is a pattern of pictures; the empty frame after it is what comes next (silent).
	Row []string `json:"row,omitempty"`
	// Memory cards, face down: the child finds the pairs. When all are found the page answers
	// "done", or "tried" after more mismatches than pairs allow.
	Memory []string `json:"memory,omitempty"`
	// Question is the part of a long prompt that 🔁 repeats (stories).
	Question string       `json:"question,omitempty"`
	Choices  []gameChoice `json:"choices"`
	answer   string       // id of the right choice
	said     string       // the right answer as a sentence, for feedback
	// repeat tasks are answered by saying the sentence (said), checked word by word.
	repeat bool
	tries  int // spoken tries so far (repeat tasks)
	// easyPrompt replaces Prompt for new and missed tasks ("Was kann man nicht essen?").
	easyPrompt string
	help       string // spoken help for speak-only tasks ("Ist das ein Hund oder eine Katze?")
}

type gameSkill struct {
	ID     string
	Emoji  string
	Label  string
	Levels int
	// SpeakOnly skills are answered by speaking (naming). They are never used as the easy task
	// after a miss, at most twice in a mixed round, and not at all without a microphone.
	SpeakOnly bool
	// Reading skills have written answers only (weekdays, clock). Mixed rounds start them only
	// after the child knows a few picture tasks, and never as the easy task after a miss.
	Reading bool
	// Silent skills need no sound and no microphone: nothing is spoken. Not in mixed rounds.
	Silent bool
	// requires, if set, says what a new item needs first (e.g. only categories the child already
	// knows). Data, not code: the app checks it offline too.
	requires func(level int, item string) *cardRule
	// items returns all item ids of a level (stable), make builds the task for one.
	items func(level int) []string
	make  func(level int, item string, now time.Time) gameTask
	// targetItems, if set, are more items of a level that only come for a child who practises
	// them (target words): make must handle them too.
	targetItems func(level int) []string
	// roundLength is the number of tasks in a round of this game alone (default gameSessionLength).
	roundLength int
}

// Leitner intervals per box (box 1 = not yet solved / just missed).
var boxIntervals = []time.Duration{
	0,                    // unused
	3 * time.Minute,      // box 1: later in the same session
	24 * time.Hour,       // box 2
	3 * 24 * time.Hour,   // box 3
	7 * 24 * time.Hour,   // box 4
	21 * 24 * time.Hour,  // box 5
	60 * 24 * time.Hour,  // box 6
	180 * 24 * time.Hour, // box 7
}

func nextBox(box int, correct bool) int {
	if !correct {
		return 1
	}
	if box == 0 {
		return 2 // solved at the first try: see it again tomorrow
	}
	if box+1 >= len(boxIntervals) {
		return len(boxIntervals) - 1
	}
	return box + 1
}

// ---- German word material

type noun struct {
	Word, Emoji, Article string // Article: der, die, das
}

func (n noun) accusative() string {
	if n.Article == "der" {
		return "den " + n.Word
	}
	return n.Article + " " + n.Word
}

func (n noun) dative() string {
	if n.Article == "die" {
		return "der " + n.Word
	}
	return "dem " + n.Word
}

func (n noun) nominative() string {
	return strings.ToUpper(n.Article[:1]) + n.Article[1:] + " " + n.Word
}

var listenNouns = []noun{
	{"Apfel", "🍎", "der"}, {"Banane", "🍌", "die"}, {"Hund", "🐶", "der"}, {"Katze", "🐱", "die"},
	{"Auto", "🚗", "das"}, {"Ball", "⚽", "der"}, {"Haus", "🏠", "das"}, {"Schuh", "👟", "der"},
	{"Baum", "🌳", "der"}, {"Fisch", "🐟", "der"}, {"Eis", "🍦", "das"}, {"Buch", "📖", "das"},
	{"Blume", "🌸", "die"}, {"Ente", "🦆", "die"}, {"Kuchen", "🍰", "der"}, {"Bus", "🚌", "der"},
}

var colors = []struct{ Name, Emoji string }{
	{"rot", "🔴"}, {"blau", "🔵"}, {"grün", "🟢"}, {"gelb", "🟡"}, {"lila", "🟣"}, {"orange", "🟠"},
}

var weekdays = []string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"}

var hourWords = []string{"zwölf", "eins", "zwei", "drei", "vier", "fünf", "sechs", "sieben", "acht", "neun", "zehn", "elf", "zwölf"}

// ---- helpers

// pickOthers returns n distinct entries of pool other than the excluded ones, in random order.
func pickOthers(pool []string, exclude string, n int, more ...string) []string {
	var out []string
	for _, i := range rand.Perm(len(pool)) {
		if pool[i] != exclude && !contains(more, pool[i]) && !contains(out, pool[i]) {
			out = append(out, pool[i])
		}
		if len(out) == n {
			break
		}
	}
	return out
}

func shuffled(cs []gameChoice) []gameChoice {
	rand.Shuffle(len(cs), func(i, j int) { cs[i], cs[j] = cs[j], cs[i] })
	return cs
}

// nounByWord finds a picture word (listening and naming games share them).
func nounByWord(w string) noun {
	for _, n := range namingNouns {
		if n.Word == w {
			return n
		}
	}
	return listenNouns[0]
}

// ---- skills

var gameSkills = []*gameSkill{
	{
		ID: "hoeren", Emoji: "👂", Label: "Zuhören", Levels: 2,
		items: func(level int) []string {
			var out []string
			if level == 1 {
				for _, n := range listenNouns {
					out = append(out, n.Word)
				}
				return out
			}
			for _, c := range colors {
				out = append(out, c.Name)
			}
			return out
		},
		// The child's target words with a picture: hearing them first, then saying them.
		targetItems: func(level int) []string {
			if level != 1 {
				return nil
			}
			var out []string
			for _, n := range namingNouns[len(listenNouns):] {
				out = append(out, n.Word)
			}
			return out
		},
		make: func(level int, item string, now time.Time) gameTask {
			if level == 1 {
				n := nounByWord(item)
				var pool []string
				for _, x := range listenNouns {
					pool = append(pool, x.Word)
				}
				cs := []gameChoice{{ID: n.Word, Label: n.Word, Emoji: n.Emoji}}
				// No sound-alike next to it (Kuh/Schuh, Maus/Haus): a first hearing, not a hard contrast.
				for _, o := range pickOthers(pool, n.Word, 3, soundAlikes(n.Word, pool)...) {
					x := nounByWord(o)
					cs = append(cs, gameChoice{ID: x.Word, Label: x.Word, Emoji: x.Emoji})
				}
				return gameTask{Prompt: "Zeig mir " + n.accusative() + ".", Choices: shuffled(cs), answer: n.Word,
					said: "Das ist " + n.Article + " " + n.Word + "."}
			}
			var pool []string
			for _, c := range colors {
				pool = append(pool, c.Name)
			}
			var cs []gameChoice
			for _, name := range append([]string{item}, pickOthers(pool, item, 3)...) {
				for _, c := range colors {
					if c.Name == name {
						cs = append(cs, gameChoice{ID: c.Name, Label: c.Name, Emoji: c.Emoji})
					}
				}
			}
			return gameTask{Prompt: "Zeig mir die Farbe " + strings.ToUpper(item[:1]) + item[1:] + ".", Choices: shuffled(cs), answer: item, said: "Das ist " + item + "."}
		},
	},
	{
		ID: "wochentage", Emoji: "📅", Label: "Wochentage", Levels: 3, Reading: true,
		items: func(level int) []string {
			if level == 1 {
				return []string{"heute"}
			}
			return weekdays
		},
		make: func(level int, item string, now time.Time) gameTask {
			idx := func(d string) int {
				for i, w := range weekdays {
					if w == d {
						return i
					}
				}
				return 0
			}
			var prompt, answer, said string
			switch level {
			case 1:
				answer = weekdays[now.In(appLocation).Weekday()]
				prompt = "Welcher Tag ist heute?"
				said = "Heute ist " + answer + "."
			case 2:
				answer = weekdays[(idx(item)+1)%7]
				prompt = "Heute ist " + item + ". Welcher Tag ist morgen?"
				said = "Nach " + item + " kommt " + answer + "."
			default:
				answer = weekdays[(idx(item)+6)%7]
				prompt = "Heute ist " + item + ". Welcher Tag war gestern?"
				said = "Vor " + item + " kommt " + answer + "."
			}
			cs := []gameChoice{{ID: answer, Label: answer}}
			for _, o := range pickOthers(weekdays, answer, 3, item) { // never the given day itself
				cs = append(cs, gameChoice{ID: o, Label: o})
			}
			return gameTask{Prompt: prompt, Big: "📅", Choices: shuffled(dedupeChoices(cs)), answer: answer, said: said}
		},
	},
	{
		ID: "uhr", Emoji: "🕐", Label: "Uhr", Levels: 3, Reading: true,
		items: func(level int) []string {
			var out []string
			for h := 1; h <= 12; h++ {
				out = append(out, fmt.Sprint(h))
			}
			return out
		},
		make: func(level int, item string, now time.Time) gameTask {
			var h int
			fmt.Sscan(item, &h)
			minute := []int{0, 0, 30, 15}[level]
			label := func(h, m int) string {
				next := h%12 + 1
				switch m {
				case 30:
					return "halb " + hourWords[next]
				case 15:
					return "Viertel nach " + hourWords[h]
				case 45:
					return "Viertel vor " + hourWords[next]
				}
				if h == 1 {
					return "ein Uhr"
				}
				return hourWords[h] + " Uhr"
			}
			// The southern German quarters: "viertel drei" is 2:15, "dreiviertel drei" is 2:45.
			alt := func(h, m int) []string {
				next := hourWords[h%12+1]
				switch m {
				case 15:
					return []string{"viertel " + next}
				case 45:
					return []string{"dreiviertel " + next}
				}
				return nil
			}
			answer := label(h, minute)
			cs := []gameChoice{{ID: answer, Label: answer, Alt: alt(h, minute)}}
			switch level {
			case 2:
				// "halb drei" when the clock shows 2:30 is the classic mistake
				if wrong := "halb " + hourWords[h]; wrong != answer {
					cs = append(cs, gameChoice{ID: wrong, Label: wrong})
				}
			case 3:
				// also "the other quarter" of the same hour, a typical confusion
				cs = append(cs, gameChoice{ID: label(h, 45), Label: label(h, 45), Alt: alt(h, 45)})
			}
			// Then other hours, up to four, none twice ("halb drei" is also 2:30's own label).
			for _, o := range rand.Perm(12) {
				oh := o + 1
				if len(cs) == 4 {
					break
				}
				if l := label(oh, minute); oh != h && !slices.ContainsFunc(cs, func(c gameChoice) bool { return c.ID == l }) {
					cs = append(cs, gameChoice{ID: l, Label: l, Alt: alt(oh, minute)})
				}
			}
			return gameTask{Prompt: "Wie spät ist es?", Clock: &gameClock{Hour: h, Minute: minute},
				Choices: shuffled(dedupeChoices(cs)), answer: answer, said: "Es ist " + answer + "."}
		},
	},
	{
		ID: "wo", Emoji: "📍", Label: "Wo ist …?", Levels: 3,
		items: func(level int) []string {
			var rels []string
			// The order children usually learn them in.
			switch level {
			case 1:
				rels = []string{"in", "auf"}
			case 2:
				rels = []string{"unter", "neben"}
			default:
				rels = []string{"vor", "hinter"}
			}
			var out []string
			for _, r := range rels {
				for _, o := range whereObjects {
					out = append(out, r+":"+o.Word)
				}
			}
			return out
		},
		make: func(level int, item string, now time.Time) gameTask {
			rel, objWord, _ := strings.Cut(item, ":")
			obj := whereObject(objWord)
			ref := whereRef(rel)
			sentence := obj.nominative() + " ist " + rel + " " + ref.dative() + "."
			if rel == "in" {
				sentence = obj.nominative() + " ist in " + ref.dative() + "."
			}
			// Four scenes: the right one and three other relations with the same reference object.
			pool := wherePools[ref.Word]
			var cs []gameChoice
			for _, r := range append([]string{rel}, pickOthers(pool, rel, 3)...) {
				cs = append(cs, gameChoice{ID: r, Label: r, Alt: whereAlts[r], Scene: &gameScene{Object: obj.Emoji, Ref: ref.Emoji, Rel: r}})
			}
			return gameTask{Prompt: "Zeig mir: " + sentence, Choices: shuffled(dedupeChoices(cs)), answer: rel, said: sentence}
		},
	},
}

// wherePools are the relations drawn with each reference object: the distractors use the same
// reference object, so only the relation differs.
var wherePools = map[string][]string{
	"Kiste": {"in", "auf", "neben", "unter"},
	"Stuhl": {"auf", "unter", "neben", "hinter"},
	"Baum":  {"vor", "hinter", "neben", "auf"},
}

// whereAlts are what children say instead of the preposition: "Die Katze ist drin.", "unterm
// Stuhl". Not "oben"/"unten" (also said with another preposition: "unten neben dem Stuhl") and
// not "rein" (often a misheard "nein").
var whereAlts = map[string][]string{
	"in":     {"drin", "drinnen", "im"},
	"auf":    {"drauf", "darauf", "aufm"},
	"unter":  {"drunter", "darunter", "unterm"},
	"neben":  {"daneben"},
	"vor":    {"davor", "vorne", "vorm"},
	"hinter": {"dahinter", "hinten", "hinterm"},
}

var whereObjects = []noun{{"Katze", "🐱", "die"}, {"Ball", "⚽", "der"}, {"Ente", "🦆", "die"}, {"Hund", "🐶", "der"}}

func whereObject(w string) noun {
	for _, n := range whereObjects {
		if n.Word == w {
			return n
		}
	}
	return whereObjects[0]
}

// whereRef is the reference object that makes a relation easy to show.
func whereRef(rel string) noun {
	switch rel {
	case "in", "auf":
		return noun{"Kiste", "📦", "die"}
	case "vor", "hinter":
		return noun{"Baum", "🌳", "der"}
	}
	return noun{"Stuhl", "🪑", "der"}
}

// cardRule: a new item is offered only when one of the child's cards starting with KeyPrefix has
// reached MinBox.
type cardRule struct {
	KeyPrefix string `json:"keyPrefix"`
	MinBox    int    `json:"minBox"`
}

func (r *cardRule) met(cards []gameCard) bool {
	if r == nil {
		return true
	}
	for _, c := range cards {
		if c.Box >= r.MinBox && strings.HasPrefix(c.Key, r.KeyPrefix) {
			return true
		}
	}
	return false
}

func dedupeChoices(cs []gameChoice) []gameChoice {
	var out []gameChoice
	seen := map[string]bool{}
	for _, c := range cs {
		if !seen[c.ID] {
			seen[c.ID] = true
			out = append(out, c)
		}
	}
	return out
}

func skillByID(id string) *gameSkill {
	for _, s := range gameSkills {
		if s.ID == id {
			return s
		}
	}
	return nil
}

func cardKey(skill string, level int, item string) string {
	return fmt.Sprintf("%s:%d:%s", skill, level, item)
}

func parseCardKey(key string) (skill string, level int, item string, ok bool) {
	parts := strings.SplitN(key, ":", 3)
	if len(parts) != 3 {
		return "", 0, "", false
	}
	if _, err := fmt.Sscan(parts[1], &level); err != nil {
		return "", 0, "", false
	}
	return parts[0], level, parts[2], skillByID(parts[0]) != nil
}

func buildTask(key string, now time.Time) (gameTask, bool) {
	skill, level, item, ok := parseCardKey(key)
	if !ok {
		return gameTask{}, false
	}
	t := skillByID(skill).make(level, item, now)
	t.Key, t.Skill, t.Level = key, skill, level
	return t, true
}
