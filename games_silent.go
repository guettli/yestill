package main

import (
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
