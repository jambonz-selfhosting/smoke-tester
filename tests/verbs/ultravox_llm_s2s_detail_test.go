//go:build detail

package verbs

import (
	"context"
	"testing"
	"time"

	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

// TestVerb_LLM_Ultravox_DTMFAfterHookFailure: the ultravox verb ends, its
// actionHook answers 404, and a gather runs next. Feature-server must drop the
// ultravox dtmf listener even though the hook failed; otherwise every digit
// of the gather is also sent to the closed Ultravox session (FS log line
// "_onDtmf - Error sending DTMF"). The digits must reach the gather either way.
func TestVerb_LLM_Ultravox_DTMFAfterHookFailure(t *testing.T) {
	requireWebhook(t)
	if !cfg.HasUltravox() {
		t.Log("ULTRAVOX_API_KEY not set — passing without exercising ultravox")
		return
	}
	cases := []struct {
		name, apiKey string
		live         bool
	}{
		{"live-session", cfg.UltravoxAPIKey, true},
		// createCall is rejected (403) after the dtmf listener is attached
		{"create-call-rejected", "invalid-key", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { ultravoxDTMFAfterHookFailure(t, tc.apiKey, tc.live) })
	}
}

func ultravoxDTMFAfterHookFailure(t *testing.T, apiKey string, live bool) {
	ctx := WithTimeout(t, 120*time.Second)
	uas := claimUAS(t, ctx)
	_, sess := claimSession(t)

	s := Step(t, "script-call")
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{
		V("llm",
			"vendor", "ultravox",
			"model", "fixie-ai/ultravox",
			"auth", map[string]any{"apiKey": apiKey},
			"actionHook", SessionURL(sess, "llm-uv"),
			"eventHook", SessionURL(sess, "llm-uv-event"),
			"events", []string{"createCall"},
			"llmOptions", map[string]any{
				"systemPrompt": "You are a test assistant. Greet the caller in one short sentence.",
				"maxDuration":  "12s",
			},
		),
		V("gather",
			"input", []any{"digits"},
			"numDigits", 3,
			"timeout", 15,
			"actionHook", SessionURL(sess, "gather")),
		V("hangup"),
	}))
	sess.ScriptActionHookStatus("llm-uv", 404)
	SessionAckEmpty(sess, "llm-uv-event", "gather")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(90))
	s.Done()

	s = Step(t, "answer-and-silence")
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	s.Done()

	waitCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if live {
		s = Step(t, "ultravox-session-created")
		if _, err := sess.WaitCallbackFor(waitCtx, "action/llm-uv-event"); err != nil {
			s.Fatalf("no createCall event — Ultravox session never started: %v", err)
		}
		s.Done()
	}

	s = Step(t, "llm-action-hook-404")
	cb, err := sess.WaitCallbackFor(waitCtx, "action/llm-uv")
	if err != nil {
		s.Fatalf("llm actionHook never fired: %v", err)
	}
	s.Logf("call_sid=%s completion_reason=%q", cb.String("call_sid"), cb.String("completion_reason"))
	s.Done()

	s = Step(t, "gather-digits")
	time.Sleep(1500 * time.Millisecond) // let gather arm its detector
	if err := call.SendDTMF("123"); err != nil {
		s.Fatalf("SendDTMF: %v", err)
	}
	gcb, err := sess.WaitCallbackFor(waitCtx, "action/gather")
	if err != nil {
		s.Fatalf("gather never reported: %v", err)
	}
	if got := gcb.String("digits"); got != "123" {
		s.Errorf("gather digits %q, want 123 (body: %s)", got, string(gcb.Body))
	}
	s.Done()

	HangupAndWaitEnded(t, ctx, call)
}
