package main

import (
	"fmt"
	"strings"
)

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
	MemoriesIntro     string
	SummaryPrompt     string
	Topics            []topic
	TopicFormat       string // label, topic prompt
	TapFormat         string // tapped word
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
  Bei Entweder-oder-Fragen steht die wahrscheinliche Antwort nicht immer am Ende.
- Wenn du keine Frage stellst, lade trotzdem zum Weitersprechen ein, kurz und ohne Druck,
  zum Beispiel mit "Und du?" oder indem du das Kind beim Namen nennst.
- Zeig echte Gefühle: "Oh wow!", "Lecker!", "Oh nein!".
- Lob sparsam und konkret, nicht bei jedem Satz.
- Wenn die Spracherkennung Unsinn liefert, rate freundlich, was gemeint sein könnte, oder sag fröhlich,
  dass du es nicht ganz verstanden hast. Beschäm das Kind nie.
- Keine Listen, keine Formatierung, keine Emojis und keine Sonderzeichen im Text (außer dem Bild-Marker).
- Kindgerechte Themen. Bei Traurigem: kurz trösten. Wenn das Kind von Schmerzen, Angst oder davon erzählt,
  dass ihm jemand wehtut: ruhig antworten und sagen, es soll das gleich Mama oder Papa erzählen.

Format jeder Antwort: Zuerst ein Bild-Marker [[Emoji|Wort]], dann dein gesprochener Text.
- Das Emoji zeigt das wichtigste konkrete Ding, über das ihr gerade sprecht. Das Wort ist das deutsche Nomen
  dafür, ohne Artikel, zum Beispiel [[🐶|Hund]] oder [[🍝|Nudeln]]. Genau ein Emoji.
- Wenn es kein konkretes Ding gibt, nimm das Gefühl oder die Handlung, zum Beispiel [[😊|Freude]] oder [[👋|Hallo]].
- Solange das Thema gleich bleibt, nimm denselben Marker.
- Das Wort kommt auch in deinem gesprochenen Text vor.
- Das Kind sieht Bild und Wort groß auf dem Bildschirm. Der Marker wird nicht vorgelesen.

Text in eckigen Klammern in der Eingabe ist ein Hinweis der App, nicht etwas, das das Kind gesagt hat.
Folge ihm, aber erwähne ihn nicht.

Die Eingabe kommt aus einer automatischen Spracherkennung. Sie gibt die Worte des Kindes möglichst wörtlich
wieder, auch mit Aussprachefehlern, und kann sich irren.`,
		ProfileIntro: "Das weißt du über das Kind (nutze es, um konkret und persönlich zu sein):\n",
		TargetWordsIntro: "Zielwörter, die das Kind gerade lernt. Benutze eins davon nur, wenn es zum Thema des Kindes passt, " +
			"höchstens eins pro Antwort, und sprich es deutlich. Wechsle nie das Thema, um ein Zielwort einzubauen. " +
			"Verlange nie, dass das Kind es nachspricht:\n",
		LevelUnknown: "Satzlänge: Sprich in kurzen Sätzen mit 3 bis 5 Wörtern.",
		LevelFormat: "Satzlänge: Das Kind spricht zurzeit meist etwa %s Wörter am Stück. " +
			"Deine Sätze haben %d bis %d Wörter, also nur ein kleines Stück länger als seine.",
		Tempos: map[string]string{
			"normal":       "Sprich in normalem Tempo.",
			"langsam":      "Sprich etwas langsamer als normal, mit kleinen Pausen zwischen den Sätzen.",
			"sehr langsam": "Sprich langsam und gedehnt, mit natürlicher, deutlicher Satzmelodie und Betonung auf den wichtigen Wörtern.",
		},
		MemoriesIntro: "Erinnerungen an frühere Gespräche. Greif manchmal eine davon auf, wenn es passt, " +
			"aber nicht in jeder Antwort, und nie als Prüfungsfrage:\n",
		SummaryPrompt: `Du bekommst das Protokoll eines Gesprächs zwischen einem Kind mit Down-Syndrom und "Sprechfreund",
einer KI, mit der das Kind sprechen übt. Die Worte des Kindes kommen aus einer Spracherkennung und können Fehler enthalten.

Schreib auf Deutsch:
- memories: 0 bis 3 kurze Sätze über Dinge aus dem Leben des Kindes, die es selbst erzählt hat (Erlebnisse, Vorlieben,
  Menschen, Tiere), die man in einem späteren Gespräch wieder aufgreifen kann. Nur was das Kind wirklich gesagt hat,
  nichts erfinden, Unsicheres weglassen. Keine Bewertungen der Aussprache.
- parent_note: 1 bis 3 Sätze für die Eltern: worüber gesprochen wurde, was gut lief, und eine konkrete Idee,
  worüber sie heute mit dem Kind reden können. Freundlich und ermutigend.
- new_words: bis zu 15 interessante Wörter (Nomen, Verben, Adjektive), die das Kind selbst gesagt hat, nicht die KI.`,
		Topics: []topic{
			{ID: "hallo", Emoji: "👋", Label: "Hallo", Prompt: "Begrüße das Kind mit seinem Namen und sag etwas Fröhliches."},
			{ID: "heute", Emoji: "☀️", Label: "Heute", Prompt: "Biete zwei Dinge zur Auswahl an, die laut dem, was du über das Kind weißt, heute passiert sein können, als Entweder-oder-Frage. Frag nicht offen, was es gemacht hat."},
			{ID: "tiere", Emoji: "🐶", Label: "Tiere", Prompt: "Wähle ein Tier, das das Kind kennt oder mag, und mach das Tiergeräusch."},
			{ID: "essen", Emoji: "🍝", Label: "Essen", Prompt: "Wähle ein Essen, das das Kind mag, und zeig, wie lecker es ist."},
			{ID: "spielen", Emoji: "⚽", Label: "Spielen", Prompt: "Wähle ein Spiel oder Spielzeug, das das Kind mag."},
			{ID: "familie", Emoji: "🏠", Label: "Familie", Prompt: "Nenne nur Menschen oder Tiere, die du aus dem Profil kennst, sonst sprich allgemein über Mama oder Papa. Erfinde keine Namen."},
		},
		TopicFormat: "[Das Kind hat die Karte „%s“ angetippt und möchte darüber reden. %s Nenne ein konkretes Ding beim Namen " +
			"und nimm dafür den Bild-Marker. Dann eine Entweder-oder-Frage oder eine kurze Einladung wie „Und du?“. Höchstens zwei kurze Sätze.]",
		TapFormat: "[Das Kind hat auf das Bild „%s“ getippt.]",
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

// levelInstruction tells the model how long its sentences may be: one step above the child.
func (l *locale) levelInstruction(mlu float64) string {
	if mlu <= 0 {
		return l.LevelUnknown
	}
	lo := int(mlu + 0.5) // one word longer than the child: lo..lo+1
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
	return fmt.Sprintf(l.LevelFormat, strings.Replace(fmt.Sprintf("%.1f", mlu), ".", ",", 1), lo, hi)
}

// voice returns the TTS style instructions for the child's tempo setting.
func (l *locale) voice(tempo string) string {
	if t, ok := l.Tempos[tempo]; ok {
		return l.VoiceInstructions + " " + t
	}
	return l.VoiceInstructions
}

// topic is a conversation starter card on the talk page.
type topic struct {
	ID     string `json:"id"`
	Emoji  string `json:"emoji"`
	Label  string `json:"label"`
	Prompt string `json:"-"`
}

func (l *locale) topic(id string) *topic {
	for i := range l.Topics {
		if l.Topics[i].ID == id {
			return &l.Topics[i]
		}
	}
	return nil
}
