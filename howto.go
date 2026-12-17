package main

// Every game explains itself the first time it comes up in a round, spoken and written: what to
// look at or listen to, then what to do. Children with Down syndrome usually cannot read the
// instructions and learn by doing, so the sentences are short and the thing to press moves while
// they are spoken (games.html).

// gameIntro is what to look at or listen to, per skill.
var gameIntro = map[string]string{
	"hoeren":       "Hör gut zu.",
	"wochentage":   "Hör gut zu.",
	"uhr":          "Schau auf die Uhr.",
	"wo":           "Hör gut zu.",
	"nachsprechen": "Hör gut zu und sprich mir nach.",
	"gefuehle":     "Schau gut hin und hör zu.",
	"tiere":        "Hör gut zu.",
	"zusammen":     "Hör gut zu.",
	"benennen":     "Schau das Bild an.",
	"zaehlen":      "Tipp auf jedes Ding und zähl mit.",
	"gegenteil":    "Hör gut zu.",
	"geschichte":   "Hör dir die Geschichte an.",
}

// howto returns the instruction for a task: the skill's intro and what to do, which depends on
// how the task is answered (and whether the device can record).
func howto(t gameTask, mic bool) string {
	intro := gameIntro[t.Skill]
	if intro != "" {
		intro += " "
	}
	switch {
	case t.ParentConfirm && mic:
		return intro + "Drück auf das Mikrofon und sag den Satz."
	case t.ParentConfirm:
		return intro + "Sag den Satz. Mama oder Papa tippen dann auf den Daumen."
	case t.SpeakOnly && mic:
		return intro + "Drück auf das Mikrofon und sag es."
	case t.Count != nil:
		return intro + "Dann tipp auf die richtige Zahl."
	}
	for _, c := range t.Choices {
		if c.Emoji == "" && c.Scene == nil {
			return intro + "Dann tipp auf die richtige Antwort."
		}
	}
	return intro + "Dann tipp auf das richtige Bild."
}
