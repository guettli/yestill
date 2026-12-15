package main

import (
	"strings"
	"time"
)

// Third batch: feelings, animal sounds, and "what belongs together" (categories).

type feeling struct {
	Word, Emoji, Situation string // "traurig", "😢", "Lea hat ihr Eis fallen lassen."
}

var feelings = []feeling{
	{"fröhlich", "😄", "Tim bekommt ein Geschenk."},
	{"traurig", "😢", "Lea hat ihr Eis fallen lassen."},
	{"wütend", "😠", "Max will spielen, aber er darf nicht."},
	{"müde", "😴", "Es ist spät am Abend."},
	{"erschrocken", "😨", "Plötzlich macht es ganz laut BUMM."},
	{"überrascht", "😮", "Oma steht auf einmal vor der Tür."},
}

type animalSound struct {
	Animal, Emoji, Article, Sound string
}

var animalSounds = []animalSound{
	{"Kuh", "🐄", "die", "Muh"}, {"Hund", "🐶", "der", "Wau wau"}, {"Katze", "🐱", "die", "Miau"},
	{"Ente", "🦆", "die", "Quak quak"}, {"Schaf", "🐑", "das", "Mäh"}, {"Hahn", "🐓", "der", "Kikeriki"},
	{"Schwein", "🐷", "das", "Grunz grunz"}, {"Löwe", "🦁", "der", "Roaaar"},
	{"Biene", "🐝", "die", "Summ summ"},
}

type category struct {
	ID, Question string
	Members      []noun // fit
	Others       []noun // do not fit
}

var categories = []category{
	{"essen", "Was kann man essen?",
		[]noun{{"Banane", "🍌", "die"}, {"Apfel", "🍎", "der"}, {"Brot", "🍞", "das"}, {"Käse", "🧀", "der"}},
		[]noun{{"Schuh", "👟", "der"}, {"Auto", "🚗", "das"}, {"Stuhl", "🪑", "der"}, {"Buch", "📖", "das"}}},
	{"anziehen", "Was kann man anziehen?",
		[]noun{{"Jacke", "🧥", "die"}, {"Schuh", "👟", "der"}, {"Mütze", "🧢", "die"}, {"Socke", "🧦", "die"}},
		[]noun{{"Banane", "🍌", "die"}, {"Ball", "⚽", "der"}, {"Bett", "🛏️", "das"}, {"Löffel", "🥄", "der"}}},
	{"tier", "Was ist ein Tier?",
		[]noun{{"Hund", "🐶", "der"}, {"Katze", "🐱", "die"}, {"Pferd", "🐴", "das"}, {"Fisch", "🐟", "der"}},
		[]noun{{"Haus", "🏠", "das"}, {"Apfel", "🍎", "der"}, {"Ball", "⚽", "der"}, {"Uhr", "⏰", "die"}}},
	{"fahren", "Womit kann man fahren?",
		[]noun{{"Bus", "🚌", "der"}, {"Fahrrad", "🚲", "das"}, {"Auto", "🚗", "das"}, {"Zug", "🚆", "der"}},
		[]noun{{"Baum", "🌳", "der"}, {"Kuchen", "🍰", "der"}, {"Hose", "👖", "die"}, {"Hund", "🐶", "der"}}},
}

// indefinite returns "ein Hund", "eine Katze".
func (n noun) indefinite() string {
	if n.Article == "die" {
		return "eine " + n.Word
	}
	return "ein " + n.Word
}

func init() {
	gameSkills = append(gameSkills,
		&gameSkill{
			ID: "gefuehle", Emoji: "😄", Label: "Gefühle", Levels: 2,
			items: func(level int) []string {
				var out []string
				for _, f := range feelings {
					out = append(out, f.Word)
				}
				return out
			},
			make: func(level int, item string, now time.Time) gameTask {
				f := feelings[0]
				var pool []string
				for _, x := range feelings {
					pool = append(pool, x.Word)
					if x.Word == item {
						f = x
					}
				}
				cs := []gameChoice{{ID: f.Word, Label: f.Word, Emoji: f.Emoji}}
				for _, o := range pickOthers(pool, f.Word, 2) {
					for _, x := range feelings {
						if x.Word == o {
							cs = append(cs, gameChoice{ID: x.Word, Label: x.Word, Emoji: x.Emoji})
						}
					}
				}
				if level == 1 {
					// Level 1: recognise the face.
					return gameTask{Prompt: "Zeig mir: " + f.Word + ".", Choices: cs, answer: f.Word,
						said: "Das Gesicht ist " + f.Word + "."}
				}
				// Level 2: how does someone feel in a situation?
				name := strings.Fields(f.Situation)[0]
				if name == "Es" || name == "Plötzlich" {
					name = "Ben"
				}
				return gameTask{Prompt: f.Situation + " Wie fühlt sich " + name + "?", Question: "Wie fühlt sich " + name + "?",
					Choices: cs, answer: f.Word, said: name + " ist " + f.Word + "."}
			},
		},
		&gameSkill{
			ID: "tiere", Emoji: "🐄", Label: "Tiergeräusche", Levels: 1,
			items: func(level int) []string {
				var out []string
				for _, a := range animalSounds {
					out = append(out, a.Animal)
				}
				return out
			},
			make: func(level int, item string, now time.Time) gameTask {
				a := animalSounds[0]
				var pool []string
				for _, x := range animalSounds {
					pool = append(pool, x.Animal)
					if x.Animal == item {
						a = x
					}
				}
				cs := []gameChoice{{ID: a.Animal, Label: a.Animal, Emoji: a.Emoji}}
				for _, o := range pickOthers(pool, a.Animal, 2) {
					for _, x := range animalSounds {
						if x.Animal == o {
							cs = append(cs, gameChoice{ID: x.Animal, Label: x.Animal, Emoji: x.Emoji})
						}
					}
				}
				subject := strings.ToUpper(a.Article[:1]) + a.Article[1:] + " " + a.Animal
				return gameTask{Prompt: "Wer macht " + a.Sound + "?", Choices: cs, answer: a.Animal,
					said: subject + " macht " + a.Sound + "."}
			},
		},
		&gameSkill{
			ID: "zusammen", Emoji: "🧺", Label: "Was passt?", Levels: 1,
			items: func(level int) []string {
				var out []string
				for _, c := range categories {
					for _, m := range c.Members {
						out = append(out, c.ID+":"+m.Word)
					}
				}
				return out
			},
			make: func(level int, item string, now time.Time) gameTask {
				catID, word, _ := strings.Cut(item, ":")
				c := categories[0]
				for _, x := range categories {
					if x.ID == catID {
						c = x
					}
				}
				m := c.Members[0]
				for _, x := range c.Members {
					if x.Word == word {
						m = x
					}
				}
				var pool []string
				for _, o := range c.Others {
					pool = append(pool, o.Word)
				}
				cs := []gameChoice{{ID: m.Word, Label: m.Word, Emoji: m.Emoji}}
				for _, o := range pickOthers(pool, "", 2) {
					for _, x := range c.Others {
						if x.Word == o {
							cs = append(cs, gameChoice{ID: x.Word, Label: x.Word, Emoji: x.Emoji})
						}
					}
				}
				return gameTask{Prompt: c.Question, Choices: cs, answer: m.Word, said: sentenceFor(c, m)}
			},
		},
	)
}

// sentenceFor says why the right picture fits, e.g. "Einen Apfel kann man essen."
func sentenceFor(c category, m noun) string {
	switch c.ID {
	case "essen", "anziehen":
		obj := m.indefinite()
		if m.Article == "der" {
			obj = "einen " + m.Word
		}
		return strings.ToUpper(obj[:1]) + obj[1:] + " kann man " + c.ID + "."
	case "tier":
		return strings.ToUpper(m.indefinite()[:1]) + m.indefinite()[1:] + " ist ein Tier."
	default: // fahren
		d := m.dative()
		return "Mit " + d + " kann man fahren."
	}
}
