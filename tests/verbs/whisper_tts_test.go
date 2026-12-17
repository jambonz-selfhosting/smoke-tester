// OpenAI TTS (vendor whisper) on gpt-realtime-2.1-mini: OpenAI's TTS models
// moved to the Realtime API, so mediajam and speech-utils synthesize over its
// websocket. Every test passes without exercising openai when OPENAI_API_KEY
// is unset.
package verbs

import (
	"strings"
	"testing"
	"time"
)

func requireWhisper(t *testing.T) bool {
	t.Helper()
	if !cfg.HasOpenAI() || whisperLabel == "" {
		t.Log("OPENAI_API_KEY not set — passing without exercising openai tts")
		return false
	}
	return true
}

func whisperSynth(voice string) map[string]any {
	return map[string]any{"vendor": "whisper", "label": whisperLabel, "voice": voice, "language": "en-US"}
}

// TestVerb_SpeechCredential_Whisper — the credential test (speech-utils
// Realtime render) passes on the default model, and fails on a model OpenAI
// does not know, which proves the credential's model reaches OpenAI.
//
// Steps:
//  1. test-credential
//  2. test-credential-bad-model
func TestVerb_SpeechCredential_Whisper(t *testing.T) {
	if !requireWhisper(t) {
		return
	}
	ctx := WithTimeout(t, 45*time.Second)

	s := Step(t, "test-credential")
	if _, err := client.TestAccountSpeechCredentialTTS(ctx, suite.AccountSID, whisperSID); err != nil {
		s.Fatalf("credential test: %v", err)
	}
	s.Done()

	s = Step(t, "test-credential-bad-model")
	_, err := client.TestAccountSpeechCredentialTTS(ctx, suite.AccountSID, whisperBadModel)
	if err == nil || !strings.Contains(err.Error(), "model_not_found") {
		s.Fatalf("bad model: want a model_not_found failure, got %v", err)
	}
	s.Done()
}

// TestVerb_Say_Whisper — one-shot say over the Realtime API.
//
// Steps:
//  1. place-call
//  2. answer-record-and-wait-end
//  3. assert-audio-duration
//  4. assert-transcript
func TestVerb_Say_Whisper(t *testing.T) {
	if !requireWhisper(t) {
		return
	}
	runSay(t, sayOpts{
		ctxTimeout: 30 * time.Second,
		tag:        "say-whisper",
		minDur:     1 * time.Second,
		maxDur:     9 * time.Second,
		verb: V("say", "text", "This voice test is working correctly.",
			"synthesizer", whisperSynth("marin")),
		wantWords: []string{"voice test", "working correctly"},
	})
}
