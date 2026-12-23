package main

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"time"
)

// Silent games work without sound and without a microphone (a bus, a waiting room, a muted
// tablet): nothing is spoken, the task is clear from the pictures. A big picture and an empty
// frame next to it; the child taps the picture that belongs in the frame. The first task of each
// game in a round shows the answer glowing (a demo; it counts as "with help").

// shadowNouns have outlines that differ on every platform's emoji (not round fruit blobs).
var shadowNouns = []noun{
	{"Banane", "🍌", "die"}, {"Elefant", "🐘", "der"}, {"Giraffe", "🦒", "die"}, {"Fahrrad", "🚲", "das"},
	{"Schere", "✂️", "die"}, {"Schlüssel", "🔑", "der"}, {"Fisch", "🐟", "der"}, {"Ente", "🦆", "die"},
	{"Baum", "🌳", "der"}, {"Schuh", "👟", "der"}, {"Regenschirm", "☂️", "der"}, {"Schnecke", "🐌", "die"},
	{"Flugzeug", "✈️", "das"}, {"Gitarre", "🎸", "die"}, {"Schmetterling", "🦋", "der"}, {"Hase", "🐇", "der"},
}

// colorThings are things of one clear color (the same on every platform).
var colorThings = map[string][]noun{
	"rot":    {{"Apfel", "🍎", "der"}, {"Erdbeere", "🍓", "die"}, {"Feuerwehrauto", "🚒", "das"}},
	"gelb":   {{"Banane", "🍌", "die"}, {"Sonnenblume", "🌻", "die"}, {"Zitrone", "🍋", "die"}},
	"grün":   {{"Gurke", "🥒", "die"}, {"Frosch", "🐸", "der"}, {"Kleeblatt", "🍀", "das"}},
	"blau":   {{"Wal", "🐳", "der"}, {"Tropfen", "💧", "der"}, {"Jeans", "👖", "die"}},
	"orange": {{"Orange", "🍊", "die"}, {"Karotte", "🥕", "die"}, {"Kürbis", "🎃", "der"}},
	"lila":   {{"Aubergine", "🍆", "die"}, {"Herz", "💜", "das"}},
}

// colorLevels: the four clear colors first; orange and lila (close to rot and blau) later.
var colorLevels = [][]string{{"rot", "gelb", "grün", "blau"}, {"rot", "gelb", "grün", "blau", "orange", "lila"}}

// confusable colors are never offered together.
var confusable = map[string][]string{"rot": {"orange"}, "orange": {"rot", "gelb"}, "gelb": {"orange"}, "blau": {"lila"}, "lila": {"blau"}}

func colorEmoji(name string) string {
	for _, c := range colors {
		if c.Name == name {
			return c.Emoji
		}
	}
	return ""
}

// silentChoices returns the answer and n-1 other nouns of pool, as pictures.
func silentChoices(pool []noun, answer noun, n int) []gameChoice {
	var words []string
	for _, x := range pool {
		words = append(words, x.Word)
	}
	cs := []gameChoice{{ID: answer.Word, Label: answer.Word, Emoji: answer.Emoji}}
	for _, w := range pickOthers(words, answer.Word, n-1) {
		x := nounIn(pool, w)
		cs = append(cs, gameChoice{ID: x.Word, Label: x.Word, Emoji: x.Emoji})
	}
	return cs
}

func words(ns []noun) []string {
	var out []string
	for _, n := range ns {
		out = append(out, n.Word)
	}
	return out
}

func init() {
	gameSkills = append(gameSkills,
		&gameSkill{
			ID: "gleich", Emoji: "🔍", Label: "Gleiches finden", Levels: 2, Silent: true,
			items: func(level int) []string { return words(namingNouns) },
			make: func(level int, item string, now time.Time) gameTask {
				n := nounIn(namingNouns, item)
				cs := silentChoices(namingNouns, n, level+2) // 3, then 4 pictures
				return gameTask{Prompt: "Finde das gleiche Bild.", Big: n.Emoji, Silent: true, Choices: cs,
					minChoices: len(cs), answer: n.Word, said: "Das ist " + n.indefinite() + "."}
			},
		},
		&gameSkill{
			ID: "schatten", Emoji: "👤", Label: "Schatten", Levels: 2, Silent: true,
			items: func(level int) []string { return words(shadowNouns) },
			make: func(level int, item string, now time.Time) gameTask {
				n := nounIn(shadowNouns, item)
				cs := silentChoices(shadowNouns, n, level+2)
				return gameTask{Prompt: "Wessen Schatten ist das?", Big: n.Emoji, Shadow: true, Silent: true, Choices: cs,
					minChoices: len(cs), answer: n.Word, said: "Das ist der Schatten " + genitiveOf(n) + "."}
			},
		},
		&gameSkill{
			ID: "muster", Emoji: "🔁", Label: "Muster", Levels: 2, Silent: true,
			items: func(level int) []string { return patternPairs() },
			make:  func(level int, item string, now time.Time) gameTask { return patternTask(level, item) },
		},
		&gameSkill{
			ID: "memory", Emoji: "🃏", Label: "Paare finden", Levels: 3, Silent: true, roundLength: 3,
			items: func(level int) []string { return memoryThemes },
			make:  func(level int, item string, now time.Time) gameTask { return memoryTask(level, item) },
		},
		&gameSkill{
			ID: "farbe", Emoji: "🎨", Label: "Farben finden", Levels: 2, Silent: true,
			items: func(level int) []string {
				var out []string
				for _, c := range colorLevels[level-1] {
					for _, n := range colorThings[c] {
						out = append(out, c+":"+n.Word)
					}
				}
				return out
			},
			make: func(level int, item string, now time.Time) gameTask {
				color, word, _ := strings.Cut(item, ":")
				n := nounIn(colorThings[color], word)
				var others []string
				for _, c := range colorLevels[level-1] {
					if c != color && !contains(confusable[color], c) {
						others = append(others, c)
					}
				}
				rand.Shuffle(len(others), func(i, j int) { others[i], others[j] = others[j], others[i] })
				cs := []gameChoice{{ID: n.Word, Label: n.Word, Emoji: n.Emoji}}
				for _, c := range others[:level+1] { // 3, then 4 pictures, each of another color
					x := colorThings[c][rand.IntN(len(colorThings[c]))]
					cs = append(cs, gameChoice{ID: x.Word, Label: x.Word, Emoji: x.Emoji})
				}
				the := strings.ToUpper(n.Article[:1]) + n.Article[1:] + " " + n.Word
				return gameTask{Prompt: "Was ist " + color + "?", Big: colorEmoji(color), Silent: true, Choices: cs,
					minChoices: len(cs), answer: n.Word, said: the + " ist " + color + "."}
			},
		},
	)
}

// patternThings are the pictures of "Muster": clear and different at a glance.
var patternThings = []noun{
	{"Apfel", "🍎", "der"}, {"Banane", "🍌", "die"}, {"Ball", "⚽", "der"}, {"Auto", "🚗", "das"},
	{"Stern", "⭐", "der"}, {"Herz", "❤️", "das"}, {"Hund", "🐶", "der"}, {"Katze", "🐱", "die"},
	{"Blume", "🌸", "die"}, {"Sonne", "☀️", "die"}, {"Fisch", "🐟", "der"}, {"Mond", "🌙", "der"},
}

// patternLooks are pictures of one color: the third choice never looks like the answer.
var patternLooks = map[string]string{"Apfel": "rot", "Herz": "rot", "Banane": "gelb", "Stern": "gelb", "Sonne": "gelb", "Mond": "gelb"}

// patternPairs are the items of "Muster": two pictures, "Apfel+Banane".
func patternPairs() []string {
	var out []string
	for i := 0; i+1 < len(patternThings); i += 2 {
		a, b := patternThings[i], patternThings[i+1]
		out = append(out, a.Word+"+"+b.Word, b.Word+"+"+a.Word)
	}
	return out
}

// patternTask: level 1 ABAB, level 2 AAB (no ABC: too hard for 3-4 year olds). The row shows the
// unit at least twice (4-5 pictures, then 6-7), so the next one is sometimes A, sometimes B.
func patternTask(level int, item string) gameTask {
	aw, bw, _ := strings.Cut(item, "+")
	a, b := nounIn(patternThings, aw), nounIn(patternThings, bw)
	unit := []noun{a, b}
	if level > 1 {
		unit = []noun{a, a, b}
	}
	n := 4 + rand.IntN(2)
	if level > 1 {
		n = 6 + rand.IntN(2) // "A A B A" alone would also fit A B A B
	}
	var row []string
	for i := 0; i < n; i++ {
		row = append(row, unit[i%len(unit)].Emoji)
	}
	next := unit[n%len(unit)]
	other := a
	if next == a {
		other = b
	}
	var pool []string
	for _, x := range patternThings {
		if x != a && x != b && (patternLooks[x.Word] == "" || patternLooks[x.Word] != patternLooks[a.Word] && patternLooks[x.Word] != patternLooks[b.Word]) {
			pool = append(pool, x.Word)
		}
	}
	c := nounIn(patternThings, pickOthers(pool, "", 1)[0])
	cs := []gameChoice{{ID: next.Word, Label: next.Word, Emoji: next.Emoji}, {ID: other.Word, Label: other.Word, Emoji: other.Emoji},
		{ID: c.Word, Label: c.Word, Emoji: c.Emoji}}
	return gameTask{Prompt: "Was kommt als Nächstes?", Row: row, Silent: true, Choices: cs, minChoices: len(cs),
		answer: next.Word, said: "Als Nächstes kommt " + next.indefinite() + "."}
}

// genitiveOf returns "des Elefanten", "der Giraffe" (for the parents' text only).
func genitiveOf(n noun) string {
	switch n.Article {
	case "die":
		return "der " + n.Word
	case "das":
		return "des " + n.Word + "s"
	}
	if strings.HasSuffix(n.Word, "e") || n.Word == "Elefant" {
		return "des " + strings.TrimSuffix(n.Word, "e") + "en"
	}
	return "des " + n.Word + "s"
}

// memoryThemes are the picture sets of "Paare finden" (items: one card per theme and level).
var memoryThemes = []string{"Tiere", "Essen", "Fahrzeuge", "Spielsachen"}

// memoryPictures: clearly different at a glance, 8 per theme.
var memoryPictures = map[string][]string{
	"Tiere":       {"🐶", "🐱", "🐭", "🐰", "🐻", "🦊", "🐸", "🐷"},
	"Essen":       {"🍎", "🍌", "🍓", "🍇", "🥕", "🍦", "🍰", "🍞"},
	"Fahrzeuge":   {"🚗", "🚌", "🚲", "✈️", "⛵", "🚆", "🚒", "🚜"},
	"Spielsachen": {"⚽", "🧸", "📖", "🎈", "🎁", "🎨", "🥁", "🛴"},
}

// memoryTried is the page's answer after as many mismatches as pairs or more (see answerTask).
const memoryTried = "tried"

// memoryPairs per level: 3 pairs (6 cards), 4 pairs (8), 6 pairs (12).
var memoryPairs = []int{0, 3, 4, 6}

// memoryTask lays out the pairs of a theme, shuffled. Finding them all is always a success (no
// wrong answer; a memory game is play): "done", or "tried" (helped) after many mismatches.
func memoryTask(level int, theme string) gameTask {
	pics := memoryPictures[theme]
	if pics == nil {
		pics = memoryPictures[memoryThemes[0]]
	}
	n := memoryPairs[min(max(level, 1), len(memoryPairs)-1)]
	var cards []string
	for _, i := range rand.Perm(len(pics))[:n] {
		cards = append(cards, pics[i], pics[i])
	}
	rand.Shuffle(len(cards), func(i, j int) { cards[i], cards[j] = cards[j], cards[i] })
	return gameTask{Prompt: "Finde die Paare.", Memory: cards, Silent: true,
		Choices: []gameChoice{{ID: "done", Label: "Fertig"}}, answer: "done",
		said: fmt.Sprintf("%d Paare gefunden (%s).", n, theme)}
}
