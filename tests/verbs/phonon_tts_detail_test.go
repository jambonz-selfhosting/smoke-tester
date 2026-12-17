//go:build detail

package verbs

import (
	"strings"
	"testing"
	"time"
)

// TestVerb_Say_Phonon_CachedReplay — the same prompt twice on one call: the
// second say plays the cache file the first one wrote (raw 24 kHz). The pause
// lets the async cache write land before the second lookup.
//
// Steps:
//  1. script-say
//  2. place-ws-call
//  3. answer-record-and-wait-end
//  4. assert-audio-duration
//  5. assert-transcript-ordered
func TestVerb_Say_Phonon_CachedReplay(t *testing.T) {
	vendorExtra(t)
	if !requirePhonon(t) {
		return
	}
	t.Parallel()
	synth := phononSynth(cfg.PhononVoiceID, nil)
	text := "Your table for four is confirmed for tonight."
	runPhononScript(t, "say-phonon-cache", 4*time.Second, 18*time.Second,
		[]string{"confirmed", "confirmed"},
		V("say", "text", text, "synthesizer", synth),
		V("pause", "length", 2),
		V("say", "text", text, "synthesizer", synth))
}

// TestVerb_Say_Phonon_ApiUri — a verb-level api_uri with a trailing /v1/
// still resolves to the same server.
//
// Steps:
//  1. place-call
//  2. answer-record-and-wait-end
//  3. assert-audio-duration
//  4. assert-transcript
func TestVerb_Say_Phonon_ApiUri(t *testing.T) {
	vendorExtra(t)
	if !requirePhonon(t) {
		return
	}
	t.Parallel()
	runSay(t, sayOpts{
		ctxTimeout: 30 * time.Second,
		tag:        "say-phonon-apiuri",
		minDur:     1 * time.Second,
		maxDur:     12 * time.Second,
		verb: V("say", "text", "The library opens again on Thursday.",
			"synthesizer", phononSynth(cfg.PhononVoiceID,
				map[string]any{"api_uri": strings.TrimRight(cfg.PhononAPIURI, "/") + "/v1/"})),
		wantWords: []string{"library", "thursday"},
	})
}
