package main

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The model starts each answer with a picture marker like [[🐶|Hund]]: an emoji for the main
// concrete thing being talked about and the written word. The child sees both big on screen
// (visual support; whole-word reading supports speech in children with Down syndrome).
// The marker is never spoken.

type picture struct {
	Emoji string
	Word  string
}

func (p *picture) marker() string {
	return "[[" + p.Emoji + "|" + p.Word + "]]"
}

var markerRe = regexp.MustCompile(`\[\[([^\[\]|:]{1,24})\|([^\[\]|]{1,40})\]\]`)

func parseMarker(s string) *picture {
	m := markerRe.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	p := &picture{Emoji: strings.TrimSpace(m[1]), Word: strings.TrimSpace(m[2])}
	if p.Emoji == "" || p.Word == "" {
		return nil
	}
	return p
}

// unclearRe is the marker the model adds when it did not understand the child.
var unclearRe = regexp.MustCompile(`(?i)\[\[\s*unklar\s*\]\]`)

// alertRe is the marker the model adds when the parents should know about something the child
// said (pain, fear, someone hurting it, wanting to go home).
var alertRe = regexp.MustCompile(`(?i)\[\[\s*eltern\s*\]\]`)

// stripMarkers removes any picture, choice and unclear markers (also misplaced ones) so they are never spoken.
func stripMarkers(s string) string {
	s = alertRe.ReplaceAllString(unclearRe.ReplaceAllString(choicesRe.ReplaceAllString(s, ""), ""), "")
	return strings.TrimSpace(markerRe.ReplaceAllString(s, ""))
}

// markerFilter takes the streamed answer and separates a leading picture marker from the text.
type markerFilter struct {
	buf     strings.Builder
	decided bool
	pic     *picture
	unclear bool // the answer started with [[unklar]]
	alert   bool // the answer started with [[eltern]]
}

// feed returns text that is ready to be spoken; it holds back the beginning until it knows
// whether the answer starts with a marker.
func (f *markerFilter) feed(text string) string {
	if f.decided {
		return text
	}
	f.buf.WriteString(text)
	head := strings.TrimLeftFunc(f.buf.String(), func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' })
	if utf8.RuneCountInString(head) < 2 {
		return ""
	}
	for _, flag := range []struct {
		re  *regexp.Regexp
		set *bool
	}{{unclearRe, &f.unclear}, {alertRe, &f.alert}} {
		if loc := flag.re.FindStringIndex(head); loc != nil && loc[0] == 0 {
			// Not a picture marker: note it, drop it and keep looking for the picture marker.
			*flag.set = true
			rest := head[loc[1]:]
			f.buf.Reset()
			return f.feed(rest)
		}
	}
	if !strings.HasPrefix(head, "[[") || strings.HasPrefix(head, "[[wahl:") {
		// No leading picture marker (a choice marker is handled sentence by sentence).
		f.decided = true
		return f.buf.String()
	}
	if end := strings.Index(head, "]]"); end >= 0 {
		f.decided = true
		f.pic = parseMarker(head[:end+2])
		return head[end+2:]
	}
	if utf8.RuneCountInString(head) > 80 {
		// Not a valid marker after all.
		f.decided = true
		return f.buf.String()
	}
	return ""
}

// flush returns anything still held back at the end of the stream.
func (f *markerFilter) flush() string {
	if f.decided {
		return ""
	}
	f.decided = true
	return f.buf.String()
}

// For an either-or question the model adds a choice marker like [[wahl:🐘|Elefant;🐭|Maus]].
// The child can answer by speaking or by tapping one of the pictures (supports speech, like AAC).

var choicesRe = regexp.MustCompile(`\[\[wahl:([^\[\]]{1,160})\]\]`)

func parseChoices(s string) []picture {
	m := choicesRe.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	var out []picture
	for _, part := range strings.Split(m[1], ";") {
		if p := parseMarker("[[" + strings.TrimSpace(part) + "]]"); p != nil && validTap(p.Word) {
			out = append(out, *p)
		}
	}
	if len(out) < 2 || len(out) > 3 {
		return nil
	}
	return out
}

func choicesMarker(cs []picture) string {
	parts := make([]string, len(cs))
	for i, c := range cs {
		parts[i] = c.Emoji + "|" + c.Word
	}
	return "[[wahl:" + strings.Join(parts, ";") + "]]"
}
