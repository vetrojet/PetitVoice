package main

import "time"

const missingGrace = 900 * time.Millisecond
const switchConfirmation = 300 * time.Millisecond

// Match identity is the WAV, not an alias/source row in the catalog.
type playbackState struct {
	lastFile      string
	current       int
	candidate     int
	candidateFile string
	stable        int
	candidateAt   time.Time
	missingAt     time.Time
	missingFrames int
}
type playbackDecision struct {
	play        int
	stopReason  string
	candidateMS int64
}

func newPlaybackState() playbackState { return playbackState{current: -1, candidate: -1} }
func (s *playbackState) interrupt() {
	s.current = -1
	s.candidate = -1
	s.candidateFile = ""
	s.stable = 0
	s.missingAt = time.Time{}
	s.missingFrames = 0
}
func (s *playbackState) replay() { s.interrupt(); s.lastFile = "" }
func (s *playbackState) observe(found int, speakerVisible bool, now time.Time) playbackDecision {
	result := playbackDecision{play: -1}
	if found < 0 {
		s.candidate = -1
		s.candidateFile = ""
		s.stable = 0
		if s.missingAt.IsZero() {
			s.missingAt = now
		}
		s.missingFrames++
		if s.missingFrames >= 4 && now.Sub(s.missingAt) >= missingGrace {
			if s.current >= 0 {
				result.stopReason = "dialogue_absent_confirmed"
				s.current = -1
			}
			if !speakerVisible {
				s.lastFile = ""
			}
		}
		return result
	}
	s.missingAt = time.Time{}
	s.missingFrames = 0
	file := entries[found].File
	if file == s.lastFile {
		s.candidate = -1
		s.candidateFile = ""
		s.stable = 0
		return result
	}
	if file == s.candidateFile {
		s.stable++
	} else {
		s.candidate = found
		s.candidateFile = file
		s.candidateAt = now
		s.stable = 1
	}
	confirmed := s.stable >= 2
	if s.lastFile != "" {
		confirmed = s.stable >= 3 && now.Sub(s.candidateAt) >= switchConfirmation
	}
	if confirmed {
		result.play = found
		result.candidateMS = now.Sub(s.candidateAt).Milliseconds()
		if s.current >= 0 {
			result.stopReason = "different_dialogue_confirmed"
		}
		s.current = found
		s.lastFile = file
		s.candidate = -1
		s.candidateFile = ""
		s.stable = 0
	}
	return result
}

// Losing just the speaker label must not reset an otherwise unchanged line.
// This only retains the already selected WAV; it cannot start an unknown speaker.
func retainCurrentWithoutSpeaker(text string, current int) bool {
	if current < 0 || current >= len(entries) {
		return false
	}
	s := norm(text)
	if s == "" || len([]rune(s)) < 16 {
		return false
	}
	pattern, _, _ := patternFor(entries[current])
	return pattern.MatchString(s)
}
