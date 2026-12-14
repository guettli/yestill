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

var markerRe = regexp.MustCompile(`\[\[([^\[\]|]{1,24})\|([^\[\]|]{1,40})\]\]`)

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

// stripMarkers removes any markers (also misplaced ones) so they are never spoken.
func stripMarkers(s string) string {
	return strings.TrimSpace(markerRe.ReplaceAllString(s, ""))
}

// markerFilter takes the streamed answer and separates a leading picture marker from the text.
type markerFilter struct {
	buf     strings.Builder
	decided bool
	pic     *picture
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
	if !strings.HasPrefix(head, "[[") {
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
