// gather with STT vendor "deepgramflux" on the Flux v1.5 models; needs
// DEEPGRAM_API_KEY, which the suite requires.
package verbs

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/jambonz-selfhosting/smoke-tester/internal/provision"
	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

const (
	fluxEnglishV15 = "flux-general-en-v1.5"
	fluxMultiV15   = "flux-general-multi-v1.5"
)

// fluxResult is the speech part of a gather action.
type fluxResult struct {
	Reason     string
	Details    string
	Transcript string
	// Hinted is languages_hinted, Flux's echo of the hints it received
	Hinted []string
	// WordLanguages is the distinct words[].language, sent by multilingual v1.5
	WordLanguages []string
}

// fluxGather runs one gather on deepgramflux with model and language, plays
// wavPath, and returns the action's outcome.
func fluxGather(t *testing.T, ctx context.Context, model, language, wavPath string) fluxResult {
	t.Helper()
	requireWebhook(t)

	s := Step(t, "provision-stt-credential")
	label := provision.Name("deepgramflux-stt")
	client.ManagedAccountSpeechCredential(t, ctx, suite.AccountSID, provision.SpeechCredentialCreate{
		Vendor: "deepgramflux", Label: label, APIKey: cfg.DeepgramAPIKey, UseForSTT: true,
	})
	s.Done()

	uas := claimUAS(t, ctx)
	_, sess := claimSession(t)

	s = Step(t, "script-gather-speech-deepgramflux")
	actionURL := SessionURL(sess, "gather")
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{
		V("gather",
			"input", []any{"speech"},
			"timeout", 15,
			"actionHook", actionURL,
			"recognizer", map[string]any{
				"vendor": "deepgramflux", "label": label, "language": language,
				"deepgramOptions": map[string]any{"model": model},
			}),
		V("pause", "length", 20),
	}))
	SessionAckEmpty(sess, "gather")
	s.Done()

	s = Step(t, "place-call")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(60))
	s.Done()

	s = Step(t, "answer-and-silence")
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	s.Done()

	WaitFor(t, "wait-for-recognizer", RecognizerArmDelayLong)

	s = Step(t, "send-wav")
	if err := call.SendWAV(wavPath); err != nil {
		s.Fatalf("SendWAV(%s): %v", wavPath, err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence (post): %v", err)
	}
	s.Done()

	s = Step(t, "wait-action-gather-callback")
	waitCtx, wcancel := context.WithTimeout(ctx, 45*time.Second)
	defer wcancel()
	cb, err := sess.WaitCallbackFor(waitCtx, "action/gather")
	if err != nil {
		s.Fatalf("WaitCallbackFor action/gather: %v", err)
	}
	s.Logf("action/gather body: %s", string(cb.Body))
	var body struct {
		Reason  string `json:"reason"`
		Details string `json:"details"`
		Speech  struct {
			LanguagesHinted []string `json:"languages_hinted"`
			Vendor          struct {
				Evt struct {
					Words []struct {
						Language string `json:"language"`
					} `json:"words"`
				} `json:"evt"`
			} `json:"vendor"`
		} `json:"speech"`
	}
	if err := json.Unmarshal(cb.Body, &body); err != nil {
		s.Fatalf("decode action/gather body: %v", err)
	}
	s.Done()

	_ = call.Hangup()
	r := fluxResult{
		Reason: body.Reason, Details: body.Details,
		Transcript: extractTranscript(cb), Hinted: body.Speech.LanguagesHinted,
	}
	for _, w := range body.Speech.Vendor.Evt.Words {
		if w.Language != "" && !slices.Contains(r.WordLanguages, w.Language) {
			r.WordLanguages = append(r.WordLanguages, w.Language)
		}
	}
	return r
}

// assertFluxHint asserts Flux received exactly the hint want.
func assertFluxHint(t *testing.T, r fluxResult, want string) {
	t.Helper()
	s := Step(t, "assert-language-hint")
	if !slices.Equal(r.Hinted, []string{want}) {
		s.Errorf("languages_hinted = %v, want [%s] (reason=%q details=%q)", r.Hinted, want, r.Reason, r.Details)
	}
	s.Done()
}

// TestVerb_Gather_Speech_Deepgramflux_MultilingualV15 — Thai, which only v1.5
// supports: the recognizer language th-TH reaches Flux as the hint th, and
// every word is tagged th.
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
//   - assert-language-hint
//   - assert-word-languages
func TestVerb_Gather_Speech_Deepgramflux_MultilingualV15(t *testing.T) {
	ctx := WithTimeout(t, 3*time.Minute)
	r := fluxGather(t, ctx, fluxMultiV15, "th-TH", resolveFixture(t, paxaThaiWAV))
	assertHits(t, r.Transcript, 2, "จอง", "สอง", "พรุ่งนี้")
	assertFluxHint(t, r, "th")

	s := Step(t, "assert-word-languages")
	if !slices.Equal(r.WordLanguages, []string{"th"}) {
		s.Errorf("words[].language = %v, want only th", r.WordLanguages)
	}
	s.Done()
}
