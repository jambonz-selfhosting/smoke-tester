// Gemini TTS on google: the 3.8 models are served only by Vertex AI, so
// speech-utils (one-shot say) and mediajam (streaming) call Vertex
// generateContent; older Gemini models stay on Cloud TTS. Every test passes
// without exercising gemini when GEMINI_KEYFILE is unset.
package verbs

import (
	"strings"
	"testing"
	"time"

	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

const (
	geminiTtsModel     = "gemini-3.8-flash-tts"
	geminiTtsLiteModel = "gemini-3.8-flash-lite-tts"
	geminiTtsVoice     = "Kore"
)

func requireGeminiTts(t *testing.T) bool {
	t.Helper()
	if !cfg.HasGeminiStt() || geminiTtsLabel == "" {
		t.Log("GEMINI_KEYFILE not set — passing without exercising gemini tts")
		return false
	}
	return true
}

func geminiTtsSynth(label, voice string, options map[string]any) map[string]any {
	s := map[string]any{"vendor": "google", "label": label, "voice": voice, "language": "en-US"}
	if options != nil {
		s["options"] = options
	}
	return s
}

// TestVerb_SpeechCredential_GeminiTts — the credential test synthesizes on
// the credential's 3.8 model, and fails on a model Vertex does not know,
// which proves the model reaches Vertex.
//
// Steps:
//  1. test-credential
//  2. test-credential-bad-model
func TestVerb_SpeechCredential_GeminiTts(t *testing.T) {
	if !requireGeminiTts(t) {
		return
	}
	ctx := WithTimeout(t, 45*time.Second)

	s := Step(t, "test-credential")
	if _, err := client.TestAccountSpeechCredentialTTS(ctx, suite.AccountSID, geminiTtsSID); err != nil {
		s.Fatalf("credential test: %v", err)
	}
	s.Done()

	s = Step(t, "test-credential-bad-model")
	_, err := client.TestAccountSpeechCredentialTTS(ctx, suite.AccountSID, geminiTtsBadSID)
	if err == nil || !strings.Contains(err.Error(), "404") {
		s.Fatalf("bad model: want a 404 failure, got %v", err)
	}
	s.Done()
}

// TestVerb_Say_GeminiTts38 — one-shot say on the credential's 3.8 model.
//
// Steps:
//  1. place-call
//  2. answer-record-and-wait-end
//  3. assert-audio-duration
//  4. assert-transcript
func TestVerb_Say_GeminiTts38(t *testing.T) {
	if !requireGeminiTts(t) {
		return
	}
	runSay(t, sayOpts{
		ctxTimeout: 45 * time.Second,
		tag:        "say-gemini-tts-38",
		minDur:     1 * time.Second,
		maxDur:     12 * time.Second,
		verb: V("say", "text", "This voice test is working correctly.",
			"synthesizer", geminiTtsSynth(geminiTtsLabel, geminiTtsVoice, nil)),
		wantWords: []string{"voice test", "working correctly"},
	})
}

// runGeminiTtsScript plays the says on a websocket-API call, which streaming
// say requires.
func runGeminiTtsScript(t *testing.T, tag string, wantOrdered []string, says ...map[string]any) {
	t.Helper()
	ctx := WithTimeout(t, 45*time.Second)
	uas := claimUAS(t, ctx)
	_, sess := claimSession(t)

	s := Step(t, "script-say")
	script := webhook.Script{}
	for _, v := range says {
		script = append(script, v)
	}
	sess.ScriptCallHook(WithWarmupScript(append(script, V("hangup"))))
	s.Done()

	s = Step(t, "place-ws-call")
	call := placeWSCallTo(ctx, t, uas, sess, withTimeLimit(45))
	s.Done()

	s = Step(t, "answer-record-and-wait-end")
	wav := AnswerRecordAndWaitEnded(s, ctx, call, WithRecord(tag), WithSilence())
	s.Done()

	s = Step(t, "assert-audio-duration")
	AssertAudioDuration(s, call, 1*time.Second, 12*time.Second, tag)
	s.Done()

	if wav != "" && len(wantOrdered) > 0 {
		s = Step(t, "assert-transcript-ordered")
		AssertTranscriptContainsInOrder(s, ctx, wav, wantOrdered...)
		s.Done()
	}
}

// TestVerb_Say_Stream_GeminiTts38 — streaming say on the 3.8 model.
//
// Steps:
//  1. script-say
//  2. place-ws-call
//  3. answer-record-and-wait-end
//  4. assert-audio-duration
//  5. assert-transcript-ordered
func TestVerb_Say_Stream_GeminiTts38(t *testing.T) {
	if !requireGeminiTts(t) {
		return
	}
	runGeminiTtsScript(t, "say-stream-gemini-tts-38", []string{"voice test", "working correctly"},
		V("say", "text", "This voice test is working correctly.", "stream", true,
			"synthesizer", geminiTtsSynth(geminiTtsLabel, geminiTtsVoice, nil)))
}
