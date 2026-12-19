//go:build detail

package verbs

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	jsip "github.com/jambonz-selfhosting/smoke-tester/internal/sip"
	"github.com/jambonz-selfhosting/smoke-tester/internal/tts"
	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

// bridgeHold keeps the bridge up across several 5s vendor keepalive ticks.
const bridgeHold = 16 * time.Second

// TestVerb_LLM_Deepgram_Handoff_WarmParked — a voice-agent warm-parked handoff
// that bridges and stays bridged for bridgeHold. The vendor keepalive must stop
// at the bridge: check the feature-server log for this call_sid, which must
// have no "no s2s session" error lines.
func TestVerb_LLM_Deepgram_Handoff_WarmParked(t *testing.T) {
	t.Parallel()
	requireWebhook(t)

	s := Step(t, "preflight-skips")
	if !cfg.HasDeepgram() || !cfg.HasOpenAI() {
		s.Done()
		t.Skip("needs DEEPGRAM_API_KEY (voice agent + caller TTS) and OPENAI_API_KEY")
	}
	s.Done()

	ctx := WithTimeout(t, 120*time.Second)
	callerUAS, targetUAS := claimUAS2(t, ctx)
	_, sess := claimSession(t)

	s = Step(t, "ensure-caller-wav")
	callerWAV, err := tts.EnsureWAV(ctx, "testdata/handoff", handoffCallerUtterance, tts.PromptOptions{Model: "aura-asteria-en"})
	if err != nil {
		s.Fatalf("EnsureWAV: %v", err)
	}
	s.Done()

	target := fmt.Sprintf("%s@%s", targetUAS.Username, suite.SIPRealm)
	verb := V("llm",
		"vendor", "deepgram", "model", "voice-agent",
		"auth", map[string]any{"apiKey": cfg.DeepgramAPIKey},
		"actionHook", SessionURL(sess, "llm"),
		"llmOptions", map[string]any{
			"Settings": map[string]any{
				"type": "Settings",
				"agent": map[string]any{
					"greeting": "Hi, how can I help?",
					"listen":   map[string]any{"provider": map[string]any{"type": "deepgram", "model": "nova-3"}},
					"think": map[string]any{
						"provider": map[string]any{"type": "open_ai", "model": "gpt-5.4-mini"},
						"prompt":   handoffRealtimePrompt,
					},
					"speak": map[string]any{"provider": map[string]any{"type": "deepgram", "model": "aura-2-thalia-en"}},
				},
			},
		},
		"handoff", map[string]any{
			"mode": "warm", "callerPresent": false, "brief": "none",
			"target": []any{map[string]any{"type": "user", "name": target}},
		},
	)
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{verb, V("hangup")}))
	SessionAckEmpty(sess, "llm")

	targetDone := make(chan struct{})
	var targetCall *jsip.Call
	var targetHeld bool
	targetCtx, targetCancel := context.WithCancel(ctx)
	go answerAndHoldTarget(t, targetCtx, targetUAS, targetDone, &targetCall, bridgeHold, &targetHeld)()
	t.Cleanup(func() {
		targetCancel()
		<-targetDone
	})

	s = Step(t, "place-caller")
	call := placeWebhookCallTo(ctx, t, callerUAS, sess, withTimeLimit(90))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	WaitFor(t, "let-model-greet", 4*time.Second)
	if err := call.SendWAV(callerWAV); err != nil {
		s.Fatalf("SendWAV: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	s.Done()

	s = Step(t, "assert-target-answered")
	<-targetDone
	if targetCall == nil {
		s.Fatal("handoff never dialled the target")
	}
	sent := StatusesOf(targetCall.Sent())
	if !slices.Contains(sent, 200) {
		s.Errorf("target sent statuses = %v, want 200", sent)
	}
	if !targetHeld {
		s.Errorf("bridge ended before %s; the keepalive ticks were not covered", bridgeHold)
	}
	s.Done()

	s = Step(t, "assert-completion-transferred")
	waitCtx, wcancel := context.WithTimeout(ctx, 30*time.Second)
	defer wcancel()
	cb, err := sess.WaitCallbackFor(waitCtx, "action/llm")
	if err != nil {
		s.Fatalf("WaitCallbackFor action/llm: %v", err)
	}
	s.Logf("call_sid %s; action/llm body: %s", cb.String("call_sid"), string(cb.Body))
	if got := cb.String("completion_reason"); got != "transferred" {
		s.Errorf("completion_reason: got %q want %q", got, "transferred")
	}
	s.Done()
	HangupAndWaitEnded(t, ctx, call)
}
