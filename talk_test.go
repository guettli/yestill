package main

import "testing"

func TestCutSentence(t *testing.T) {
	cases := []struct {
		in, sentence, rest string
		ok                 bool
	}{
		{"Oh, ein Ball! Welche", "Oh, ein Ball!", " Welche", true},
		{"Was magst du? ", "Was magst du?", " ", true},
		{"Noch nicht fertig", "", "Noch nicht fertig", false},
		{"Ende.", "", "Ende.", false}, // no whitespace yet: wait for more text
	}
	for _, c := range cases {
		s, rest, ok := cutSentence(c.in)
		if s != c.sentence || rest != c.rest || ok != c.ok {
			t.Errorf("cutSentence(%q) = %q, %q, %v", c.in, s, rest, ok)
		}
	}
}
