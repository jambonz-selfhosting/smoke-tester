// Phonon TTS: self-hosted Gradium Phonon behind ptts-openai-server, HTTP only,
// so mediajam POSTs each sentence to /v1/audio/speech (raw pcm 24 kHz) and
// serves one-shot say the same way. Every test passes without exercising
// phonon when PHONON_API_URI is unset.
package verbs

import (
	"testing"
	"time"

	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

// requirePhonon logs and reports false when the server URL is unset; callers return.
func requirePhonon(t *testing.T) bool {
	t.Helper()
	if !cfg.HasPhonon() || phononLabel == "" {
		t.Log("PHONON_API_URI not set — passing without exercising phonon")
		return false
	}
	return true
}

func phononSynth(voice string, options map[string]any) map[string]any {
	s := map[string]any{
		"vendor":   "phonon",
		"label":    phononLabel,
		"voice":    voice,
		"language": "en-US",
	}
	if options != nil {
		s["options"] = options
	}
	return s
}

// TestVerb_SpeechCredential_Phonon — the api-server's credential test
// (synthAudio with the cache off) passes for the provisioned server.
//
// Steps:
//  1. test-credential
func TestVerb_SpeechCredential_Phonon(t *testing.T) {
	if !requirePhonon(t) {
		return
	}
	t.Parallel()
	ctx := WithTimeout(t, 30*time.Second)

	s := Step(t, "test-credential")
	if _, err := client.TestAccountSpeechCredentialTTS(ctx, suite.AccountSID, phononSID); err != nil {
		s.Fatalf("credential test: %v", err)
	}
	s.Done()
}

// TestVerb_Say_Phonon — one-shot say on the configured voice.
//
// Steps:
//  1. place-call
//  2. answer-record-and-wait-end
//  3. assert-audio-duration
//  4. assert-transcript
func TestVerb_Say_Phonon(t *testing.T) {
	if !requirePhonon(t) {
		return
	}
	t.Parallel()
	runSay(t, sayOpts{
		ctxTimeout: 30 * time.Second,
		tag:        "say-phonon",
		minDur:     1 * time.Second,
		maxDur:     9 * time.Second,
		verb: V("say", "text", "This voice test is working correctly.",
			"synthesizer", phononSynth(cfg.PhononVoiceID, nil)),
		wantWords: []string{"voice test", "working correctly"},
	})
}

// runPhononScript runs the says then hangs up; wantOrdered, when set, must
// appear in the transcript in that order.
func runPhononScript(t *testing.T, tag string, minDur, maxDur time.Duration, wantOrdered []string, says ...map[string]any) {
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
	AssertAudioDuration(s, call, minDur, maxDur, tag)
	s.Done()

	if wav != "" && len(wantOrdered) > 0 {
		s = Step(t, "assert-transcript-ordered")
		AssertTranscriptContainsInOrder(s, ctx, wav, wantOrdered...)
		s.Done()
	}
}
