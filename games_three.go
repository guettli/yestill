package main

import (
	"math/rand/v2"
	"strings"
	"time"
)

// Third batch: feelings, animal sounds, and "what belongs together" (categories).

// feeling: level 1 recognise the face, level 2 understand a situation. Not lists feelings that
// would also be a fair answer in the situation, so they never appear as wrong choices.
type feeling struct {
	Word, Emoji string
	Level       int    // 1: basic feelings, 2: only in situations
	Name        string // the person in the situation
	Situation   string
	Pictures    string // the situation as pictures (visual support)
	Not         []string
	Said        string // "Ben hat Angst." where "ist …" does not fit
}

var feelings = []feeling{
	{"fröhlich", "😄", 1, "Tim", "Tim bekommt ein Geschenk.", "🎁👦", []string{"überrascht"}, ""},
	{"traurig", "😢", 1, "Lea", "Lea hat ihr Eis fallen lassen.", "🍦⬇️", []string{"wütend"}, ""},
	{"wütend", "😠", 1, "Max", "Max will spielen, aber er darf nicht. Er stampft mit dem Fuß.", "🧸🚫", []string{"traurig"}, ""},
	{"müde", "😴", 1, "Ben", "Ben hat den ganzen Tag gespielt. Jetzt gähnt er.", "🌙🥱", nil, ""},
	{"Angst", "😨", 2, "Ben", "Plötzlich macht es neben Ben ganz laut BUMM!", "💥", []string{"überrascht"}, "Ben hat Angst."},
	{"überrascht", "😮", 2, "Lea", "Lea macht die Tür auf. Da steht Oma!", "🚪👵", []string{"fröhlich", "Angst"}, ""},
}

type animalSound struct {
	Animal, Emoji, Article, Sound string
}

var animalSounds = []animalSound{
	{"Kuh", "🐄", "die", "Muh"}, {"Hund", "🐶", "der", "Wau wau"}, {"Katze", "🐱", "die", "Miau"},
	{"Ente", "🦆", "die", "Quak quak"}, {"Schaf", "🐑", "das", "Mäh"}, {"Hahn", "🐓", "der", "Kikeriki"},
	{"Schwein", "🐷", "das", "Grunz grunz"}, {"Löwe", "🦁", "der", "Roar"},
	{"Biene", "🐝", "die", "Summ summ"},
}

type category struct {
	ID, Question string
	Rest         string // "what does not fit": what the others have in common
	Not          string // "what does not fit", the easy question
	Members      []noun // fit
	Others       []noun // do not fit
}

var categories = []category{
	{"essen", "Was kann man essen?", "Die anderen kann man essen.", "Was kann man nicht essen?",
		[]noun{{"Banane", "🍌", "die"}, {"Apfel", "🍎", "der"}, {"Brot", "🍞", "das"}, {"Käse", "🧀", "der"}},
		[]noun{{"Schuh", "👟", "der"}, {"Auto", "🚗", "das"}, {"Stuhl", "🪑", "der"}, {"Buch", "📖", "das"}}},
	{"anziehen", "Was kann man anziehen?", "Die anderen kann man anziehen.", "Was kann man nicht anziehen?",
		[]noun{{"Jacke", "🧥", "die"}, {"Schuh", "👟", "der"}, {"Handschuh", "🧤", "der"}, {"Socke", "🧦", "die"}},
		[]noun{{"Banane", "🍌", "die"}, {"Ball", "⚽", "der"}, {"Bett", "🛏️", "das"}, {"Löffel", "🥄", "der"}}},
	{"tier", "Was ist ein Tier?", "Die anderen sind Tiere.", "Was ist kein Tier?",
		[]noun{{"Hund", "🐶", "der"}, {"Katze", "🐱", "die"}, {"Pferd", "🐴", "das"}, {"Kuh", "🐄", "die"}},
		[]noun{{"Haus", "🏠", "das"}, {"Apfel", "🍎", "der"}, {"Ball", "⚽", "der"}, {"Uhr", "⏰", "die"}}},
	{"fahren", "Womit kann man fahren?", "Mit den anderen kann man fahren.", "Womit kann man nicht fahren?",
		[]noun{{"Bus", "🚌", "der"}, {"Fahrrad", "🚲", "das"}, {"Auto", "🚗", "das"}, {"Zug", "🚆", "der"}},
		[]noun{{"Baum", "🌳", "der"}, {"Kuchen", "🍰", "der"}, {"Hose", "👖", "die"}, {"Löffel", "🥄", "der"}}},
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
					if f.Level <= level {
						out = append(out, f.Word)
					}
				}
				return out
			},
			make: func(level int, item string, now time.Time) gameTask {
				f := feelings[0]
				var pool []string
				for _, x := range feelings {
					if x.Level <= level {
						pool = append(pool, x.Word)
					}
					if x.Word == item {
						f = x
					}
				}
				not := f.Not
				if level == 1 {
					not = append(not, "Angst", "überrascht") // 😨 and 😮 look alike at child size
				}
				cs := []gameChoice{{ID: f.Word, Label: f.Word, Emoji: f.Emoji}}
				for _, o := range pickOthers(pool, f.Word, 3, not...) { // fewer when look-alikes are left out
					for _, x := range feelings {
						if x.Word == o {
							cs = append(cs, gameChoice{ID: x.Word, Label: x.Word, Emoji: x.Emoji})
						}
					}
				}
				if level == 1 {
					return gameTask{Prompt: "Wer ist " + f.Word + "?", Choices: cs, answer: f.Word,
						said: "Dieses Kind ist " + f.Word + "."}
				}
				said := f.Said
				if said == "" {
					said = f.Name + " ist " + f.Word + "."
				}
				// No separate question: 🔁 repeats the whole short situation.
				return gameTask{Prompt: f.Situation + " Wie fühlt sich " + f.Name + "?", Big: f.Pictures,
					Choices: cs, answer: f.Word, said: said}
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
				for _, o := range pickOthers(pool, a.Animal, 3) {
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
			ID: "zusammen", Emoji: "🧺", Label: "Was passt?", Levels: 2,
			// "What does not fit" only for categories the child already knows.
			ready: func(level int, item string, cards []gameCard) bool {
				if level == 1 {
					return true
				}
				catID, _, _ := strings.Cut(item, ":")
				for _, c := range cards {
					if c.Level == 1 && c.Box >= 3 && strings.HasPrefix(c.Key, "zusammen:1:"+catID+":") {
						return true
					}
				}
				return false
			},
			items: func(level int) []string {
				var out []string
				for _, c := range categories {
					list := c.Members
					if level == 2 {
						list = c.Others
					}
					for _, m := range list {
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
				if level == 2 {
					return oddOneOut(c, word)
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
				for _, o := range pickOthers(pool, "", 3) {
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

// naturalSaid holds sentences where the general pattern sounds odd (mass nouns, pairs).
var naturalSaid = map[string]string{
	"essen:Käse":         "Käse kann man essen.",
	"essen:Brot":         "Brot kann man essen.",
	"anziehen:Schuh":     "Schuhe kann man anziehen.",
	"anziehen:Socke":     "Socken kann man anziehen.",
	"anziehen:Handschuh": "Handschuhe kann man anziehen.",
}

// sentenceFor says why the right picture fits, e.g. "Einen Apfel kann man essen."
func sentenceFor(c category, m noun) string {
	if s, ok := naturalSaid[c.ID+":"+m.Word]; ok {
		return s
	}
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

// Naming: the child sees a picture and says the word (expressive vocabulary, the core of speech
// practice). Choices are only a help. Level 2: the animal sounds, said by the child.
var namingNouns = append(append([]noun{}, listenNouns...),
	noun{"Löffel", "🥄", "der"}, noun{"Bett", "🛏️", "das"}, noun{"Zug", "🚆", "der"}, noun{"Fahrrad", "🚲", "das"},
	noun{"Jacke", "🧥", "die"}, noun{"Hose", "👖", "die"}, noun{"Sonne", "☀️", "die"}, noun{"Mond", "🌙", "der"},
	noun{"Brot", "🍞", "das"}, noun{"Käse", "🧀", "der"}, noun{"Pferd", "🐴", "das"}, noun{"Kuh", "🐄", "die"},
	// Everyday words that speech therapists often practise (append only: card keys use the word).
	noun{"Zahnbürste", "🪥", "die"}, noun{"Tasse", "☕", "die"}, noun{"Glas", "🥛", "das"}, noun{"Tasche", "👜", "die"},
	noun{"Brille", "👓", "die"}, noun{"Stuhl", "🪑", "der"}, noun{"Schlüssel", "🔑", "der"}, noun{"Handy", "📱", "das"},
	noun{"Teddy", "🧸", "der"}, noun{"Erdbeere", "🍓", "die"}, noun{"Karotte", "🥕", "die"}, noun{"Maus", "🐭", "die"},
	noun{"Schwein", "🐷", "das"}, noun{"Hase", "🐰", "der"}, noun{"Flugzeug", "✈️", "das"}, noun{"Boot", "⛵", "das"},
	noun{"Regenschirm", "☂️", "der"}, noun{"Nase", "👃", "die"}, noun{"Ohr", "👂", "das"}, noun{"Hand", "✋", "die"},
	noun{"Fuß", "🦶", "der"},
)

// targetNouns returns the picture words among the child's target words (from the speech
// therapist, one per line): "Schuhe anziehen" -> Schuh, "der Ball" -> Ball, "Kühe" -> Kuh.
// Words without a picture are left out.
func targetNouns(targetWords string) []noun {
	var out []noun
	for _, line := range targetList(targetWords) {
		for _, w := range strings.Fields(line) {
			for _, n := range namingNouns {
				if wordMatches(foldWord(w), foldWord(n.Word)) {
					out = append(out, n)
				}
			}
		}
	}
	return out
}

// targetNamingKeys returns the "Was ist das?" cards of the child's target words.
func targetNamingKeys(targetWords string) map[string]bool {
	out := map[string]bool{}
	for _, n := range targetNouns(targetWords) {
		out[cardKey("benennen", 1, n.Word)] = true
	}
	return out
}

// targetCardKeys returns the cards that start with the child's target words: naming
// ("Was ist das?") and listening ("Zeig mir den Ball.").
func targetCardKeys(targetWords string) map[string]bool {
	out := map[string]bool{}
	for _, n := range targetNouns(targetWords) {
		out[cardKey("benennen", 1, n.Word)] = true
		out[cardKey("hoeren", 1, n.Word)] = true
	}
	return out
}

func init() {
	gameSkills = append(gameSkills, &gameSkill{
		ID: "benennen", Emoji: "🗣️", Label: "Was ist das?", Levels: 2, SpeakOnly: true,
		items: func(level int) []string {
			var out []string
			if level == 1 {
				for _, n := range namingNouns {
					out = append(out, n.Word)
				}
				return out
			}
			for _, a := range animalSounds {
				out = append(out, a.Animal)
			}
			return out
		},
		make: func(level int, item string, now time.Time) gameTask {
			if level == 1 {
				n := namingNouns[0]
				var pool []string
				for _, x := range namingNouns {
					pool = append(pool, x.Word)
					if x.Word == item {
						n = x
					}
				}
				other := nounIn(namingNouns, pickOthers(pool, n.Word, 1, soundAlikes(n.Word, pool)...)[0])
				cs := []gameChoice{{ID: n.Word, Label: n.Word, Alt: namingAlts[n.Word]}, {ID: other.Word, Label: other.Word, Alt: namingAlts[other.Word]}}
				if rand.IntN(2) == 0 { // the help says the words in the order of the buttons
					cs[0], cs[1] = cs[1], cs[0]
				}
				help := "Ist das " + nounIn(namingNouns, cs[0].ID).indefinite() + " oder " + nounIn(namingNouns, cs[1].ID).indefinite() + "?"
				return gameTask{Prompt: "Was ist das?", Big: n.Emoji, SpeakOnly: true, Choices: cs, answer: n.Word,
					said: "Das ist " + n.indefinite() + ".", help: help}
			}
			an := animalSounds[0]
			var pool []string
			for _, x := range animalSounds {
				pool = append(pool, x.Sound)
				if x.Animal == item {
					an = x
				}
			}
			other := pickOthers(pool, an.Sound, 1)[0]
			cs := []gameChoice{{ID: an.Sound, Label: an.Sound, Alt: soundAlts[an.Sound]}, {ID: other, Label: other, Alt: soundAlts[other]}}
			if rand.IntN(2) == 0 {
				cs[0], cs[1] = cs[1], cs[0]
			}
			subject := strings.ToUpper(an.Article[:1]) + an.Article[1:] + " " + an.Animal
			return gameTask{Prompt: "Was sagt " + an.Article + " " + an.Animal + "?", Big: an.Emoji, SpeakOnly: true,
				Choices: cs, answer: an.Sound, said: subject + " sagt " + an.Sound + ".", help: cs[0].ID + " oder " + cs[1].ID + "?"}
		},
	})
}

// soundAlikes returns the words of pool that sound almost like w (Brot/Boot, Tasse/Tasche,
// Hase/Hose): offered together in the help, a misheard right answer would count as the other one.
func soundAlikes(w string, pool []string) []string {
	norm := func(x string) string { return strings.ReplaceAll(foldWord(x), "sch", "s") }
	a := norm(w)
	var out []string
	for _, p := range pool {
		if p != w && editDistanceAtMost1(a, norm(p)) {
			out = append(out, p)
		}
	}
	return out
}

// editDistanceAtMost1 says whether a and b differ by at most one letter changed, added or removed.
func editDistanceAtMost1(a, b string) bool {
	x, y := []rune(a), []rune(b)
	if len(x) > len(y) {
		x, y = y, x
	}
	if len(y)-len(x) > 1 {
		return false
	}
	i, j, diff := 0, 0, 0
	for i < len(x) && j < len(y) {
		if x[i] == y[j] {
			i++
			j++
			continue
		}
		diff++
		if diff > 1 {
			return false
		}
		if len(x) == len(y) {
			i++
		}
		j++
	}
	return diff+(len(y)-j)+(len(x)-i) <= 1
}

// Other words a child may say for a picture.
var namingAlts = map[string][]string{
	"Hund": {"Wauwau"}, "Jacke": {"Mantel"}, "Pferd": {"Pony"}, "Kuchen": {"Torte"},
	"Zug": {"Eisenbahn", "Lok"}, "Fahrrad": {"Rad"}, "Blume": {"Blüte"}, "Ente": {"Vogel"},
	"Katze": {"Miezi", "Mieze"}, "Auto": {"Brumm"}, "Ball": {"Fußball"},
	"Tasse": {"Kaffee", "Tee", "Becher"}, "Glas": {"Milch"}, "Tasche": {"Handtasche"}, "Handy": {"Telefon"},
	"Teddy": {"Teddybär"}, "Karotte": {"Möhre", "Mohrrübe", "Möhrchen"}, "Hase": {"Kaninchen"},
	"Flugzeug": {"Flieger"}, "Boot": {"Schiff", "Segelboot"}, "Regenschirm": {"Schirm"},
}

var soundAlts = map[string][]string{"Roar": {"Roaar", "Brüll", "Grr"}, "Kikeriki": {"Kickeriki"}, "Miau": {"Mau"}}

func nounIn(ns []noun, word string) noun {
	for _, n := range ns {
		if n.Word == word {
			return n
		}
	}
	return ns[0]
}

// oddOneOut: three things that belong together and one that does not ("Was passt nicht dazu?").
// New and missed tasks ask the easier "Was kann man nicht essen?".
func oddOneOut(c category, word string) gameTask {
	odd := c.Others[0]
	for _, x := range c.Others {
		if x.Word == word {
			odd = x
		}
	}
	cs := []gameChoice{{ID: odd.Word, Label: odd.Word, Emoji: odd.Emoji}}
	for _, i := range rand.Perm(len(c.Members))[:3] {
		m := c.Members[i]
		cs = append(cs, gameChoice{ID: m.Word, Label: m.Word, Emoji: m.Emoji})
	}
	the := strings.ToUpper(odd.Article[:1]) + odd.Article[1:] + " " + odd.Word
	return gameTask{Prompt: "Was passt nicht dazu?", easyPrompt: c.Not, Choices: cs, answer: odd.Word,
		said: the + " passt nicht. " + c.Rest}
}
