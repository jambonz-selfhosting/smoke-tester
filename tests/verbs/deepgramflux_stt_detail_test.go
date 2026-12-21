//go:build detail

package verbs

import (
	"testing"
	"time"
)

// TestVerb_Gather_Speech_Deepgramflux_EnglishV15 — the English v1.5 model
// transcribes. It refuses language hints, so none may be sent.
//
// Steps:
//   - provision-stt-credential
//   - script-gather-speech-deepgramflux
//   - place-call
//   - answer-and-silence
//   - wait-for-recognizer
//   - send-wav
//   - wait-action-gather-callback
//   - assert-transcript
func TestVerb_Gather_Speech_Deepgramflux_EnglishV15(t *testing.T) {
	ctx := WithTimeout(t, 3*time.Minute)
	r := fluxGather(t, ctx, fluxEnglishV15, "en-US", resolveFixture(t, speechWAV))
	assertHits(t, r.Transcript, 2, "sun", "shining")
}

// TestVerb_Gather_Speech_Deepgramflux_ChineseHint — Flux refuses a bare zh, so
// zh-CN must reach it with its region. The English clip keeps the test on the
// hint, not on Mandarin accuracy.
//
// Steps:
//   - provision-stt-credential
//   - script-gather-speech-deepgramflux
//   - place-call
//   - answer-and-silence
//   - wait-for-recognizer
//   - send-wav
//   - wait-action-gather-callback
//   - assert-language-hint
func TestVerb_Gather_Speech_Deepgramflux_ChineseHint(t *testing.T) {
	ctx := WithTimeout(t, 3*time.Minute)
	r := fluxGather(t, ctx, fluxMultiV15, "zh-CN", resolveFixture(t, speechWAV))
	assertFluxHint(t, r, "zh-CN")
}

// TestVerb_Gather_Speech_Deepgramflux_UnknownModel — Flux refuses an unknown
// version, which proves the model on the verb is the one that reaches it. A
// refused connection reaches the actionHook as reason timeout, not error.
//
// Steps:
//   - provision-stt-credential
//   - script-gather-speech-deepgramflux
//   - place-call
//   - answer-and-silence
//   - wait-for-recognizer
//   - send-wav
//   - wait-action-gather-callback
//   - assert-unknown-model-rejected
func TestVerb_Gather_Speech_Deepgramflux_UnknownModel(t *testing.T) {
	const unknown = "flux-general-en-v9.9"
	ctx := WithTimeout(t, 3*time.Minute)
	r := fluxGather(t, ctx, unknown, "en-US", resolveFixture(t, speechWAV))

	s := Step(t, "assert-unknown-model-rejected")
	if r.Reason == "speechDetected" || r.Transcript != "" {
		s.Errorf("want no transcript, got reason=%q details=%q transcript=%q", r.Reason, r.Details, r.Transcript)
	}
	s.Done()
}
