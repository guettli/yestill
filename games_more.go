package main

import (
	"fmt"
	"strings"
	"time"
)

// More games: counting, opposites and short stories (listening comprehension).

var numberWords = []string{"null", "eins", "zwei", "drei", "vier", "fünf", "sechs", "sieben", "acht", "neun", "zehn", "elf", "zwölf"} // up to 12: also the clock

var countThings = []noun{
	{"Apfel", "🍎", "der"}, {"Marienkäfer", "🐞", "der"}, {"Ente", "🦆", "die"}, {"Ball", "⚽", "der"},
	{"Blume", "🌸", "die"}, {"Auto", "🚗", "das"},
}

// plural forms for the counting sentences.
var plurals = map[string]string{
	"Apfel": "Äpfel", "Marienkäfer": "Marienkäfer", "Ente": "Enten", "Ball": "Bälle", "Blume": "Blumen", "Auto": "Autos",
}

// dots shows a number as a quantity, so the answer can be found without reading digits.
func dots(n int) string { return strings.Repeat("●", n) }

// opposite pairs as two short sentences: the child completes the second one with the cue picture
// of both things in view ("Der Elefant ist groß. Die Maus ist …").
type opposite struct {
	A, AWord, AEmoji string // "Der Elefant", "groß", "🐘"
	B, BWord, BEmoji string // "Die Maus", "klein", "🐭"
}

var opposites = []opposite{
	{"Der Elefant", "groß", "🐘", "Die Maus", "klein", "🐭"},
	{"Das Feuer", "heiß", "🔥", "Das Eis", "kalt", "🧊"},
	{"Der Hase", "schnell", "🐇", "Die Schnecke", "langsam", "🐌"},
	{"Tim", "fröhlich", "😄", "Lea", "traurig", "😭"},
	{"Am Tag", "hell", "☀️", "In der Nacht", "dunkel", "🌙"},
	{"Das rote Buch", "offen", "📖", "Das grüne Buch", "zu", "📗"},
}

func oppositeSentence(subject, word string) string {
	if strings.HasPrefix(subject, "Am ") || strings.HasPrefix(subject, "In ") {
		return subject + " ist es " + word + "."
	}
	return subject + " ist " + word + "."
}

func oppositeStart(subject string) string {
	if strings.HasPrefix(subject, "Am ") || strings.HasPrefix(subject, "In ") {
		return subject + " ist es …"
	}
	return subject + " ist …"
}

// story: two short sentences, then a question about one detail. Pictures shows the scene without
// giving the answer away (short-term auditory memory is hard; pictures help).
type story struct {
	ID       string
	Text     string
	Pictures string
	Question string
	Answer   string
	Choices  map[string]string // word -> emoji
	Said     string
}

var stories = []story{
	{"ball", "Tim hat einen roten Ball. Er spielt im Garten.", "👦⚽🌳", "Welche Farbe hat der Ball?", "rot",
		map[string]string{"rot": "🔴", "blau": "🔵", "gelb": "🟡"}, "Der Ball ist rot."},
	{"katze", "Die Katze ist müde. Sie liegt auf dem Sofa.", "🐱🛋️", "Was macht die Katze?", "schläft",
		map[string]string{"schläft": "😴", "frisst": "🍖", "spielt": "🧶"}, "Die Katze schläft."},
	{"oma", "Lea besucht Oma. Oma backt einen Kuchen.", "👧👵", "Was backt Oma?", "Kuchen",
		map[string]string{"Kuchen": "🍰", "Pizza": "🍕", "Brot": "🍞"}, "Oma backt einen Kuchen."},
	{"regen", "Es regnet. Max nimmt einen Schirm.", "🌧️👦", "Was nimmt Max?", "Schirm",
		map[string]string{"Schirm": "☂️", "Ball": "⚽", "Buch": "📖"}, "Max nimmt einen Schirm."},
	{"hund", "Der Hund ist hungrig. Er bekommt einen Knochen.", "🐶😋", "Was bekommt der Hund?", "Knochen",
		map[string]string{"Knochen": "🦴", "Eis": "🍦", "Apfel": "🍎"}, "Der Hund bekommt einen Knochen."},
	{"bus", "Mama und Lea fahren in die Stadt. Sie fahren mit dem Bus.", "👩👧🏙️", "Womit fahren Mama und Lea?", "Bus",
		map[string]string{"Bus": "🚌", "Fahrrad": "🚲", "Zug": "🚆"}, "Mama und Lea fahren mit dem Bus."},
	{"eis", "Es ist heiß. Lena isst ein Eis.", "☀️👧", "Was isst Lena?", "Eis",
		map[string]string{"Eis": "🍦", "Suppe": "🍲", "Banane": "🍌"}, "Lena isst ein Eis."},
	{"vogel", "Ein Vogel singt ein Lied. Er sitzt auf dem Baum.", "🐦🎵", "Wo sitzt der Vogel?", "Baum",
		map[string]string{"Baum": "🌳", "Auto": "🚗", "Haus": "🏠"}, "Der Vogel sitzt auf dem Baum."},
}

func init() {
	gameSkills = append(gameSkills,
		&gameSkill{
			ID: "zaehlen", Emoji: "🔢", Label: "Zählen", Levels: 2,
			items: func(level int) []string {
				var out []string
				lo, hi := 1, 3
				if level == 2 {
					lo, hi = 4, 6
				}
				for n := lo; n <= hi; n++ {
					for _, t := range countThings {
						out = append(out, fmt.Sprintf("%d:%s", n, t.Word))
					}
				}
				return out
			},
			make: func(level int, item string, now time.Time) gameTask {
				num, word, _ := strings.Cut(item, ":")
				var n int
				fmt.Sscan(num, &n)
				n = max(1, min(n, 9))
				thing := countThings[0]
				for _, t := range countThings {
					if t.Word == word {
						thing = t
					}
				}
				// Distractors ordered by distance: with only two choices (new tasks) the far one stays,
				// which is the easier comparison.
				cs := []gameChoice{{ID: numberWords[n], Label: fmt.Sprintf("%d", n), Emoji: dots(n)}}
				for _, d := range []int{n + 2, n - 2, n + 1, n - 1} {
					if d >= 1 && d <= 9 && len(cs) < 3 {
						cs = append(cs, gameChoice{ID: numberWords[d], Label: fmt.Sprintf("%d", d), Emoji: dots(d)})
					}
				}
				name := plurals[thing.Word]
				said := fmt.Sprintf("Das sind %s %s.", numberWords[n], name)
				if n == 1 {
					said = "Das ist " + map[string]string{"der": "ein", "die": "eine", "das": "ein"}[thing.Article] + " " + thing.Word + "."
				}
				return gameTask{Prompt: "Wie viele " + name + " sind das?", Count: &gameCount{Emoji: thing.Emoji, N: n},
					Choices: cs, answer: numberWords[n], said: said}
			},
		},
		&gameSkill{
			ID: "gegenteil", Emoji: "↔️", Label: "Gegenteile", Levels: 1,
			items: func(level int) []string {
				var out []string
				for _, o := range opposites {
					out = append(out, o.AWord, o.BWord)
				}
				return out
			},
			make: func(level int, item string, now time.Time) gameTask {
				var o opposite
				for _, x := range opposites {
					if x.AWord == item || x.BWord == item {
						o = x
					}
				}
				// Complete the sentence of the asked word, after hearing the other one.
				given, givenWord, ask, askWord := o.A, o.AWord, o.B, o.BWord
				big := o.AEmoji + "   " + o.BEmoji
				if item == o.AWord {
					given, givenWord, ask, askWord = o.B, o.BWord, o.A, o.AWord
					big = o.BEmoji + "   " + o.AEmoji
				}
				cs := []gameChoice{{ID: askWord, Label: askWord}, {ID: givenWord, Label: givenWord}}
				return gameTask{Prompt: oppositeSentence(given, givenWord) + " " + oppositeStart(ask), Big: big,
					Choices: shuffled(cs), answer: askWord, said: oppositeSentence(ask, askWord)}
			},
		},
		&gameSkill{
			ID: "geschichte", Emoji: "📖", Label: "Geschichten", Levels: 1,
			items: func(level int) []string {
				var out []string
				for _, s := range stories {
					out = append(out, s.ID)
				}
				return out
			},
			make: func(level int, item string, now time.Time) gameTask {
				s := stories[0]
				for _, x := range stories {
					if x.ID == item {
						s = x
					}
				}
				var cs []gameChoice
				for w, e := range s.Choices {
					cs = append(cs, gameChoice{ID: w, Label: w, Emoji: e})
				}
				return gameTask{Prompt: s.Text + " " + s.Question, Question: s.Question, Big: s.Pictures,
					Choices: shuffled(cs), answer: s.Answer, said: s.Said}
			},
		},
	)
}
