package main

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"time"
)

// More games: counting, opposites and short stories (listening comprehension).

var numberWords = []string{"null", "eins", "zwei", "drei", "vier", "fünf", "sechs", "sieben", "acht", "neun", "zehn"}

var countThings = []noun{
	{"Apfel", "🍎", "der"}, {"Stern", "⭐", "der"}, {"Ente", "🦆", "die"}, {"Ball", "⚽", "der"},
	{"Blume", "🌸", "die"}, {"Auto", "🚗", "das"},
}

// plural forms for the counting sentences.
var plurals = map[string]string{
	"Apfel": "Äpfel", "Stern": "Sterne", "Ente": "Enten", "Ball": "Bälle", "Blume": "Blumen", "Auto": "Autos",
}

type opposite struct {
	Word, Emoji, Other, OtherEmoji, Thing string // e.g. groß 🐘 / klein 🐭
}

var opposites = []opposite{
	{"groß", "🐘", "klein", "🐭", "Tier"},
	{"heiß", "🔥", "kalt", "🧊", "Ding"},
	{"voll", "🍷", "leer", "🥛", "Glas"},
	{"Tag", "☀️", "Nacht", "🌙", ""},
	{"lachen", "😄", "weinen", "😢", ""},
	{"schnell", "🚀", "langsam", "🐌", ""},
	{"oben", "⬆️", "unten", "⬇️", ""},
	{"nass", "💧", "trocken", "🌵", ""},
}

// story: two short sentences, then a question about one detail.
type story struct {
	ID       string
	Text     string
	Question string
	Answer   string
	Choices  map[string]string // word -> emoji
	Said     string
}

var stories = []story{
	{"ball", "Tim hat einen roten Ball. Er spielt im Garten.", "Welche Farbe hat der Ball?", "rot",
		map[string]string{"rot": "🔴", "blau": "🔵", "gelb": "🟡"}, "Der Ball ist rot."},
	{"katze", "Die Katze schläft. Sie liegt auf dem Sofa.", "Was macht die Katze?", "schlafen",
		map[string]string{"schlafen": "😴", "essen": "🍽️", "rennen": "🏃"}, "Die Katze schläft."},
	{"oma", "Lea besucht Oma. Oma backt einen Kuchen.", "Was backt Oma?", "Kuchen",
		map[string]string{"Kuchen": "🍰", "Pizza": "🍕", "Brot": "🍞"}, "Oma backt einen Kuchen."},
	{"regen", "Es regnet. Max nimmt einen Schirm.", "Was nimmt Max?", "Schirm",
		map[string]string{"Schirm": "☂️", "Ball": "⚽", "Buch": "📖"}, "Max nimmt einen Schirm."},
	{"hund", "Der Hund ist hungrig. Er bekommt einen Knochen.", "Was bekommt der Hund?", "Knochen",
		map[string]string{"Knochen": "🦴", "Eis": "🍦", "Apfel": "🍎"}, "Der Hund bekommt einen Knochen."},
	{"bus", "Mama und Till fahren mit dem Bus. Der Bus ist gelb.", "Womit fahren sie?", "Bus",
		map[string]string{"Bus": "🚌", "Fahrrad": "🚲", "Zug": "🚆"}, "Sie fahren mit dem Bus."},
	{"eis", "Es ist heiß. Lena isst ein Eis.", "Was isst Lena?", "Eis",
		map[string]string{"Eis": "🍦", "Suppe": "🍲", "Banane": "🍌"}, "Lena isst ein Eis."},
	{"vogel", "Ein Vogel sitzt auf dem Baum. Er singt ein Lied.", "Wo sitzt der Vogel?", "Baum",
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
				thing := countThings[0]
				for _, t := range countThings {
					if t.Word == word {
						thing = t
					}
				}
				cs := []gameChoice{{ID: numberWords[n], Label: fmt.Sprintf("%d", n)}}
				for _, d := range []int{n - 1, n + 1, n + 2} {
					if d >= 1 && d <= 10 && len(cs) < 3 {
						cs = append(cs, gameChoice{ID: numberWords[d], Label: fmt.Sprintf("%d", d)})
					}
				}
				name := plurals[thing.Word]
				said := fmt.Sprintf("Das sind %s %s.", numberWords[n], name)
				if n == 1 {
					said = "Das ist " + map[string]string{"der": "ein", "die": "eine", "das": "ein"}[thing.Article] + " " + thing.Word + "."
				}
				return gameTask{Prompt: "Wie viele " + name + " sind das?", Big: strings.Repeat(thing.Emoji, n),
					Choices: shuffled(cs), answer: numberWords[n], said: said}
			},
		},
		&gameSkill{
			ID: "gegenteil", Emoji: "↔️", Label: "Gegenteile", Levels: 1,
			items: func(level int) []string {
				var out []string
				for _, o := range opposites {
					out = append(out, o.Word, o.Other)
				}
				return out
			},
			make: func(level int, item string, now time.Time) gameTask {
				var o opposite
				for _, x := range opposites {
					if x.Word == item || x.Other == item {
						o = x
					}
				}
				want, other, wantEmoji, otherEmoji := o.Word, o.Other, o.Emoji, o.OtherEmoji
				if item == o.Other {
					want, other, wantEmoji, otherEmoji = o.Other, o.Word, o.OtherEmoji, o.Emoji
				}
				cs := []gameChoice{{ID: want, Label: want, Emoji: wantEmoji}, {ID: other, Label: other, Emoji: otherEmoji}}
				return gameTask{Prompt: "Was ist das Gegenteil von " + other + "?", Choices: shuffled(cs), answer: want,
					said: "Das Gegenteil von " + other + " ist " + want + "."}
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
				// map order is random already; shuffle for clarity
				rand.Shuffle(len(cs), func(i, j int) { cs[i], cs[j] = cs[j], cs[i] })
				return gameTask{Prompt: s.Text + " " + s.Question, Choices: cs, answer: s.Answer, said: s.Said}
			},
		},
	)
}
