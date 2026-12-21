package main

import (
	"strings"
	"testing"
	"time"
)

// The report shows the target words of "Was ist das?": said and recognised, or only tapped.
func TestReportTargetWordsInNamingGame(t *testing.T) {
	now := time.Now()
	g := func(key, choice string, correct bool) gameLogLine {
		return gameLogLine{ts: now, key: key, choice: choice, correct: correct}
	}
	games := []gameLogLine{
		g("benennen:1:Ball", "🎤 Ball („Ball“)", true), // said
		g("benennen:1:Schuh", "💡 Schuh", true),        // tapped after the help
		g("benennen:1:Kuh", "Pferd", false),           // missed
		g("benennen:1:Hund", "🎤 Hund („Hund“)", true), // said, but not a target word
		g("hoeren:1:Ball", "Ball", true),              // another game
		g("hoeren:1:Pferd", "Pferd", true),            // a target word only heard: neither said nor not said
		g("benennen:1:Ball", "🎤 Ball („Ball“)", true), // twice: listed once
		g("benennen:1:Ball", "Ball", true),            // also tapped once: still only "said"
	}
	rep := buildReport(nil, games, nil, nil, "Ball\nSchuhe anziehen\nKühe\nPferd", now, now)
	if len(rep) != 1 {
		t.Fatalf("days: %d", len(rep))
	}
	d := rep[0]
	if strings.Join(d.GameTargetSaid, ",") != "Ball" || strings.Join(d.GameTargetNotSaid, ",") != "Schuh,Kuh" {
		t.Fatalf("said %v, not said %v", d.GameTargetSaid, d.GameTargetNotSaid)
	}
	if empty := buildReport(nil, nil, nil, nil, "", now, now)[0]; empty.GameTargetSaid == nil || empty.GameTargetNotSaid == nil {
		t.Error("empty lists must be [] in JSON, not null")
	}
}
