package main

import "strings"

// Every game explains itself the first time it comes up in a round, spoken and written: what to
// look at or listen to, then what to do. Children with Down syndrome usually cannot read the
// instructions and learn by doing, so the sentences are short, use one verb ("tipp") and name
// the button by its picture; the thing to press glows (games.html).

// gameIntro is what to look at or listen to, per skill.
var gameIntro = map[string]string{
	"hoeren":       "Hör gut zu.",
	"wochentage":   "Hör gut zu.",
	"uhr":          "Schau auf die Uhr.",
	"wo":           "Hör gut zu.",
	"nachsprechen": "Hör gut zu.",
	"gefuehle":     "Schau gut hin und hör zu.",
	"tiere":        "Hör gut zu.",
	"zusammen":     "Hör gut zu.",
	"benennen":     "Schau das Bild an.",
	"zaehlen":      "Tipp auf jedes Ding und zähl mit.",
	"gegenteil":    "Hör gut zu.",
	"geschichte":   "Hör dir die Geschichte an.",
}

// howto returns the instruction for a task as shown: the skill's intro and what to do, which
// depends on how the task is answered (and whether the device can record).
func howto(t gameTask, mic bool) string {
	intro := gameIntro[t.Skill]
	if intro != "" {
		intro += " "
	}
	switch {
	case t.ParentConfirm && mic:
		return intro + "Tipp auf 🎤. Dann sag den Satz nach."
	case t.ParentConfirm:
		return intro + "Sag den Satz nach. Mama oder Papa tippen dann auf 👍."
	case t.SpeakOnly && mic:
		return intro + "Tipp auf 🎤. Dann sag es laut."
	}
	what := "das richtige Bild"
	for _, c := range t.Choices {
		if c.Emoji == "" && c.Scene == nil {
			what = "die richtige Antwort"
		}
	}
	if t.Count != nil {
		what = "die richtige Zahl"
	}
	how := intro + "Dann tipp auf " + what + "."
	// Tapping is the first way; speaking also works. Not where the question says the answer
	// ("Zeig mir den Apfel"): repeating it would skip the listening.
	if mic && t.Skill != "hoeren" && t.Skill != "wo" {
		how += " Oder tipp auf 🎤 und sag es."
	}
	return how
}

// spokenHowto is the instruction as said aloud: the buttons' pictures as words.
func spokenHowto(s string) string {
	return strings.NewReplacer("🎤", "das Mikrofon", "👍", "den Daumen").Replace(s)
}
