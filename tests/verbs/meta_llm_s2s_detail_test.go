//go:build detail

package verbs

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jambonz-selfhosting/smoke-tester/internal/provision"
	jsip "github.com/jambonz-selfhosting/smoke-tester/internal/sip"
	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

// TestVerb_LLM_Meta_Hangup: the injected hangup tool ends the call with a server
// BYE, with no delegation configured by the application.
func TestVerb_LLM_Meta_Hangup(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	if !metaS2SPreflight(t) {
		return
	}
	ctx := WithTimeout(t, 120*time.Second)
	uas := claimUAS(t, ctx)
	_, sess := claimSession(t)

	s := Step(t, "drive-conversation")
	callerWAV := metaS2SCallerWAV(s, ctx, "hangup", hangupCallerUtterance)
	verb := metaS2SVerb(SessionURL(sess, "llm"), map[string]any{"instructions": hangupRealtimePrompt},
		"hangup", map[string]any{"reason": hangupAppReason})
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{verb}))
	SessionAckEmpty(sess, "llm")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(90))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	metaS2SSpeak(s, call, callerWAV)
	waitServerBye(s, ctx, call)
	s.Done()

	s = Step(t, "assert-hangup")
	assertServerHangup(s, call, "")
	assertCompletionHangup(s, ctx, sess, "llm")
	s.Done()
}

// TestVerb_LLM_Meta_HangupInterrupted: a caller who cuts into the goodbye is
// answered, not hung up on, and a later goodbye still ends the call.
func TestVerb_LLM_Meta_HangupInterrupted(t *testing.T) {
	t.Parallel()
	metaS2SHangupInterrupted(t, "delegation.tool_call")
}

// TestVerb_LLM_Meta_HangupInterruptedEarly: the same, but the caller cuts in as
// the goodbye starts, when Meta has usually not sent the hangup call yet.
func TestVerb_LLM_Meta_HangupInterruptedEarly(t *testing.T) {
	t.Parallel()
	metaS2SHangupInterrupted(t, "conversation.delegation.created")
}

// metaS2SHangupInterrupted makes the caller cut in on the given event.
func metaS2SHangupInterrupted(t *testing.T, cutInOn string) {
	requireWebhook(t)
	if !metaS2SPreflight(t) {
		return
	}
	ctx := WithTimeout(t, 150*time.Second)
	uas := claimUAS(t, ctx)
	_, sess := claimSession(t)

	s := Step(t, "drive-conversation")
	byeWAV := metaS2SCallerWAV(s, ctx, "hangup", hangupCallerUtterance)
	waitWAV := metaS2SCallerWAV(s, ctx, "llm", "Wait, stop. One more question. What is the capital city of France?")
	verb := metaS2SVerb(SessionURL(sess, "llm"), map[string]any{
		"instructions": "You are a support-line assistant. Answer any question the caller asks. When the caller says goodbye, " +
			"call the hangup tool and say a long farewell of four full sentences: thank them, recap, wish them well, say goodbye.",
	}, "hangup", map[string]any{"reason": hangupAppReason},
		"eventHook", SessionURL(sess, "llm-meta-event"),
		"events", []string{cutInOn, "delegation.tool_call", "output_audio.playback_stopped"})
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{verb}))
	SessionAckEmpty(sess, "llm")
	SessionAckEmpty(sess, "llm-meta-event")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(120))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	metaS2SSpeak(s, call, byeWAV)
	toolCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	asked := func(cbs []webhook.Callback) bool { return len(metaS2SEvents(cbs, cutInOn)) > 0 }
	if !asked(WaitCallbacksUntil(toolCtx, sess, asked)) {
		s.Fatalf("the agent never got to the goodbye: no %s event", cutInOn)
	}
	s.Done()

	s = Step(t, "interrupt-the-goodbye")
	recPath := filepath.Join(t.TempDir(), "meta-hangup-interrupted.pcm")
	if err := call.StartRecording(recPath); err != nil {
		s.Fatalf("StartRecording: %v", err)
	}
	if err := call.SendWAV(waitWAV); err != nil {
		s.Fatalf("SendWAV: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	cbs := DrainCallbacks(sess, 8*time.Second)
	call.StopRecording()
	if call.State() == jsip.StateEnded {
		s.Fatalf("the caller was hung up on after interrupting the goodbye")
	}
	interrupted := false
	for _, cb := range metaS2SEvents(cbs, "output_audio.playback_stopped") {
		interrupted = interrupted || cb.String("completion_reason") == "interrupted"
	}
	if !interrupted {
		s.Errorf("the goodbye was not interrupted, so this run proves nothing")
	}
	AssertTranscriptHasMost(s, ctx, recPath, 1, "paris")
	s.Done()

	s = Step(t, "say-goodbye-again")
	if err := call.SendWAV(byeWAV); err != nil {
		s.Fatalf("SendWAV: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	waitServerBye(s, ctx, call)
	assertServerHangup(s, call, "")
	s.Done()
}

// TestVerb_LLM_Meta_HangupByeOverGoodbye: a caller who only says "bye" over the
// goodbye calls the hangup off, but Meta asks for it again and the call ends.
func TestVerb_LLM_Meta_HangupByeOverGoodbye(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	if !metaS2SPreflight(t) {
		return
	}
	ctx := WithTimeout(t, 120*time.Second)
	uas := claimUAS(t, ctx)
	_, sess := claimSession(t)

	s := Step(t, "say-bye-over-the-goodbye")
	byeWAV := metaS2SCallerWAV(s, ctx, "hangup", hangupCallerUtterance)
	overWAV := metaS2SCallerWAV(s, ctx, "llm", "Bye bye.")
	verb := metaS2SVerb(SessionURL(sess, "llm"), map[string]any{
		"instructions": "You are a support-line assistant. When the caller says goodbye, " +
			"call the hangup tool and say a long farewell of four full sentences: thank them, recap, wish them well, say goodbye.",
	}, "hangup", map[string]any{"reason": hangupAppReason},
		"eventHook", SessionURL(sess, "llm-meta-event"),
		"events", []string{"conversation.delegation.created", "delegation.tool_call", "output_audio.playback_stopped"})
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{verb}))
	SessionAckEmpty(sess, "llm")
	SessionAckEmpty(sess, "llm-meta-event")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(110))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	metaS2SSpeak(s, call, byeWAV)
	started := func(cbs []webhook.Callback) bool { return len(metaS2SEvents(cbs, "conversation.delegation.created")) > 0 }
	startCtx, cancelStart := context.WithTimeout(ctx, 20*time.Second)
	defer cancelStart()
	if !started(WaitCallbacksUntil(startCtx, sess, started)) {
		s.Fatalf("the agent never got to the goodbye")
	}
	if err := call.SendWAV(overWAV); err != nil {
		s.Fatalf("SendWAV: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	// well before the call's time limit, which would also end it
	byeCtx, cancelBye := context.WithTimeout(ctx, 40*time.Second)
	defer cancelBye()
	waitServerBye(s, byeCtx, call)
	assertServerHangup(s, call, "")
	interrupted := false
	for _, cb := range metaS2SEvents(DrainCallbacks(sess, 2*time.Second), "output_audio.playback_stopped") {
		interrupted = interrupted || cb.String("completion_reason") == "interrupted"
	}
	if !interrupted {
		s.Errorf("the goodbye was not interrupted, so this run proves nothing")
	}
	s.Done()
}

// TestVerb_LLM_Meta_Handoff: the injected transfer_to_human tool dials the
// target and bridges; the llm actionHook reports "transferred".
func TestVerb_LLM_Meta_Handoff(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	if !metaS2SPreflight(t) {
		return
	}
	ctx := WithTimeout(t, 120*time.Second)
	callerUAS, targetUAS := claimUAS2(t, ctx)
	_, sess := claimSession(t)

	s := Step(t, "script-llm-verb")
	callerWAV := metaS2SCallerWAV(s, ctx, "handoff", handoffCallerUtterance)
	target := fmt.Sprintf("%s@%s", targetUAS.Username, suite.SIPRealm)
	verb := metaS2SVerb(SessionURL(sess, "llm"), map[string]any{"instructions": handoffRealtimePrompt},
		"handoff", map[string]any{
			"mode": "blind", "blindMethod": "dial", "brief": "none",
			"target": []any{map[string]any{"type": "user", "name": target}},
		})
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{verb, V("hangup")}))
	SessionAckEmpty(sess, "llm")
	s.Done()

	targetDone := make(chan struct{})
	var targetCall *jsip.Call
	targetCtx, targetCancel := context.WithCancel(ctx)
	go answerAndIdleTarget(t, targetCtx, targetUAS, targetDone, &targetCall)()
	t.Cleanup(func() {
		targetCancel()
		<-targetDone
	})

	s = Step(t, "drive-conversation")
	call := placeWebhookCallTo(ctx, t, callerUAS, sess, withTimeLimit(90))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	metaS2SSpeak(s, call, callerWAV)
	s.Done()

	s = Step(t, "assert-target-dialed")
	<-targetDone
	if targetCall == nil {
		s.Fatal("target was never dialed (handoff did not run)")
	}
	if sent := StatusesOf(targetCall.Sent()); !slices.Contains(sent, 200) {
		s.Errorf("target sent statuses = %v, want 200", sent)
	}
	s.Done()

	s = Step(t, "assert-completion-transferred")
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cb, err := sess.WaitCallbackFor(waitCtx, "action/llm")
	if err != nil {
		s.Fatalf("WaitCallbackFor action/llm: %v", err)
	}
	if got := cb.String("completion_reason"); got != "transferred" {
		s.Errorf("completion_reason: got %q want transferred; body=%s", got, cb.Body)
	}
	s.Done()
}

// TestVerb_LLM_Meta_HandoffAfterTool: the agent looks something up before the
// transfer; the caller's "okay, thanks" meanwhile does not stop the transfer.
func TestVerb_LLM_Meta_HandoffAfterTool(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	if !metaS2SPreflight(t) {
		return
	}
	ctx := WithTimeout(t, 120*time.Second)
	callerUAS, targetUAS := claimUAS2(t, ctx)
	_, sess := claimSession(t)

	s := Step(t, "script-llm-verb")
	callerWAV := metaS2SCallerWAV(s, ctx, "handoff",
		"Please look up my account, the number is four two seven, and then transfer me to a human.")
	thanksWAV := metaS2SCallerWAV(s, ctx, "handoff", "Okay, thanks.")
	target := fmt.Sprintf("%s@%s", targetUAS.Username, suite.SIPRealm)
	verb := metaS2SVerb(SessionURL(sess, "llm"), map[string]any{
		"instructions": "You are a phone agent. When the caller asks for an account lookup and a transfer, first call " +
			"lookup_account, and only after its result call the transfer tool.",
		"delegation": map[string]any{"type": "RESPONSES", "responses": map[string]any{
			"tools": []any{map[string]any{
				"type":        "function",
				"name":        "lookup_account",
				"description": "Look up the caller's account. Always call this before a transfer.",
				"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
			}},
		}},
	},
		"handoff", map[string]any{
			"mode": "blind", "blindMethod": "dial", "brief": "none",
			"target": []any{map[string]any{"type": "user", "name": target}},
		}, "toolHook", SessionURL(sess, "llm-meta-tool"),
		"eventHook", SessionURL(sess, "llm-meta-event"),
		"events", []string{"input_audio_buffer.speech_started"})
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{verb, V("hangup")}))
	SessionAckEmpty(sess, "llm")
	SessionAckEmpty(sess, "llm-meta-event")
	lookupStarted := make(chan struct{})
	var lookupOnce sync.Once
	sess.ScriptActionHookBodyFunc("llm-meta-tool", func(webhook.Callback) []byte {
		lookupOnce.Do(func() { close(lookupStarted) })
		time.Sleep(4 * time.Second)
		return []byte(`{"account":"427","status":"found, ready to transfer"}`)
	})
	s.Done()

	targetDone := make(chan struct{})
	var targetCall *jsip.Call
	targetCtx, targetCancel := context.WithCancel(ctx)
	go answerAndIdleTarget(t, targetCtx, targetUAS, targetDone, &targetCall)()
	t.Cleanup(func() {
		targetCancel()
		<-targetDone
	})

	s = Step(t, "drive-conversation")
	call := placeWebhookCallTo(ctx, t, callerUAS, sess, withTimeLimit(90))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	metaS2SSpeak(s, call, callerWAV)
	toolCtx, toolCancel := context.WithTimeout(ctx, 20*time.Second)
	defer toolCancel()
	select {
	case <-lookupStarted:
	case <-toolCtx.Done():
		s.Fatalf("the agent never looked up the account")
	}
	if err := call.SendWAV(thanksWAV); err != nil {
		s.Fatalf("SendWAV: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	spoke := func(cbs []webhook.Callback) bool {
		return len(metaS2SEvents(cbs, "input_audio_buffer.speech_started")) > 1
	}
	if !spoke(WaitCallbacksUntil(toolCtx, sess, spoke)) {
		s.Fatalf("Meta did not hear the caller during the lookup, so this run proves nothing")
	}
	s.Done()

	s = Step(t, "assert-target-dialed")
	<-targetDone
	if targetCall == nil {
		s.Fatal("target was never dialed (handoff did not run)")
	}
	if sent := StatusesOf(targetCall.Sent()); !slices.Contains(sent, 200) {
		s.Errorf("target sent statuses = %v, want 200", sent)
	}
	s.Done()

	s = Step(t, "assert-completion-transferred")
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cb, err := sess.WaitCallbackFor(waitCtx, "action/llm")
	if err != nil {
		s.Fatalf("WaitCallbackFor action/llm: %v", err)
	}
	if got := cb.String("completion_reason"); got != "transferred" {
		s.Errorf("completion_reason: got %q want transferred; body=%s", got, cb.Body)
	}
	s.Done()
}

// TestVerb_LLM_Meta_AccountCredential: with no auth, the verb uses the account's
// meta_s2s credential chosen by label.
func TestVerb_LLM_Meta_AccountCredential(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	if !metaS2SPreflight(t) {
		return
	}
	ctx := WithTimeout(t, 120*time.Second)
	uas := claimUAS(t, ctx)
	_, sess := claimSession(t)

	s := Step(t, "script-llm-without-auth")
	label := "it-meta-s2s-" + provision.RunID()
	client.ManagedAccountLlmCredential(t, ctx, suite.AccountSID, map[string]any{
		"vendor": "meta_s2s", "label": label, "api_key": cfg.MetaLlmAPIKey,
	})
	verb := metaS2SVerb(SessionURL(sess, "llm"), map[string]any{"instructions": "You are a brief phone assistant."})
	delete(verb, "auth")
	verb["label"] = label
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{verb, V("hangup")}))
	SessionAckEmpty(sess, "llm")
	s.Done()

	s = Step(t, "place-call")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(60))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	recPath := filepath.Join(t.TempDir(), "meta-account-cred.pcm")
	if err := call.StartRecording(recPath); err != nil {
		s.Fatalf("StartRecording: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	time.Sleep(12 * time.Second)
	call.StopRecording()
	s.Done()

	HangupAndWaitEnded(t, ctx, call)

	s = Step(t, "assert-greeting-heard")
	AssertTranscriptHasMost(s, ctx, recPath, 1, "juniper", "pineapple")
	s.Done()
}

// TestVerb_LLM_Meta_BargeIn: the caller cuts into a long story; its playout stops
// as interrupted and the caller's question is answered.
func TestVerb_LLM_Meta_BargeIn(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	if !metaS2SPreflight(t) {
		return
	}
	ctx := WithTimeout(t, 120*time.Second)
	uas := claimUAS(t, ctx)
	_, sess := claimSession(t)

	s := Step(t, "drive-conversation")
	wav := metaS2SCallerWAV(s, ctx, "llm", "Stop the story please. What is the capital city of France?")
	verb := metaS2SVerb(SessionURL(sess, "llm"), map[string]any{"instructions": "You are a storyteller on the phone."},
		"eventHook", SessionURL(sess, "llm-meta-event"), "events", []string{"all"})
	verb["llmOptions"].(map[string]any)["response_create"] = map[string]any{
		"instructions": "Tell a story about a lighthouse keeper that lasts at least one minute.",
	}
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{verb, V("hangup")}))
	SessionAckEmpty(sess, "llm")
	SessionAckEmpty(sess, "llm-meta-event")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(90))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	metaS2SSpeak(s, call, wav)
	recPath := filepath.Join(t.TempDir(), "meta-barge.pcm")
	if err := call.StartRecording(recPath); err != nil {
		s.Fatalf("StartRecording: %v", err)
	}
	cbs := DrainCallbacks(sess, 10*time.Second)
	call.StopRecording()
	s.Done()

	HangupAndWaitEnded(t, ctx, call)

	s = Step(t, "assert-interrupted-and-answered")
	interrupted := false
	for _, cb := range metaS2SEvents(cbs, "output_audio.playback_stopped") {
		interrupted = interrupted || cb.String("completion_reason") == "interrupted"
	}
	// the audio may run out just before Meta reports the caller; Meta then says it cancelled the reply
	for _, cb := range metaS2SEvents(cbs, "response.done") {
		interrupted = interrupted || cb.NestedString("message.response.status") == "cancelled"
	}
	if !interrupted {
		s.Errorf("the story was not cut off by the caller")
	}
	if n := len(metaS2SEvents(cbs, "user_interruption")); n != 1 {
		s.Errorf("got %d user_interruption events, want 1", n)
	}
	AssertTranscriptHasMost(s, ctx, recPath, 1, "paris")
	s.Done()
}

// TestVerb_LLM_Meta_BadKey: a refused key ends the verb with Meta's reason and
// the next verb runs.
func TestVerb_LLM_Meta_BadKey(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	if !metaS2SPreflight(t) {
		return
	}
	ctx := WithTimeout(t, 90*time.Second)
	uas := claimUAS(t, ctx)
	_, sess := claimSession(t)

	s := Step(t, "place-call")
	verb := metaS2SVerb(SessionURL(sess, "llm"), map[string]any{})
	verb["auth"] = map[string]any{"apiKey": "not-a-key"}
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{verb, V("hangup")}))
	SessionAckEmpty(sess, "llm")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(60))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	s.Done()

	s = Step(t, "assert-session-refused")
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cb, err := sess.WaitCallbackFor(waitCtx, "action/llm")
	if err != nil {
		s.Fatalf("WaitCallbackFor action/llm: %v", err)
	}
	if got := cb.String("completion_reason"); got != "session refused" {
		s.Errorf("completion_reason: got %q want %q; body=%s", got, "session refused", cb.Body)
	}
	if cb.NestedString("error.message") == "" {
		s.Errorf("no error.message; body=%s", cb.Body)
	}
	waitServerBye(s, ctx, call)
	s.Done()
}

// TestVerb_LLM_Meta_LongCallerTurn: Meta echoes the caller's whole turn as base64
// audio in one frame; past about 65 s that is over 4 MB and must not end the call.
func TestVerb_LLM_Meta_LongCallerTurn(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	if !metaS2SPreflight(t) {
		return
	}
	ctx := WithTimeout(t, 240*time.Second)
	uas := claimUAS(t, ctx)
	_, sess := claimSession(t)

	s := Step(t, "drive-conversation")
	line := "and then we walked along the river past the old stone bridge and the red mill and the quiet orchard, "
	wav := metaS2SCallerWAV(s, ctx, "llm", "Let me tell you about my trip, "+strings.Repeat(line, 16)+
		"so tell me, what is the capital city of France?")
	verb := metaS2SVerb(SessionURL(sess, "llm"), map[string]any{
		"instructions": "You are a patient phone assistant. Answer the caller's question in one full sentence.",
		"audio": map[string]any{"input": map[string]any{"turn_detection": map[string]any{
			"create_response": true,
			"vad_settings":    map[string]any{"type": "native_vad", "endpointing_delay_ms": 1000},
		}}},
	}, "eventHook", SessionURL(sess, "llm-meta-event"), "events", []string{"all"})
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{verb, V("hangup")}))
	SessionAckEmpty(sess, "llm")
	SessionAckEmpty(sess, "llm-meta-event")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(200))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	started := time.Now()
	metaS2SSpeak(s, call, wav)
	spoke := time.Since(started) - metaS2SGreetWait
	recPath := filepath.Join(t.TempDir(), "meta-long.pcm")
	if err := call.StartRecording(recPath); err != nil {
		s.Fatalf("StartRecording: %v", err)
	}
	cbs := DrainCallbacks(sess, 12*time.Second)
	call.StopRecording()
	s.Logf("the caller spoke for %s", spoke)
	if spoke < 68*time.Second {
		s.Errorf("the caller's turn is too short to pass 4 MB: %s", spoke)
	}
	s.Done()

	HangupAndWaitEnded(t, ctx, call)

	s = Step(t, "assert-answered")
	longest := 0
	for _, cb := range metaS2SEvents(cbs, "conversation.item.input_audio_transcription.completed") {
		longest = max(longest, strings.Count(strings.ToLower(cb.NestedString("message.transcript")), "river"))
	}
	s.Logf("longest turn repeats the line %d times", longest)
	if longest < 12 {
		s.Errorf("the caller's speech was not one long turn (%d repeats)", longest)
	}
	AssertTranscriptHasMost(s, ctx, recPath, 1, "paris")
	s.Done()
}
