# yestill – Sprechfreund

*Yes, you can speak, Till.*

Ein Gesprächspartner zum Sprechen-Üben für Kinder, z. B. mit Down-Syndrom.
Das Kind drückt einen großen Knopf, erzählt etwas, und eine KI antwortet lebendig und
passend zu dem, was es gesagt hat. Undeutliche Wörter werden nicht korrigiert, sondern
in der Antwort beiläufig richtig vorgesprochen.

Web-App, kein App-Store. Ein Go-Binary, SQLite, Passkey-Anmeldung, Freischaltung durch Admin.

## Ablauf pro Gesprächsrunde

```
Browser (MediaRecorder, Pausenerkennung)
  └─ POST /api/turn (Audio)
       ├─ Speech-to-Text  (OpenAI gpt-4o-transcribe, Profil als Hinweis für Namen)
       ├─ Claude          (Streaming, System-Prompt + Profil des Kindes + Gesprächsverlauf)
       ├─ Satzweise Text-to-Speech (OpenAI gpt-4o-mini-tts, parallel, Reihenfolge bleibt)
       └─ NDJSON-Stream zurück: erster Satz spielt, während der Rest noch erzeugt wird
```

## Starten

```bash
cp .env.example .env   # Keys eintragen
set -a; . ./.env; set +a
go run .
```

Dann <http://localhost:8080> öffnen. **Der erste registrierte Benutzer wird Admin** und ist sofort
freigeschaltet. Alle weiteren warten, bis ein Admin sie unter `/admin.html` freischaltet.

Im Admin-Bereich pro Kind ein **Profil** pflegen (Familie, Haustiere, Lieblingsthemen, was es
gerade übt, was heute passiert ist). Das macht die Antworten konkret und persönlich.

Ohne API-Keys ausprobieren: `FAKE_AI=1 go run .` – dann antworten Fake-Spracherkennung und
Fake-KI, und statt einer Stimme kommt ein kurzer Piepton.

## Tests

```bash
go test -race ./...                 # Handler-Tests mit Fake-KI
cd e2e && npm ci && npx playwright install chromium && npx playwright test
```

Die E2E-Tests starten den Server mit `FAKE_AI=1` und nutzen einen virtuellen Passkey-Authenticator
und Chromes Fake-Mikrofon. CI führt beides für jeden PR aus.

## Sprachen

Alles Sprachabhängige (Prompt, Stimme, Meldungen) steckt in `lang.go` (`locales`). Jeder Benutzer
hat eine Sprache (`users.lang`, Standard `de-DE`). Eine neue Sprache = ein neuer Eintrag in `locales`.

## Produktion

Passkeys und Mikrofon brauchen HTTPS. Z. B. mit Caddy davor:

```
sprechen.example.de {
    reverse_proxy localhost:8080
}
```

und `RP_ID=sprechen.example.de`, `RP_ORIGIN=https://sprechen.example.de`.

## Einstellungen

Siehe `.env.example`. Wichtig:

- `CLAUDE_MODEL` (Standard `claude-opus-5-5`, Effort `low` für schnelle Antworten)
- `TTS_VOICE` (OpenAI-Stimme, z. B. `coral`, `nova`, `shimmer`)
- `MAX_TURNS_PER_DAY` Kostenbremse pro Benutzer

Auf der Sprech-Seite lässt sich die **Pause bis Ende** (1–5 s) einstellen: So lange darf das Kind
schweigen, bevor die Aufnahme endet. Kinder, die langsam sprechen, brauchen eher 3–4 s.

## Datenschutz

Audio geht an OpenAI (Spracherkennung, Sprachausgabe), Text an Anthropic. Aufnahmen werden
nicht gespeichert, nur das erkannte Transkript in der lokalen SQLite-Datenbank.
Für Kinderstimmen (Gesundheitsdaten nach DSGVO Art. 9) Datenaufbewahrung und
Auftragsverarbeitung bei den Anbietern prüfen.

## Nächste Schritte

- ZIPA (wie in Phoneme Party) im Browser mitlaufen lassen: Laute erkennen, mit der erwarteten
  Lautschrift der gemeinten Wörter vergleichen, Lautfehler im Admin-Bereich auswerten und
  optional als Hinweis an Claude geben („sprich das Wort Ball beiläufig deutlich vor").
- Zusammenfassung vergangener Gespräche ins Profil übernehmen („gestern vom Zoo erzählt").
