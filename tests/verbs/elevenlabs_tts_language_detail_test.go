//go:build detail

package verbs

import (
	"testing"
	"time"

	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

// TestVerb_Say_ElevenlabsLanguageCode — options.language_code reaches
// ElevenLabs on say and on streaming, and without it the model auto-detects
// as before. ElevenLabs refuses a code the model does not accept, so an
// explicit bad code proves the code is forwarded (the call stays silent).
//
// Steps (per case subtest):
//  1. script-say
//  2. place-ws-call
//  3. answer-record-and-wait-end
//  4. assert-audio
func TestVerb_Say_ElevenlabsLanguageCode(t *testing.T) {
	requireElevenlabs(t)
	const ca = "Bon dia, la síntesi de veu funciona correctament."
	const es = "Buenos días, la síntesis de voz funciona correctamente."
	cases := []struct {
		name, model, language, code, text string
		stream, spoken                    bool
	}{
		{"say-explicit-ca", "eleven_v4_turbo", "ca-ES", "ca", ca, false, true},
		// a region on the explicit code is stripped
		{"say-explicit-ca-ES", "eleven_v4_turbo", "ca-ES", "ca-ES", ca, false, true},
		{"say-no-code", "eleven_multilingual_v2", "ca-ES", "", ca, false, true},
		{"say-bad-code", "eleven_v4_turbo", "ca-ES", "xx", ca, false, false},
		// "es-ES" closes stream-input with 1008; the bare "es" is accepted
		{"stream-turbo-v2-5-es", "eleven_turbo_v2_5", "es-ES", "", es, true, true},
		{"stream-no-code", "eleven_multilingual_v2", "ca-ES", "", ca, true, true},
		{"stream-explicit-es-ES", "eleven_flash_v2_5", "en-US", "es-ES", es, true, true},
		{"stream-bad-code", "eleven_flash_v2_5", "es-ES", "xx", es, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := WithTimeout(t, 30*time.Second)
			uas := claimUAS(t, ctx)
			_, sess := claimSession(t)

			s := Step(t, "script-say")
			synth := elevenlabsSynth(c.model)
			synth["language"] = c.language
			if c.code != "" {
				synth["options"].(map[string]any)["language_code"] = c.code
			}
			sess.ScriptCallHook(WithWarmupScript(webhook.Script{
				// cache off: its key ignores options, so one case would answer another
				V("say", "text", c.text, "stream", c.stream, "synthesizer", synth, "disableTtsCache", true),
				V("pause", "length", 1),
				V("hangup"),
			}))
			s.Done()

			s = Step(t, "place-ws-call")
			call := placeWSCallTo(ctx, t, uas, sess, withTimeLimit(30))
			s.Done()

			s = Step(t, "answer-record-and-wait-end")
			AnswerRecordAndWaitEnded(s, ctx, call, WithRecord(c.name), WithSilence())
			s.Done()

			s = Step(t, "assert-audio")
			s.Logf("%s: duration=%s rms=%.1f", c.name, call.AudioDuration(), call.RMS())
			if c.spoken {
				AssertAudioDuration(s, call, 1*time.Second, 15*time.Second, c.name)
			} else if call.RMS() >= 50 {
				s.Errorf("%s: speech played although ElevenLabs must refuse language_code %q (rms=%.1f)",
					c.name, c.code, call.RMS())
			}
			s.Done()
		})
	}
}
