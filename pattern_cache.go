package main

import (
	"fmt"
	"regexp"
	"sync"
)

var fullPatterns sync.Map
var earlyPatterns sync.Map

type fullPattern struct {
	pattern     *regexp.Regexp
	first, tail string
}

func templateOf(d dialogue) string {
	if d.Template != "" {
		return d.Template
	}
	return d.Text
}
func patternFor(d dialogue) (*regexp.Regexp, string, string) {
	key := templateOf(d)
	if v, ok := fullPatterns.Load(key); ok {
		p := v.(fullPattern)
		return p.pattern, p.first, p.tail
	}
	r, f, t := buildPatternFor(d)
	fullPatterns.Store(key, fullPattern{r, f, t})
	return r, f, t
}
func earlyPattern(d dialogue, count int) *regexp.Regexp {
	template := templateOf(d)
	key := fmt.Sprintf("%d:%s", count, template)
	if v, ok := earlyPatterns.Load(key); ok {
		return v.(*regexp.Regexp)
	}
	parts := placeholder.Split(template, -1)
	pattern := "^.{0,80}?"
	left := count
	for j, part := range parts {
		r := []rune(norm(part))
		take := min(left, len(r))
		pattern += regexp.QuoteMeta(string(r[:take]))
		left -= take
		if left == 0 {
			break
		}
		if j < len(parts)-1 {
			pattern += ".{0,80}?"
		}
	}
	if left > 0 {
		return nil
	}
	compiled := regexp.MustCompile(pattern)
	earlyPatterns.Store(key, compiled)
	return compiled
}
