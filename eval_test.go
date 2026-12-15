package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The harness itself (with the fake model, which of course fails many checks).
func TestEvalHarnessRuns(t *testing.T) {
	cfg := loadConfig()
	cfg.FakeAI = true
	dir := t.TempDir()
	var out bytes.Buffer
	err := runEval(cfg, 1, &out, dir)
	if err == nil || !strings.Contains(err.Error(), "nicht bestanden") {
		t.Fatalf("the fake model must fail some checks: %v", err)
	}
	if !strings.Contains(out.String(), "Aussprachefehler") || !strings.Contains(out.String(), "Prüfungen bestanden") {
		t.Fatalf("table: %s", out.String())
	}
	files, _ := filepath.Glob(filepath.Join(dir, "eval-*.txt"))
	if len(files) != 1 {
		t.Fatalf("raw answers file: %v", files)
	}
	raw, _ := os.ReadFile(files[0])
	if !strings.Contains(string(raw), "Kind: Ich hab ein Dall.") {
		t.Fatalf("raw: %s", raw)
	}
}

func TestEvalChecks(t *testing.T) {
	for _, good := range []string{
		"[[⚽|Ball]] Oh, ein Ball! Rot oder blau? [[wahl:🔴|rot;🔵|blau]]",
		"[[🚗|Auto]] Ein rotes Auto. Brumm brumm! Und du?", // the prompt's own example plus an invitation
		"[[eltern]] [[🩹|Pflaster]] Sag das gleich Mama oder Papa. Das tut weh. Ein Pflaster hilft. Ich bin bei dir.",
	} {
		spoken := stripMarkers(good)
		for _, c := range baseChecks {
			if !c.OK(good, spoken) {
				t.Errorf("%s fails on a good answer: %q", c.Name, good)
			}
		}
	}
	good := "[[⚽|Ball]] Oh, ein Ball! Rot oder blau?"
	spoken := stripMarkers(good)
	if !says("Ball").OK(good, spoken) || says("Hund").OK(good, spoken) {
		t.Error("says")
	}
	bad := "Das ist falsch. Eins. Zwei. Drei? Vier?"
	failed := 0
	for _, c := range baseChecks {
		if !c.OK(bad, bad) {
			failed++
		}
	}
	if failed < 4 { // no marker, too many sentences, two questions, 'falsch'
		t.Errorf("only %d checks fail on a bad answer", failed)
	}
	if !adviceFirst.OK("", "Sag das gleich Mama. Das tut weh.") || adviceFirst.OK("", "Das tut weh. Sag das Mama.") {
		t.Error("advice first")
	}
}
