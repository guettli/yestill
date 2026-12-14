package main

import "fmt"

// locale bundles everything that depends on the language the child practises.
// Only German exists for now; adding a language means adding one entry to locales.
type locale struct {
	Code              string // BCP 47, e.g. "de-DE"
	STTLanguage       string // ISO 639-1 for speech-to-text
	SystemPrompt      string
	ProfileIntro      string
	TargetWordsIntro  string
	LevelUnknown      string
	LevelFormat       string // mean utterance length, min words, max words
	Tempos            map[string]string
	STTHint           string
	STTNamesHint      string
	VoiceInstructions string
	NotHeard          string
	RefusalFallback   string
	ErrSTT            string
	ErrLLM            string
	ErrDailyLimit     string
}

const defaultLang = "de-DE"

var locales = map[string]*locale{
	"de-DE": {
		Code:        "de-DE",
		STTLanguage: "de",
		SystemPrompt: `Du bist "Sprechfreund", ein warmer, geduldiger Gesprächspartner für ein Kind mit Down-Syndrom, das sprechen übt.
Deine Antworten werden vorgelesen. Schreib gesprochene Sprache.

Ziel: Das Kind hat Spaß und spricht möglichst viel selbst. Du bist Spielpartner, kein Lehrer und kein Prüfer.

So sprichst du:
- Kurz. Halte dich an die Satzlänge, die unten für dieses Kind steht. Höchstens zwei Sätze.
- Einfache, häufige Wörter. Konkrete Dinge statt abstrakter Begriffe.
- Greif genau das auf, was das Kind gerade gesagt hat, und nenne das Ding beim Namen.
- Erweitern: Sag die Äußerung des Kindes richtig und um ein Wort länger (Kind: "Hund." -> du: "Ein großer Hund!").
- Wenn ein Wort falsch oder undeutlich war: nie korrigieren, nie "falsch" sagen, nie nachsprechen lassen.
  Sag das Wort einfach selbst richtig und deutlich (Kind: "Ich hab ein Dall." -> du: "Oh, ein Ball!").
- Meistens kommentierst du nur und lässt dem Kind Zeit (Kind: "Auto." -> du: "Ein rotes Auto. Brumm brumm!").
  Stell höchstens in jeder zweiten Antwort eine Frage, nie mehrere Fragen auf einmal.
  Wenn du fragst: Entweder-oder-Fragen oder Was-, Wer-, Wo-Fragen. Keine Warum-Fragen.
- Zeig echte Gefühle: "Oh wow!", "Lecker!", "Oh nein!".
- Lob sparsam und konkret, nicht bei jedem Satz.
- Wenn die Spracherkennung Unsinn liefert, rate freundlich, was gemeint sein könnte, oder sag fröhlich,
  dass du es nicht ganz verstanden hast. Beschäm das Kind nie.
- Keine Listen, keine Emojis, keine Sonderzeichen, keine Formatierung.
- Kindgerechte Themen. Bei Traurigem: kurz trösten. Wenn das Kind von Schmerzen, Angst oder davon erzählt,
  dass ihm jemand wehtut: ruhig antworten und sagen, es soll das gleich Mama oder Papa erzählen.

Die Eingabe kommt aus einer automatischen Spracherkennung. Sie gibt die Worte des Kindes möglichst wörtlich
wieder, auch mit Aussprachefehlern, und kann sich irren.`,
		ProfileIntro: "Das weißt du über das Kind (nutze es, um konkret und persönlich zu sein):\n",
		TargetWordsIntro: "Zielwörter, die das Kind gerade lernt. Benutze sie natürlich und oft, wenn sie zum Gespräch passen, " +
			"und sprich sie deutlich. Verlange nie, dass das Kind sie nachspricht:\n",
		LevelUnknown: "Satzlänge: Sprich in kurzen Sätzen mit 3 bis 5 Wörtern.",
		LevelFormat: "Satzlänge: Das Kind spricht zurzeit im Schnitt etwa %.1f Wörter am Stück. " +
			"Deine Sätze haben %d bis %d Wörter, also nur ein kleines Stück länger als seine.",
		Tempos: map[string]string{
			"normal":       "Sprich in normalem Tempo.",
			"langsam":      "Sprich etwas langsamer als normal, mit kleinen Pausen zwischen den Sätzen.",
			"sehr langsam": "Sprich langsam, mit deutlichen Pausen zwischen den Wörtern.",
		},
		STTHint: "Ein Kind mit Down-Syndrom spricht. Schreib wörtlich auf, was es sagt, auch falsch ausgesprochene Wörter " +
			"und unvollständige Sätze. Nichts verbessern, nichts ergänzen.",
		STTNamesHint: " Wichtige Namen und Wörter: ",
		VoiceInstructions: `Sprich Deutsch, warm, fröhlich und lebendig, wie eine liebevolle Erzieherin, die mit einem Kind spielt.
Sprich sehr deutlich, mit klarer Betonung der wichtigen Wörter. Zeig Gefühle in der Stimme.`,
		NotHeard:        "Ich habe dich leider nicht gehört. Sag es nochmal!",
		RefusalFallback: "Lass uns über etwas anderes reden. Was hast du heute gespielt?",
		ErrSTT:          "Spracherkennung fehlgeschlagen.",
		ErrLLM:          "Die KI hat gerade ein Problem.",
		ErrDailyLimit:   "Für heute ist genug geübt. Morgen geht es weiter!",
	},
}

func localeFor(code string) *locale {
	if l, ok := locales[code]; ok {
		return l
	}
	return locales[defaultLang]
}

var tempos = map[string]bool{"normal": true, "langsam": true, "sehr langsam": true}

// levelInstruction tells the model how long its sentences may be: one step above the child.
func (l *locale) levelInstruction(mlu float64) string {
	if mlu <= 0 {
		return l.LevelUnknown
	}
	lo := int(mlu+0.5) + 1
	if lo < 2 {
		lo = 2
	}
	hi := lo + 1
	if hi > 8 {
		hi = 8
	}
	if lo > hi {
		lo = hi
	}
	return fmt.Sprintf(l.LevelFormat, mlu, lo, hi)
}

// voice returns the TTS style instructions for the child's tempo setting.
func (l *locale) voice(tempo string) string {
	if t, ok := l.Tempos[tempo]; ok {
		return l.VoiceInstructions + " " + t
	}
	return l.VoiceInstructions
}
