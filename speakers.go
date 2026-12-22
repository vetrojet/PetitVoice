package main

import "strings"

func speakerOf(d dialogue) string {
	if d.Character != "" {
		return d.Character
	}
	return "Мобай"
}
func dialogueBody(text string) (string, string, bool) {
	s := norm(text)
	best := -1
	name := ""
	seen := map[string]bool{}
	for _, d := range entries {
		speaker := speakerOf(d)
		if seen[speaker] {
			continue
		}
		seen[speaker] = true
		if pos := strings.Index(s, norm(speaker)); pos >= 0 && (best < 0 || pos < best) {
			best = pos
			name = speaker
		}
	}
	if best < 0 {
		return "", "", false
	}
	return s[best+len(norm(name)):], name, true
}
