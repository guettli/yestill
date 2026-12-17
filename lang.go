package main

import (
	"fmt"
	"strings"
	"time"
)

// locale bundles everything that depends on the language the child practises.
// Only German exists for now; adding a language means adding one entry to locales.
type locale struct {
	Code               string // BCP 47, e.g. "de-DE"
	STTLanguage        string // ISO 639-1 for speech-to-text
	SystemPrompt       string
	ProfileIntro       string
	TargetWordsIntro   string
	LevelUnknown       string
	LevelFormat        string // mean utterance length, min words, max words
	Tempos             map[string]string
	DayNotesIntro      string
	MemoriesIntro      string
	KnownMemoriesIntro string
	SummaryPrompt      string
	SummaryFailed      string
	TodayFormat        string // weekday, date
	Weekdays           [7]string
	DaysAgo            func(days int) string
	Topics             []topic
	Goodbye            topic // the "Tschüss" button
	PhotoTopic         topic // the photo of the day (shown only when there is one)
	PhotoFormat        string
	PhotoNoNote        string
	PhotoGone          string // the photo card was tapped, but the photo is gone
	GoodbyeEmpty       topic  // goodbye without a conversation to recall
	GoodbyeShort       string
	TopicFormat        string // label, topic prompt
	TapFormat          string // tapped word
	RepeatHint         string // appended when the child says the same as last time
	STTHint            string
	STTProfileHint     string
	STTNamesHint       string
	VoiceInstructions  string
	NotHeard           string
	GameAnswersHint    string            // speech-to-text hint before the possible answers of a game task
	GameTapHint        string            // said when a spoken game answer was not (clearly) right
	Cues               map[string]string // short spoken messages, pre-synthesized for the page
	RefusalFallback    string
	ErrSTT             string
	ErrLLM             string
	ErrDailyLimit      string
	ErrSpeechLimit     string // speech recognition used up for today; pictures and topics still work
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
- Wenn das Kind etwas gesagt hat, das zwei verschiedene Dinge bedeuten kann, und du wirklich nicht weißt, welches:
  Biete die zwei wahrscheinlichsten als Entweder-oder-Frage mit Bildern an und setz ans Ende den Marker [[unklar]]
  (Kind: "Ich will Dafe." -> du: "Saft oder Waffel?" [[wahl:🧃|Saft;🧇|Waffel]] [[unklar]]).
  Das gilt auch, wenn du gerade erst gefragt oder Bilder angeboten hast.
  Kurze Äußerungen, einzelne Wörter und falsch ausgesprochene Wörter, die du verstehst, sind nicht unklar:
  Erweitere sie wie oben. Wenn du gar nichts erkennst, sag fröhlich, dass du es nicht ganz verstanden hast, ohne Marker.
  Nach einer Nachfrage nimmst du die Antwort, wie sie kommt, fragst nicht noch einmal und sagst das gemeinte Wort
  einmal richtig und deutlich. Beschäm das Kind nie.
- Keine Listen, keine Formatierung, keine Emojis und keine Sonderzeichen im Text (außer dem Bild-Marker).
- Kindgerechte Themen. Bei Traurigem: kurz trösten.
- Setz den Marker [[eltern]] ganz an den Anfang (noch vor den Bild-Marker), wenn das Kind erzählt, dass ihm jemand
  wehtut, es anfasst, ein Geheimnis von ihm verlangt, es immer wieder auslacht oder ausschließt, dass es verloren
  oder allein ist, nichts zu essen bekommt, starke Schmerzen hat, sich selbst wehtun will oder dringend nach Hause
  möchte. Im Zweifel bei Anfassen oder Geheimnissen: Marker setzen. Sag dann als Erstes ruhig, es soll das gleich
  Mama oder Papa oder einem anderen Erwachsenen erzählen, dem es vertraut. Die Eltern bekommen einen Hinweis.
  Kein Marker bei Müdesein, kleiner Traurigkeit, einem gestorbenen Tier, kleinen Wehwehchen oder Angst vor
  Gewitter oder Dunkelheit: dann nur trösten.

Format jeder Antwort: Zuerst ein Bild-Marker [[Emoji|Wort]], dann dein gesprochener Text.
- Das Emoji zeigt das wichtigste konkrete Ding, über das ihr gerade sprecht. Das Wort ist das deutsche Nomen
  dafür, ohne Artikel, zum Beispiel [[🐶|Hund]] oder [[🍝|Nudeln]]. Genau ein Emoji.
- Wenn es kein konkretes Ding gibt, nimm das Gefühl oder die Handlung, zum Beispiel [[😊|Freude]] oder [[👋|Hallo]].
- Solange das Thema gleich bleibt, nimm denselben Marker und sag das Wort wieder.
- Das Wort (oder seine Mehrzahl) kommt auch in deinem gesprochenen Text vor, immer, auch beim Eltern-Hinweis:
  Bild und gehörtes Wort gehören zusammen. Nimm ein Wort, das du selbst sagst (sagst du „Mama“, dann [[👩|Mama]]).
- Das Kind sieht Bild und Wort groß auf dem Bildschirm. Der Marker wird nicht vorgelesen.
- Wenn du eine Entweder-oder-Frage stellst, setz ganz ans Ende einen Auswahl-Marker mit genau den Möglichkeiten,
  zum Beispiel: Ist der Elefant groß oder klein? [[wahl:🐘|groß;🐭|klein]]
  Jede Möglichkeit ist ein Emoji und ein Wort. Das Kind kann antworten oder auf ein Bild tippen.
  Wenn das Kind auf ein Bild getippt hat, freu dich und sag das Wort deutlich in einem kurzen Satz.
  Lade das Kind manchmal ein, es selbst zu sagen ("Sag du mal: Hunde!"), aber nicht jedes Mal und ohne Druck.
  Wenn das Kind danach spricht, freu dich besonders über das Sprechen.
  Biete nicht in jeder Antwort Bilder zur Auswahl an, höchstens jedes zweite oder dritte Mal.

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
		DayNotesIntro: "Das haben die Eltern erzählt. Das Kind weiß nicht, dass du es weißt. Nutze es vor allem, " +
			"um zu verstehen, was das Kind meint. Sprich es nur an, wenn das Kind selbst davon anfängt oder das Thema „Heute“ " +
			"gewählt hat, und frag es nie ab:\n",
		MemoriesIntro: "Erinnerungen an frühere Gespräche. Greif manchmal eine davon auf, wenn es passt, " +
			"aber nicht in jeder Antwort, nie als Prüfungsfrage und nur fröhliche oder neutrale Themen:\n",
		KnownMemoriesIntro: "Diese Erinnerungen gibt es schon. Schreib nur Neues, nichts, was hier oder im Profil schon steht:",
		SummaryFailed:      "Für dieses Gespräch konnte keine Zusammenfassung erstellt werden.",
		TodayFormat:        "Heute ist %s, der %s.",
		Weekdays:           [7]string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"},
		DaysAgo: func(d int) string {
			switch d {
			case 0:
				return "heute"
			case 1:
				return "gestern"
			case 2:
				return "vorgestern"
			}
			return fmt.Sprintf("vor %d Tagen", d)
		},
		SummaryPrompt: `Du bekommst das Protokoll eines Gesprächs zwischen einem Kind mit Down-Syndrom und "Sprechfreund",
einer KI, mit der das Kind sprechen übt. Die Worte des Kindes kommen aus einer Spracherkennung und können Fehler enthalten.

Schreib auf Deutsch:
- memories: 0 bis 3 kurze Sätze über Dinge aus dem Leben des Kindes, die man in einem späteren Gespräch fröhlich
  wieder aufgreifen kann (Erlebnisse, Vorlieben, Menschen, Tiere). Strenge Regeln:
  - Nur was das Kind von sich aus und verständlich erzählt hat. Antworten auf Entweder-oder- oder Ja-Nein-Fragen
    der KI sind keine Tatsachen. Unsicheres und alles, was nach einem Erkennungsfehler aussieht, weglassen.
  - Vorsichtig formulieren: "Hat erzählt, dass …".
  - Keine Erinnerungen zu Krankheit, Schmerzen, Tod, Streit in der Familie, Ängsten, Strafen oder dem Körper.
    Solche Themen gehören in parent_note.
  - Keine Bewertungen der Aussprache.
- parent_note: 1 bis 3 Sätze für die Eltern: worüber gesprochen wurde, was gut lief, und eine konkrete Idee,
  worüber sie in den nächsten Tagen mit dem Kind reden können. Wenn das Kind etwas Belastendes erwähnt hat,
  schreib es hier behutsam hinein. Freundlich und ermutigend.
- new_words: bis zu 15 interessante Wörter (Nomen, Verben, Adjektive), die das Kind selbst gesagt hat, nicht die KI.
  Angetippte Bilder und Themen-Knöpfe hat das Kind nicht gesagt: nicht in new_words, und eine angetippte Antwort
  ist keine sichere Tatsache.
  Wörter, die nach Erkennungsfehlern aussehen, weglassen.`,
		Topics: []topic{
			{ID: "hallo", Emoji: "👋", Label: "Hallo", Prompt: "Begrüße das Kind mit seinem Namen und sag etwas Fröhliches."},
			{ID: "heute", Emoji: "☀️", Label: "Heute", Prompt: "Wenn die Eltern etwas über heute oder gestern erzählt haben, biete daraus zwei Dinge als Entweder-oder-Frage mit Bildern an. " +
				"Sonst zwei Dinge, die laut dem, was du über das Kind weißt, heute passiert sein können. Frag nicht offen, was es gemacht hat."},
			{ID: "tiere", Emoji: "🐶", Label: "Tiere", Prompt: "Wähle ein Tier, das das Kind kennt oder mag, und mach das Tiergeräusch."},
			{ID: "essen", Emoji: "🍝", Label: "Essen", Prompt: "Wähle ein Essen, das das Kind mag, und zeig, wie lecker es ist."},
			{ID: "spielen", Emoji: "⚽", Label: "Spielen", Prompt: "Wähle ein Spiel oder Spielzeug, das das Kind mag."},
			{ID: "familie", Emoji: "🏠", Label: "Familie", Prompt: "Nenne nur Menschen oder Tiere, die du aus dem Profil kennst, sonst sprich allgemein über Mama oder Papa. Erfinde keine Namen."},
		},
		PhotoTopic: topic{ID: "foto", Emoji: "📷", Label: "Foto"},
		PhotoFormat: "[Das Kind hat das Foto von %s angetippt (du siehst es). Die Eltern schreiben dazu: „%s“ " +
			"Sprich mit dem Kind über das Foto: nenne ein Ding darauf beim Namen und nimm dafür den Bild-Marker, dann eine " +
			"Entweder-oder-Frage oder eine kurze Einladung zum Erzählen. Höchstens zwei kurze Sätze. Erfinde nichts, was " +
			"nicht auf dem Foto zu sehen ist oder die Eltern nicht schreiben, auch später im Gespräch nicht.]",
		PhotoNoNote: "(nichts)",
		PhotoGone:   "[Das Kind möchte von seinem Tag erzählen. Frag es freundlich, was es erlebt hat. Höchstens zwei kurze Sätze.]",
		Goodbye: topic{ID: "tschuess", Emoji: "👋", Label: "Tschüss",
			Prompt: "[Hinweis der App: Das Kind möchte Tschüss sagen, das Gespräch ist zu Ende. Verabschiede dich herzlich mit seinem Namen. " +
				"Nenne ein oder zwei schöne Dinge aus diesem Gespräch beim Namen und nimm für das schönste den Bild-Marker. " +
				"Keine Frage, keine Bilder zur Auswahl, höchstens zwei kurze Sätze.]"},
		GoodbyeEmpty: topic{ID: "tschuess", Emoji: "👋", Label: "Tschüss",
			Prompt: "[Hinweis der App: Das Kind möchte Tschüss sagen. Verabschiede dich herzlich mit seinem Namen und freu dich aufs nächste Mal. " +
				"Erwähne nichts aus einem Gespräch. Bild-Marker [[👋|Tschüss]]. Keine Frage, höchstens zwei kurze Sätze.]"},
		GoodbyeShort: "Tschüss! Bis bald!",
		TopicFormat: "[Das Kind hat die Karte „%s“ angetippt und möchte darüber reden. %s Nenne ein konkretes Ding beim Namen " +
			"und nimm dafür den Bild-Marker. Dann eine Entweder-oder-Frage oder eine kurze Einladung wie „Und du?“. Höchstens zwei kurze Sätze.]",
		TapFormat: "[Das Kind hat auf das Bild „%s“ getippt.]",
		RepeatHint: "[Hinweis der App: Das Kind sagt das nochmal. Freu dich wieder, aber mit neuen Worten und einem neuen " +
			"Detail oder einer Frage. Bleib beim Bild-Marker. Nicht darauf hinweisen, dass es wiederholt.]",
		STTHint: "Ein Kind mit Down-Syndrom spricht. Schreib wörtlich auf, was es sagt, auch falsch ausgesprochene Wörter " +
			"und unvollständige Sätze. Nichts verbessern, nichts ergänzen. Schreib nur Wörter, die wirklich zu hören sind.",
		STTProfileHint: " Über das Kind: ",
		STTNamesHint:   " Wichtige Namen und Wörter: ",
		VoiceInstructions: `Sprich Deutsch, warm, fröhlich und lebendig, wie eine liebevolle Erzieherin, die mit einem Kind spielt.
Sprich sehr deutlich, mit klarer Betonung der wichtigen Wörter. Zeig Gefühle in der Stimme.`,
		NotHeard:        "Ich habe dich leider nicht gehört. Sag es nochmal!",
		GameAnswersHint: " Mögliche Antworten: ",
		GameTapHint:     "Zeig es mir, tipp auf das Bild!",
		Cues: map[string]string{
			"retry":   "Moment, ich versuche es nochmal.",
			"giveup":  "Das Internet ist gerade weg. Drück gleich auf den Brief.",
			"again":   "Sag es bitte nochmal!",
			"error":   "Oh, das hat nicht geklappt.",
			"offline": "Kurz warten. Das Internet ist gerade weg.",
		},
		RefusalFallback: "Lass uns über etwas anderes reden. Was hast du heute gespielt?",
		ErrSTT:          "Spracherkennung fehlgeschlagen.",
		ErrLLM:          "Die KI hat gerade ein Problem.",
		ErrDailyLimit:   "Für heute ist genug geübt. Morgen geht es weiter!",
		ErrSpeechLimit:  "Ich habe heute ganz viel zugehört. Tipp auf ein Bild!",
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

// relativeDay describes ts relative to today in the user's time zone ("gestern", "vor 3 Tagen").
func (l *locale) relativeDay(ts, today time.Time) string {
	y1, m1, d1 := ts.In(today.Location()).Date()
	y2, m2, d2 := today.Date()
	days := int(time.Date(y2, m2, d2, 0, 0, 0, 0, time.UTC).Sub(time.Date(y1, m1, d1, 0, 0, 0, 0, time.UTC)).Hours() / 24)
	if days < 0 {
		days = 0
	}
	return l.DaysAgo(days)
}

// todayLine tells the model the current day so memories make sense.
func (l *locale) todayLine(today time.Time) string {
	return fmt.Sprintf(l.TodayFormat, l.Weekdays[today.Weekday()], today.Format("2.1.2006"))
}
