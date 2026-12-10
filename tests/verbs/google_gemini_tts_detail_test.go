//go:build detail

package verbs

import (
	"testing"
	"time"

	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

func runGeminiTtsSay(t *testing.T, tag string, stream bool, synth map[string]any) {
	t.Helper()
	verb := V("say", "text", "This voice test is working correctly.", "synthesizer", synth)
	if stream {
		verb["stream"] = true
	}
	runGeminiTtsScript(t, tag, []string{"voice test", "working correctly"}, verb)
}

// TestVerb_Say_GeminiTts_Detail — the matrix around the 3.8 path: the
// lite model, Vertex regions, a style prompt, the legacy Cloud TTS Gemini
// model, and standard / Chirp HD voices on a credential without a model.
//
// Steps (per subtest):
//  1. script-say
//  2. place-ws-call
//  3. answer-record-and-wait-end
//  4. assert-audio-duration
//  5. assert-transcript-ordered
func TestVerb_Say_GeminiTts_Detail(t *testing.T) {
	if !requireGeminiTts(t) {
		return
	}
	lite := map[string]any{"model": geminiTtsLiteModel}
	cases := []struct {
		name   string
		stream bool
		synth  map[string]any
	}{
		{"lite", false, geminiTtsSynth(geminiTtsLabel, geminiTtsVoice, lite)},
		{"lite-stream", true, geminiTtsSynth(geminiTtsLabel, geminiTtsVoice, lite)},
		{"location-us", false, geminiTtsSynth(geminiTtsLabel, geminiTtsVoice, map[string]any{"location": "us"})},
		{"location-us-stream", true, geminiTtsSynth(geminiTtsLabel, geminiTtsVoice, map[string]any{"location": "us"})},
		{"location-eu-stream", true, geminiTtsSynth(geminiTtsLabel, geminiTtsVoice, map[string]any{"location": "eu"})},
		{"prompt", false, geminiTtsSynth(geminiTtsLabel, geminiTtsVoice,
			map[string]any{"prompt": "Say this in a calm, friendly tone."})},
		{"legacy-25", false, geminiTtsSynth(geminiTtsLabel, geminiTtsVoice, map[string]any{"model": "gemini-2.5-flash-tts"})},
		{"legacy-25-stream", true, geminiTtsSynth(geminiTtsLabel, geminiTtsVoice, map[string]any{"model": "gemini-2.5-flash-tts"})},
		{"standard", false, geminiTtsSynth(geminiTtsPlainLabel, "en-US-Standard-C", nil)},
		{"standard-stream", true, geminiTtsSynth(geminiTtsPlainLabel, "en-US-Standard-C", nil)},
		{"chirp-hd-stream", true, geminiTtsSynth(geminiTtsPlainLabel, "en-US-Chirp3-HD-Kore", nil)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runGeminiTtsSay(t, "say-gemini-tts-"+c.name, c.stream, c.synth)
		})
	}
}

// TestVerb_Say_GeminiTts38_Cached — the same one-shot text twice; the second
// render is served from the TTS cache (check "served from cache true" in the
// feature-server log), and both turns must be heard.
//
// Steps:
//  1. script-say
//  2. place-ws-call
//  3. answer-record-and-wait-end
//  4. assert-audio-duration
//  5. assert-transcript-ordered
func TestVerb_Say_GeminiTts38_Cached(t *testing.T) {
	if !requireGeminiTts(t) {
		return
	}
	ctx := WithTimeout(t, 60*time.Second)
	uas := claimUAS(t, ctx)
	_, sess := claimSession(t)
	synth := geminiTtsSynth(geminiTtsLabel, geminiTtsVoice, nil)
	text := "Your gemini cache test is complete."

	s := Step(t, "script-say")
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{
		V("say", "text", text, "synthesizer", synth),
		V("pause", "length", 2),
		V("say", "text", text, "synthesizer", synth),
		V("hangup"),
	}))
	s.Done()

	s = Step(t, "place-ws-call")
	call := placeWSCallTo(ctx, t, uas, sess, withTimeLimit(60))
	s.Done()

	s = Step(t, "answer-record-and-wait-end")
	wav := AnswerRecordAndWaitEnded(s, ctx, call, WithRecord("say-gemini-tts-38-cached"), WithSilence())
	s.Done()

	s = Step(t, "assert-audio-duration")
	AssertAudioDuration(s, call, 3*time.Second, 25*time.Second, "say-gemini-tts-38-cached")
	s.Done()

	if wav != "" {
		s = Step(t, "assert-transcript-ordered")
		AssertTranscriptContainsInOrder(s, ctx, wav, "test is complete", "test is complete")
		s.Done()
	}
}
