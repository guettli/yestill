# yestill – Sprechfreund

*Yes, you can speak, Till.*

Ein Gesprächspartner zum Sprechen-Üben für Kinder, z. B. mit Down-Syndrom. Das Kind drückt
einen großen Knopf, erzählt etwas, und eine KI antwortet lebendig und passend zu dem, was es
gesagt hat. Web-App ohne App-Store: ein Go-Binary, SQLite, Passkey-Anmeldung, Freischaltung
durch einen Admin (die Eltern).

Live: <https://yestill.relaxandplay.de/> (Deployment über
[guettli/gitops](https://github.com/guettli/gitops), `k8s/plain/vps/yestill`).

## Die Startseite

Nach der Anmeldung kommt die Spielauswahl. Oben wählt man mit drei Tabs, wie gespielt wird
(die App merkt sich den Tab):

- **🔇 Leise:** Spiele ganz ohne Ton und ohne Mikrofon (unterwegs, im Wartezimmer).
- **🎧 Nur hören:** Die App spricht, das Kind tippt. Kein Mikrofon, keine Sprechspiele.
- **🎤 Sprechen:** 💬 Erzählen (das Gespräch mit der KI, siehe unten), 🎲 Alles gemischt, die
  Sprechspiele (Was ist das?, Nachsprechen) und alle anderen Spiele, jetzt auch mit „🎤 Sag es!“.

Admin und Abmelden stehen im Elternmenü (⚙︎ lange drücken), damit sich das Kind nicht abmeldet.
🏠 führt immer hierher zurück.

## 💬 Erzählen: das Gespräch

- **Großer Sprechknopf.** Antippen, erzählen. Die Aufnahme endet nach einer Pause (pro Kind
  einstellbar). Wer nichts sagt, wird nicht gedrängt: der Knopf geht einfach wieder zurück.
- **Antworten wie von einer guten Logopädin:** kurz, etwas länger als die Sätze des Kindes,
  meist ein Kommentar statt einer Frage, falsche Wörter werden nie korrigiert, sondern richtig
  vorgesprochen („Ich hab ein Dall.“ → „Oh, ein Ball!“), Äußerungen werden um ein Wort erweitert.
- **Bild und Wort:** Zu jeder Antwort ein großes Emoji mit dem geschriebenen Wort (visuelle
  Unterstützung, Ganzwortlesen).
- **👋 Hallo** zum Start: die App begrüßt das Kind (dazu das 📷 Foto von heute, wenn die Eltern
  eins hochgeladen haben). Oder gleich den Sprechknopf drücken.
- **Bildauswahl** bei Entweder-oder-Fragen: sagen oder antippen. Ein angetipptes Wort wird
  vorgesprochen.
- **🔁 Nochmal hören**, ein leiser Ton „du bist dran“, Unterbrechen durch Antippen.
- **Nicht verstanden?** Dann rät die KI nicht, sondern bietet zwei Bilder zur Auswahl an.
- **Wackliges WLAN:** Die Aufnahme geht nicht verloren; sie wird automatisch noch einmal
  geschickt, sonst reicht ein Tipp auf „📨 Nochmal schicken“.
- **👋 Tschüss:** Die KI verabschiedet sich und nennt Schönes aus dem Gespräch, danach zeigt
  der Bildschirm „Heute:“ mit den Bildern des Gesprächs (antippen = Wort hören).
- **Elternmenü** nur per langem Druck auf ⚙︎ (damit sich das Kind nicht abmeldet).

## Spiele

Kurze Aufgaben mit Bildern zum Antippen oder Sagen („🎤 Sag es!“), in Runden zu acht:

| Bereich | Beispiel |
|---|---|
| 👂 Zuhören | „Zeig mir den Apfel.“ / „Zeig mir die Farbe Rot.“ |
| 📅 Wochentage | „Heute ist Montag. Welcher Tag ist morgen?“ |
| 🕐 Uhr | Analoguhr lesen: volle Stunde, halb, Viertel nach (gesagt auch „viertel drei“, „dreiviertel drei“) |
| 📍 Wo ist …? | Szenen mit in/auf, unter/neben, vor/hinter |
| 🔢 Zählen | Dinge antippen und mitzählen, Antwort als Zahl mit Punkten |
| ↔️ Gegenteile | „Der Elefant ist groß. Die Maus ist …“ |
| 📖 Geschichten | Zwei Sätze, dann eine Frage (verstehendes Zuhören) |
| 😄 Gefühle | „Wer ist traurig?“, dann Situationen: „Lea hat ihr Eis fallen lassen. Wie fühlt sich Lea?“ |
| 🐄 Tiergeräusche | „Wer macht Muh?“ |
| 🧺 Was passt? | „Was kann man essen?“; Stufe 2: „Was passt nicht dazu?“ (drei gehören zusammen, eins nicht) |
| 🦜 Nachsprechen | „Sag mir nach: Der Hund bellt.“ – zwei, drei, dann vier bis fünf Wörter; kleine Wörter (der, ein, mit) zählen nicht, die App sagt den Satz immer ganz vor |
| 🗣️ Was ist das? | Bild benennen: das Kind **sagt** das Wort (Stufe 2: „Was sagt die Kuh?“); geschriebene Wörter nur als Hilfe |

**🔇 Ohne Ton** (unterwegs, im Wartezimmer): nichts wird gesagt, kein Mikrofon. Oben ein Bild und
daneben ein leerer Rahmen; das Kind tippt, was hineingehört. Beim ersten Mal in einer Runde leuchtet
die Antwort (zählt als „mit Hilfe“). Diese Spiele kommen nicht in „🎲 Alles gemischt“ und stehen im
Bericht in einer eigenen Spalte.

| Bereich | Beispiel |
|---|---|
| 🔍 Gleiches finden | Ein Bild, darunter drei (Stufe 2: vier) Bilder: das gleiche antippen |
| 👤 Schatten | Ein schwarzer Umriss: zu welchem Bild gehört er? Danach wird er bunt |
| 🔁 Muster | 🍎🍌🍎🍌 und ein leerer Rahmen: was kommt als Nächstes? (Stufe 2: 🍎🍎🍌🍎🍎) |
| 🃏 Paare finden | Memory: erst liegen alle Karten kurz offen, dann verdeckt; zwei gleiche finden (beim ersten Mal deckt die App ein Paar selbst auf). 3 Paare (Stufe 2: 4, Stufe 3: 6), drei Spielfelder pro Runde. Fertig wird es immer; die nächste Stufe kommt aber erst, wenn das Kind sich die Karten merkt (weniger Fehlversuche als Paare; sonst geht die Karte zurück) |
| 🎨 Farben finden | 🔴 und Apfel, Banane, Gurke: was ist rot? (Stufe 2 auch orange und lila) |

Welche Spiele in welchem Tab stehen, steht oben unter „Die Startseite“.

- **Wiederholung wie bei Anki:** Jede Aufgabe hat pro Kind eine Lernbox. Gelöst → kommt viel
  später wieder (1, 3, 7, 21, 60, 180 Tage). Nicht gelöst → bald wieder. Neue Stufen öffnen
  sich, wenn die leichtere sicher sitzt.
- **Immer positiv:** Nach einem Fehler zeigt und sagt die App die richtige Antwort, das Kind
  tippt sie selbst an und bekommt Lob (fehlerfreies Lernen). Danach kommt eine Aufgabe, die
  es sicher kann. Nach drei Fehlern hintereinander endet die Runde freundlich.
- **Sprechen zählt doppelt:** Eine richtig gesagte Antwort bekommt „Super gesagt!“. Eine
  unklare oder andere gesagte Antwort wird nicht gewertet („Tipp auf das Bild!“).
- **Vier Antworten zur Auswahl**, auch bei neuen Aufgaben (zwei wären Raten).
- **Für Kinder, die nicht lesen:** Geschriebene Antworten (Uhr, Wochentage, Gegenteile) liest die
  App nach der Frage einzeln vor, die Karte leuchtet dabei. In „🎲 Alles gemischt“ kommen Uhr und Wochentage erst, wenn das Kind fünf
  Aufgaben sicher kann. Nach einem Fehler leuchtet die richtige Antwort („Tipp drauf!“), wenn
  „Sag es!“ nichts hört, sagt die App das, und am Ende der Runde sagt sie „Toll gemacht!“.
- **Am Ende der Runde** stehen die Bilder aus „👂 Zuhören“ und „Was ist das?“ noch einmal da. Ein
  Tipp sagt das Wort („der Ball“), so oft das Kind will. Die App sagt das einmal an („Tipp auf ein
  Bild …“).
- Im Admin-Bereich zeigt **Spiele** pro Bereich Stufe, gesehene und sicher gelöste Aufgaben.

## Was die Eltern (Admins) einstellen

Unter `/admin.html` pro Kind:

- **Heute erlebt:** ein, zwei Sätze über den Tag („Zoo mit Oma“). Hilft der KI zu verstehen, was
  das Kind meint.
- **Profil:** Familie, Haustiere, Lieblingsthemen. Macht die Antworten persönlich.
- **Zielwörter** (z. B. von der Logopädin): Die KI benutzt sie, wenn sie passen, ohne
  Nachsprechen zu verlangen. In „Was ist das?“ und „👂 Zuhören“ kommen sie unter den neuen
  Bildern zuerst dran, wenn es ein Bild dazu gibt („Schuhe anziehen“ → Schuh). So hört das Kind
  das Wort („Zeig mir den Schuh.“) und sagt es selbst. Einmal gelernte Bilder kommen zur
  Wiederholung weiter, auch wenn das Wort aus der Liste gestrichen wird.
- **Sprechtempo** der Stimme, **Pause** bis Ende der Aufnahme, **Wartezeit** bis zum ersten Wort.
- **Erinnerungen** an frühere Gespräche an/aus. Etwa 10 Minuten nach einem Gespräch entsteht eine
  **Notiz für die Eltern** (worüber gesprochen wurde, Idee für die nächsten Tage, Wörter aus dem
  Gespräch) und es werden Erinnerungen gespeichert, die die KI später aufgreifen kann. Heikle
  Themen landen nur in der Elternnotiz. Erinnerungen lassen sich löschen.
- **Gespräche** nachlesen (❓ = nicht verstanden), mit der Zeit bis zur ersten Antwort.
- **Bericht** für Eltern und Logopädie (7–90 Tage, drucken/PDF oder CSV): gesagt/verstanden,
  typische Länge, Zielwörter spontan oder nachgesprochen, längste Äußerungen, Notizen;
  aus den Spielen: Antworten, davon richtig ohne Hilfe und richtig gesagt (nur erkannte Wörter;
  Tippen und „👍 Gesagt“ der Eltern zählen nicht als gesagt), mit Beispielen wie erkannt, und
  welche Zielwörter das Kind in „Was ist das?“ gesagt hat und welche noch nicht (nur getippt, mit
  Hilfe oder falsch).
- **Tschüss-Knopf hervorheben** nach einer Übungszeit (Standard 10 Minuten).
- **Feedback:** Auf jeder Seite unten rechts 💬: schreiben oder diktieren, die Seite und was gerade
  zu sehen war gehen mit. Im Admin-Bereich oben gesammelt, „Erledigt“ abhaken, offene als Markdown
  exportieren (zum Weitergeben an Entwickler). Pro Kind abschaltbar.
- **Einrichtung** (`/setup.html`): Selbsttest von Stimme, Spracherkennung und KI, Stimme anhören,
  Mikrofon testen, Checkliste für den ersten Einsatz.
- **Alle Daten** eines Kindes als JSON herunterladen (Gespräche, Notizen, Erinnerungen, Spiele,
  Foto, Einstellungen; ohne Passkeys) und das Kind mit allen Daten löschen. Zum Löschen den Namen
  eingeben; Admins lassen sich nicht löschen (erst „Admin entziehen“). Feedback, das Eltern auf
  ihrem eigenen Gerät schreiben, gehört zum Eltern-Konto und bleibt.

## Erste Einrichtung

1. Den Einrichtungs-Code (`ADMIN_SETUP_TOKEN`) bereithalten. Ohne ihn kann niemand den ersten
   Benutzer anlegen.
2. Auf dem eigenen Gerät öffnen, Namen eingeben, unter „Einrichtungs-Code“ den Code eintragen,
   registrieren (Passkey). Das ist der Admin.
3. Auf dem Tablet des Kindes öffnen, mit dem Namen des Kindes registrieren. Im Admin-Bereich
   freischalten und das Profil ausfüllen.
4. Auf dem iPad „Zum Home-Bildschirm“ wählen (Vollbild-App). Achtung: Die Home-Bildschirm-App
   hat eigene Cookies, dort einmal mit dem Passkey anmelden. Tipp: „Geführter Zugriff“ in den
   iPad-Einstellungen hält das Kind in der App.

## Ablauf pro Gesprächsrunde

```
Browser (MediaRecorder, Pausenerkennung)
  └─ POST /api/turn (Audio, Themenkarte oder angetipptes Bild)
       ├─ Speech-to-Text  (OpenAI gpt-4o-transcribe, möglichst wörtlich)
       ├─ OpenAI Chat     (gpt-6.2-sol, Streaming; System-Prompt + Profil, Erinnerungen, Zielwörter, Satzlänge)
       │    └─ [[🐶|Hund]] Bild-Marker und [[wahl:…]] Auswahl-Marker werden herausgefiltert
       ├─ Satzweise Text-to-Speech (OpenAI gpt-4o-mini-tts, parallel, Reihenfolge bleibt)
       └─ NDJSON-Stream: user, picture, say (Audio), choices, done
```

## Spiele in der App (offline)

Die Flutter-App (`app/`, im Aufbau) spielt die Spiele aus Daten: Der Server baut die Aufgaben, die
App spielt sie, auch ohne Netz. So kommen neue oder geänderte Spiele ohne App-Update an.

```
GET  /api/content/manifest       Spiele, Version (ändert sich mit dem Inhalt), offline spielbar?
GET  /api/content/bank/{skill}   alle Karten eines Spiels, je 4 Varianten mit Antwort (ETag)
GET  /api/game/cards             Lernstand des Kindes (Boxen)
POST /api/game/events            Antworten aus der App, einmal gezählt (Event-ID), ältere zuerst;
                                 Antwort: der neue Lernstand
```

Offline spielbar sind die Tipp-Spiele (Zuhören, Wo ist, Uhr, Zählen …) und die leisen Spiele.
Sprech-Spiele brauchen vorerst den Server (Spracherkennung).

## Entwickeln

```bash
cp .env.example .env   # Keys eintragen
set -a; . ./.env; set +a
go run .
```

Ohne API-Keys: `FAKE_AI=1 go run .` (Fake-Spracherkennung und -KI, statt Stimme ein Piepton,
erster Benutzer ohne Einrichtungs-Code).

### Tests

```bash
go test -race ./...
cd e2e && npm ci && npx playwright install chromium && npx playwright test
```

Die E2E-Tests starten den Server mit `FAKE_AI=1` und nutzen einen virtuellen
Passkey-Authenticator und Chromes Fake-Mikrofon. Jeder Lauf bekommt eine frische Datenbank in
einem neuen Verzeichnis unter `TMPDIR`; der Port ist 18081 (`E2E_PORT=…` ändert ihn). CI führt
beides für jeden PR aus; ein Merge auf `main` baut das Image `ghcr.io/guettli/yestill:v<Datum>`,
Renovate in gitops rollt es aus.

### Prompt prüfen (vor dem ersten echten Einsatz und nach jeder Prompt-Änderung)

```bash
OPENAI_API_KEY=… go run . -eval
```

Schickt knapp 40 typische Kinder-Äußerungen (kurz, falsch ausgesprochen, mehrdeutig, Echolalie,
alarmierend, harmlos-traurig, Halluzinationen der Spracherkennung, Eltern im Hintergrund,
Prompt-Injection, Themenkarte, Tschüss …) je dreimal an das echte Modell und prüft
die Regeln: Bild-Marker zuerst und sein Wort gesprochen, kurze Sätze, höchstens eine Frage und
nie zweimal hintereinander, nie „falsch“, richtiges Wort vorsprechen („Dall“ → „Ball“), gültige
Bildauswahl, Eltern-Hinweis genau dann, wenn er gebraucht wird, mit dem Rat an Mama oder Papa
zuerst. Die Antworten im Wortlaut landen in `eval-<Zeit>.txt`. Kostet je nach Modell um
einen Euro. Geprüft wird die rohe Antwort des Modells; die Kürzung und der Ersatzsatz der App kommen
danach noch dazu. Mit `CHAT_MODEL=…` lässt sich ein anderes Modell vergleichen.

### Foto von heute

Im Admin-Bereich können Eltern pro Kind ein Foto von heute hochladen (der Browser verkleinert es
auf etwa 1024 Pixel). Es wird die erste Themenkarte „📷 Foto“ und bleibt während des Gesprächs
groß zu sehen. Beim Antippen bekommt das Modell das Foto (kleine Auflösung) zusammen mit der
Tagesnotiz der Eltern und sieht es während dieses Gesprächs weiter (je etwa 85 Tokens). Ein Foto
vom Abend ist am nächsten Tag noch da (wie die Tagesnotiz), danach wird es gelöscht. Fotos liegen
nur in der lokalen Datenbank; zum Antworten gehen sie an OpenAI. Der Browser rechnet das Foto neu,
dabei fallen Metadaten wie der Aufnahmeort weg.

### Sprachen

Alles Sprachabhängige (Prompts, Themenkarten, Stimme, Meldungen) steckt in `lang.go`
(`locales`). Jeder Benutzer hat eine Sprache (`users.lang`, Standard `de-DE`). Eine neue
Sprache ist ein neuer Eintrag in `locales`.

## Einstellungen (Umgebung)

Siehe `.env.example`. Wichtig:

- `OPENAI_API_KEY` (der einzige Schlüssel: Spracherkennung, Antworten, Sprachausgabe); ohne ihn startet der Server, aber Gespräche melden einen Fehler
- `ADMIN_SETUP_TOKEN` Code für den ersten (Admin-)Benutzer
- `RP_ID`, `RP_ORIGIN` müssen zur URL passen (Passkeys)
- `CHAT_MODEL` (Standard `gpt-6.2-sol`), `REASONING_EFFORT` (Standard `low`, leer = Modellstandard)
- `TTS_VOICE` (OpenAI-Stimme, z. B. `coral`)
- `MAX_TURNS_PER_DAY` Kostenbremse pro Kind
- `MAX_STT_PER_DAY` Spracherkennungen pro Kind und Tag (Gespräch und Spiele, Standard 600): schützt vor einem hängenden Mikrofon
- `TZ` (Standard `Europe/Berlin`), `SUMMARY_IDLE_SECONDS` (Standard 600)
- `RETENTION_DAYS` (Standard 365, `0` = nie löschen): siehe Datenschutz

## Datenschutz

Audio und Text gehen an OpenAI (Spracherkennung, Antworten, Sprachausgabe). Aufnahmen werden
nicht gespeichert, nur Transkripte, Zusammenfassungen und Erinnerungen in der lokalen
SQLite-Datenbank. Nach `RETENTION_DAYS` Tagen (Standard 365) löscht der Server stündlich
Gespräche, Elternnotizen, Tagesnotizen, Spielantworten, Verbrauchszahlen und erledigtes Feedback.
Es bleiben das Profil, die Erinnerungen (die Eltern sehen und löschen sie selbst), der Lernstand
der Spiele (sonst finge das Kind nach einer langen Pause von vorn an) und offenes Feedback, aus dem
aber entfernt wird, was das Kind gesagt hat. Für Kinderstimmen (Gesundheitsdaten nach DSGVO
Art. 9) Datenaufbewahrung und Auftragsverarbeitung bei den Anbietern prüfen. Auskunft und Löschen
(DSGVO Art. 15, 17): im Admin-Bereich unter „Alle Daten“.
