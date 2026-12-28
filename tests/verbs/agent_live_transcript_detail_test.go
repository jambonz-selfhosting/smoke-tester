//go:build detail

package verbs

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jambonz-selfhosting/smoke-tester/internal/provision"
	"github.com/jambonz-selfhosting/smoke-tester/internal/tts"
	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

// liveTranscriptPrompt asks for a reply long enough to watch being spoken.
const liveTranscriptPrompt = "Please repeat exactly the following words: alpha, bravo, charlie, delta."

const liveTranscriptSystem = "Answer every message with exactly this sentence and nothing else: " +
	"The first train leaves at nine in the morning, the second train leaves at noon, " +
	"and the last train of the day leaves at half past eleven in the evening."

// TestVerb_Agent_LiveTranscript_Exact — a TTS vendor with word timing: the
// caller's words arrive while they talk, and the reply as it is spoken, not
// estimated.
func TestVerb_Agent_LiveTranscript_Exact(t *testing.T) {
	t.Parallel()
	requireElevenlabs(t)
	runAgentLiveTranscript(t, agentVerbOpts{TTS: elevenlabsSynth("eleven_flash_v2_5")}, false)
}

// TestVerb_Agent_LiveTranscript_Estimated — Deepgram TTS sends no word timing:
// the same events, flagged as estimated.
func TestVerb_Agent_LiveTranscript_Estimated(t *testing.T) {
	t.Parallel()
	runAgentLiveTranscript(t, agentVerbOpts{}, true)
}

// TestVerb_Agent_LiveTranscript_OptInInterims — vendors that send interim
// results only when asked: the agent asks for them itself, so the recognizers
// here set no `interim`.
//
// Steps:
//  1. provision-stt-credential (modulate only)
//  2. run runAgentLiveTranscript once per vendor, one at a time
func TestVerb_Agent_LiveTranscript_OptInInterims(t *testing.T) {
	requireWebhook(t)
	modulateLabel := ""
	if key := os.Getenv("MODULATE_API_KEY"); key != "" {
		s := Step(t, "provision-stt-credential")
		modulateLabel = provision.Name("modulate-live")
		// not WithTimeout: its watchdog would fail this test while the subtests run
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		client.ManagedAccountSpeechCredential(t, ctx, suite.AccountSID,
			provision.SpeechCredentialCreate{Vendor: "modulate", Label: modulateLabel, APIKey: key, UseForSTT: true})
		cancel()
		s.Done()
	}
	for _, v := range []struct{ vendor, label, turnDetection string }{
		{"modulate", modulateLabel, "jambonz"},
		{"speechmatics", speechmaticsLabel, "jambonz"},
		{"xai", xaiLabel, "jambonz"},
		{"openai", openaiLabel, "jambonz"},
		{"google", geminiLabel, "jambonz"},
		{"azureopenai", azureopenaiLabel, "jambonz"},
		{"giggy", giggyLabel, "jambonz"},
		{"saidwire", saidwireLabel, "jambonz"},
		{"speechmaticsagent", speechmaticsAgentLabel, ""},
		{"gradium", gradiumLabel, ""},
		{"kugelaudio", kugelaudioSttLabel, ""},
		{"mistral", mistralLabel, ""},
		{"sarvam", sarvamLabel, ""},
	} {
		t.Run(v.vendor, func(t *testing.T) {
			if v.label == "" {
				t.Skipf("no %s key", v.vendor)
			}
			runAgentLiveTranscript(t, agentVerbOpts{
				STT:           map[string]any{"vendor": v.vendor, "label": v.label, "language": "en-US"},
				TurnDetection: v.turnDetection,
			}, true)
		})
	}
}

// Steps:
//  1. preflight-skips
//  2. script-agent-verb
//  3. place-call, answer, wait for the recognizer
//  4. send-prompt-wav, collect events until turn_end
//  5. assert-interims — before the final transcript, about our words
//  6. assert-progress — grows word by word, in order, spread over the reply
func runAgentLiveTranscript(t *testing.T, opts agentVerbOpts, wantEstimated bool) {
	requireWebhook(t)
	s := Step(t, "preflight-skips")
	if !agentSkipPreflight(t, s) {
		return
	}
	s.Done()

	ctx := WithTimeout(t, 120*time.Second)
	uas := claimUAS(t, ctx)
	wav, err := tts.EnsureWAV(ctx, "testdata/agent", liveTranscriptPrompt, tts.PromptOptions{Model: "aura-asteria-en"})
	if err != nil {
		t.Fatalf("EnsureWAV: %v", err)
	}
	_, sess := claimSession(t)

	s = Step(t, "script-agent-verb")
	opts.SystemPrompt = liveTranscriptSystem
	opts.LiveTranscript = true
	ScriptAgent(sess, opts)
	s.Done()

	s = Step(t, "place-call")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(90))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	s.Done()
	// the agent starts its recognizer about a second after the answer
	WaitFor(t, "wait-for-stt", RecognizerArmDelayLong)

	s = Step(t, "collect-events")
	if err := call.SendWAV(wav); err != nil {
		s.Fatalf("SendWAV: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	cctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	cbs := WaitCallbacksUntil(cctx, sess, func(c []webhook.Callback) bool {
		return len(findAgentEvents(c, "turn_end")) > 0
	})
	cancel()
	for _, cb := range cbs {
		s.Logf("%s %s %q est=%v", cb.Received.Format("05.000"), cb.String("type"),
			firstNonEmpty(cb.String("transcript"), cb.String("spoken_text")), cb.JSON["spoken_estimated"])
	}
	s.Done()

	s = Step(t, "assert-interims")
	interims := findAgentEvents(cbs, "user_transcript_interim")
	finals := findAgentEvents(cbs, "user_transcript")
	if len(interims) < 2 || len(finals) == 0 {
		s.Fatalf("got %d interims and %d finals: %s", len(interims), len(finals), summarizeEventTypes(cbs))
	}
	if !interims[0].Received.Before(finals[0].Received) {
		s.Errorf("the first interim arrived after the final transcript")
	}
	longest := ""
	for _, cb := range interims {
		if txt := strings.ToLower(cb.String("transcript")); len(txt) > len(longest) {
			longest = txt
		}
	}
	if !strings.Contains(longest, "alpha") || !strings.Contains(longest, "bravo") {
		s.Errorf("interims never carried the caller's words; longest was %q", longest)
	}
	s.Done()

	s = Step(t, "assert-progress")
	progress := findAgentEvents(cbs, "agent_speech_progress")
	if len(progress) < 4 {
		s.Fatalf("got %d agent_speech_progress events: %s", len(progress), summarizeEventTypes(cbs))
	}
	reply := ""
	if r := findAgentEvents(cbs, "llm_response"); len(r) > 0 {
		reply = strings.Join(strings.Fields(r[0].String("response")), " ")
	}
	last := ""
	for _, cb := range progress {
		txt := strings.Join(strings.Fields(cb.String("spoken_text")), " ")
		if est, ok := cb.JSON["spoken_estimated"].(bool); !ok || est != wantEstimated {
			s.Errorf("spoken_estimated = %v, want %v (%q)", cb.JSON["spoken_estimated"], wantEstimated, txt)
		}
		if !strings.HasPrefix(reply, txt) {
			s.Errorf("spoken_text %q is not the start of the reply %q", txt, reply)
		}
		// HTTP POSTs may overtake one another, so only the furthest point matters.
		if len(txt) > len(last) {
			last = txt
		}
	}
	if spread := progress[len(progress)-1].Received.Sub(progress[0].Received); spread < 3*time.Second {
		s.Errorf("progress spans %v; it should follow a reply of several seconds", spread)
	}
	if len(last)*10 < len(reply)*7 {
		s.Errorf("progress stopped at %q of %q", last, reply)
	}
	s.Logf("%d interims, %d progress events, last %q", len(interims), len(progress), last)
	s.Done()

	HangupAndWaitEnded(t, ctx, call)
}

// TestVerb_Agent_LiveTranscript_OffByDefault — an agent that does not set
// liveTranscript gets the usual events of a turn and none of the live ones.
//
// Steps:
//  1. preflight-skips
//  2. script-agent-verb (no liveTranscript)
//  3. place-call, answer, wait for the recognizer
//  4. send-prompt-wav, collect events until turn_end
//  5. assert-no-live-events
func TestVerb_Agent_LiveTranscript_OffByDefault(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	s := Step(t, "preflight-skips")
	if !agentSkipPreflight(t, s) {
		return
	}
	s.Done()

	ctx := WithTimeout(t, 90*time.Second)
	uas := claimUAS(t, ctx)
	wav, err := tts.EnsureWAV(ctx, "testdata/agent", liveTranscriptPrompt, tts.PromptOptions{Model: "aura-asteria-en"})
	if err != nil {
		t.Fatalf("EnsureWAV: %v", err)
	}
	_, sess := claimSession(t)

	s = Step(t, "script-agent-verb")
	ScriptAgent(sess, agentVerbOpts{SystemPrompt: liveTranscriptSystem})
	s.Done()

	s = Step(t, "place-call")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(60))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	s.Done()
	// the agent starts its recognizer about a second after the answer
	WaitFor(t, "wait-for-stt", RecognizerArmDelayLong)

	s = Step(t, "collect-events")
	if err := call.SendWAV(wav); err != nil {
		s.Fatalf("SendWAV: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	cctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	cbs := WaitCallbacksUntil(cctx, sess, func(c []webhook.Callback) bool {
		return len(findAgentEvents(c, "turn_end")) > 0
	})
	cancel()
	s.Done()

	s = Step(t, "assert-no-live-events")
	if len(findAgentEvents(cbs, "user_transcript")) == 0 || len(findAgentEvents(cbs, "turn_end")) == 0 {
		s.Fatalf("the turn did not complete: %s", summarizeEventTypes(cbs))
	}
	for _, typ := range []string{"user_transcript_interim", "agent_speech_progress"} {
		if n := len(findAgentEvents(cbs, typ)); n > 0 {
			s.Errorf("got %d %s events without liveTranscript", n, typ)
		}
	}
	s.Done()

	HangupAndWaitEnded(t, ctx, call)
}

// TestVerb_Agent_BackgroundTranscribeError — a background transcribe whose
// vendor refuses the connection (unknown model) must not take the agent's own
// recognizer, on another vendor, down with it: the agent still hears the caller
// and replies.
//
// Steps:
//  1. preflight-skips
//  2. provision-stt-credential
//  3. script-config-transcribe-then-agent
//  4. place-call, answer, wait for the background transcribe to fail
//  5. send-prompt-wav, wait for turn_end
//  6. assert-agent-heard-caller
func TestVerb_Agent_BackgroundTranscribeError(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	s := Step(t, "preflight-skips")
	if !agentSkipPreflight(t, s) {
		return
	}
	s.Done()

	ctx := WithTimeout(t, 90*time.Second)
	uas := claimUAS(t, ctx)
	wav, err := tts.EnsureWAV(ctx, "testdata/agent", liveTranscriptPrompt, tts.PromptOptions{Model: "aura-asteria-en"})
	if err != nil {
		t.Fatalf("EnsureWAV: %v", err)
	}
	_, sess := claimSession(t)

	s = Step(t, "provision-stt-credential")
	label := provision.Name("deepgramflux-bgerr")
	client.ManagedAccountSpeechCredential(t, ctx, suite.AccountSID, provision.SpeechCredentialCreate{
		Vendor: "deepgramflux", Label: label, APIKey: cfg.DeepgramAPIKey, UseForSTT: true,
	})
	s.Done()

	s = Step(t, "script-config-transcribe-then-agent")
	broken := map[string]any{
		"vendor": "deepgram", "label": deepgramLabel, "language": "en-US",
		"deepgramOptions": map[string]any{"model": "jambonz-invalid-model"},
	}
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{
		V("config", "transcribe", map[string]any{
			"enable":            true,
			"transcriptionHook": SessionURL(sess, "transcription"),
			"recognizer":        broken,
		}),
		buildAgentVerb(agentVerbOpts{
			SystemPrompt: "Reply to every message with a short friendly sentence.",
			STT:          map[string]any{"vendor": "deepgramflux", "label": label, "language": "en-US"},
			ActionURL:    SessionURL(sess, "agent-complete"),
			EventURL:     SessionURL(sess, "agent-turn"),
		}),
		V("hangup"),
	}))
	SessionAckEmpty(sess, "agent-complete", "agent-turn", "transcription")
	s.Done()

	s = Step(t, "place-call")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(60))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	s.Done()
	WaitFor(t, "wait-for-background-failure", RecognizerArmDelay+3*time.Second)

	s = Step(t, "send-prompt")
	if err := call.SendWAV(wav); err != nil {
		s.Fatalf("SendWAV: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	cbs := WaitCallbacksUntil(cctx, sess, func(c []webhook.Callback) bool {
		return len(findAgentEvents(c, "turn_end")) > 0
	})
	cancel()
	s.Done()

	s = Step(t, "assert-agent-heard-caller")
	heard := ""
	for _, cb := range findAgentEvents(cbs, "user_transcript") {
		heard += " " + strings.ToLower(cb.String("transcript"))
	}
	if !strings.Contains(heard, "bravo") || len(findAgentEvents(cbs, "llm_response")) == 0 {
		s.Errorf("the agent went deaf: heard %q, events %s", heard, summarizeEventTypes(cbs))
	}
	s.Done()

	HangupAndWaitEnded(t, ctx, call)
}
