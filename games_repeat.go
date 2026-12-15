package main

import (
	"strings"
	"time"
)

// Repeating sentences ("Sag mir nach"): the child hears a short sentence about a picture and says
// it. This practises sentences, not only words, and grows with the child: two words, three words,
// then four or five. Small words (der, ein, mit …) are not required; children often leave them out
// at first, and the sentence is modelled complete every time.
type repeatSentence struct{ Text, Emoji string }

var repeatSentences = [][]repeatSentence{
	{ // level 1: two words
		{"Mama lacht.", "👩😄"}, {"Papa schläft.", "👨😴"}, {"Ich esse.", "🍽️"}, {"Ich trinke.", "🥤"},
		{"Mama singt.", "👩🎵"}, {"Papa kocht.", "👨🍳"}, {"Oma lacht.", "👵😄"}, {"Opa liest.", "👴📖"},
		{"Ich male.", "🎨"}, {"Ich tanze.", "💃"},
	},
	{ // level 2: three words
		{"Der Hund bellt.", "🐶"}, {"Die Katze schläft.", "🐱😴"}, {"Das Baby weint.", "👶😢"},
		{"Ich trinke Milch.", "🥛"}, {"Ich esse Brot.", "🍞"}, {"Der Vogel fliegt.", "🐦"},
		{"Die Sonne scheint.", "☀️"}, {"Der Fisch schwimmt.", "🐟"}, {"Mama trinkt Kaffee.", "👩☕"},
		{"Papa fährt Auto.", "👨🚗"},
	},
	{ // level 3: four or five words
		{"Ich spiele mit dem Ball.", "⚽"}, {"Der Hund spielt im Garten.", "🐶🌳"}, {"Mama liest ein Buch.", "👩📖"},
		{"Ich esse einen Apfel.", "🍎"}, {"Papa fährt mit dem Bus.", "👨🚌"}, {"Die Katze trinkt Milch.", "🐱🥛"},
		{"Ich gehe in die Schule.", "🏫"}, {"Das Baby schläft im Bett.", "👶🛏️"},
	},
}

// smallWords are not required when repeating.
var smallWords = map[string]bool{"der": true, "die": true, "das": true, "dem": true, "den": true,
	"ein": true, "eine": true, "einen": true, "im": true, "in": true, "mit": true}

// repeatMatch counts how many required words of the sentence were said.
func repeatMatch(heard, sentence string) (said, needed int) {
	for _, w := range strings.Fields(sentence) {
		f := foldWord(w)
		if f == "" || smallWords[f] {
			continue
		}
		needed++
		for _, h := range strings.Fields(heard) {
			// Either way round: "spielt" for "spiele", or a dropped ending ("spiel").
			if hf := foldWord(h); wordMatches(hf, f) || len([]rune(hf)) >= 3 && wordMatches(f, hf) {
				said++
				break
			}
		}
	}
	return said, needed
}

func init() {
	gameSkills = append(gameSkills, &gameSkill{
		ID: "nachsprechen", Emoji: "🦜", Label: "Nachsprechen", Levels: len(repeatSentences), SpeakOnly: true,
		items: func(level int) []string {
			var out []string
			for _, s := range repeatSentences[level-1] {
				out = append(out, strings.TrimSuffix(s.Text, "."))
			}
			return out
		},
		make: func(level int, item string, now time.Time) gameTask {
			s := repeatSentences[level-1][0]
			for _, x := range repeatSentences[level-1] {
				if strings.TrimSuffix(x.Text, ".") == item {
					s = x
				}
			}
			// The only button is for a parent who heard it ("👍 Gesagt"): counts as helped.
			return gameTask{Prompt: "Sag mir nach: " + s.Text, Question: s.Text, Big: s.Emoji, SpeakOnly: true,
				Choices: []gameChoice{{ID: "ok", Label: "Gesagt", Emoji: "👍"}}, answer: "ok", said: s.Text,
				help: s.Text, repeat: true}
		},
	})
}
