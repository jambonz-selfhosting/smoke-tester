//go:build detail

package verbs

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	jsip "github.com/jambonz-selfhosting/smoke-tester/internal/sip"
	"github.com/jambonz-selfhosting/smoke-tester/internal/stt"
	"github.com/jambonz-selfhosting/smoke-tester/internal/tts"

	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

// TestVerb_Enqueue_WaitHookAfterDequeue — an agent dequeues the caller while
// the caller's waitHook request is in flight; the hold audio it returns must
// not be played on the bridged call.
//
// Steps:
//  1. script-legs — caller: enqueue + waitHook (reply delayed, "please hold
//     the line" loop); agent: dequeue
//  2. place-caller — answer, record, send silence
//  3. wait-waithook-request — jambonz is now fetching the waitHook
//  4. place-agent — dequeues and bridges before the reply
//  5. agent-speaks — stream speech, then stay until the reply has landed
//  6. assert-bridged-without-hold-audio — caller heard the agent, never "hold"
func TestVerb_Enqueue_WaitHookAfterDequeue(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	ctx := WithTimeout(t, 120*time.Second)
	agentUAS, callerUAS := claimUAS2(t, ctx)

	s := Step(t, "script-legs")
	queue := fmt.Sprintf("jambonz-it-qrace-%d", time.Now().UnixNano())
	callerID, agentID := t.Name()+"-caller", t.Name()+"-agent"
	callerSess, agentSess := webhookReg.New(callerID), webhookReg.New(agentID)
	t.Cleanup(func() {
		webhookReg.Release(callerID)
		webhookReg.Release(agentID)
	})
	callerSess.ScriptCallHook(WithWarmupScript(webhook.Script{
		V("enqueue", "name", queue, "waitHook", SessionURL(callerSess, "wait")),
	}))
	callerSess.ScriptActionHookBodyFunc("wait", func(webhook.Callback) []byte {
		time.Sleep(waitHookDelay)
		return []byte(`[{"verb":"say","text":"Please hold the line.","loop":20}]`)
	})
	agentSess.ScriptCallHook(WithWarmupScript(webhook.Script{
		V("dequeue", "name", queue, "timeout", 30),
	}))
	wavPath, err := tts.EnsureWAV(ctx, "testdata/conf", confSpeechText, tts.PromptOptions{Model: "aura-asteria-en"})
	if err != nil {
		s.Fatalf("EnsureWAV: %v", err)
	}
	s.Done()

	s = Step(t, "place-caller")
	caller := placeWebhookCallTo(ctx, t, callerUAS, callerSess, withTimeLimit(60))
	if err := caller.Answer(); err != nil {
		s.Fatalf("caller Answer: %v", err)
	}
	rec := filepath.Join(t.TempDir(), "caller.pcm")
	if err := caller.StartRecording(rec); err != nil {
		s.Fatalf("StartRecording: %v", err)
	}
	if err := caller.SendSilence(); err != nil {
		s.Fatalf("caller SendSilence: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = caller.WaitState(ctx, jsip.StateEnded)
	}()
	t.Cleanup(func() {
		_ = caller.Hangup()
		wg.Wait()
	})
	s.Done()

	s = Step(t, "wait-waithook-request")
	cb, err := callerSess.WaitCallbackFor(ctx, "action/wait")
	if err != nil {
		s.Fatalf("waitHook never requested: %v", err)
	}
	s.Done()

	s = Step(t, "place-agent")
	agent := placeWebhookCallTo(ctx, t, agentUAS, agentSess, withTimeLimit(60))
	if err := agent.Answer(); err != nil {
		s.Fatalf("agent Answer: %v", err)
	}
	if err := agent.SendSilence(); err != nil {
		s.Fatalf("agent SendSilence: %v", err)
	}
	// The race only exists if the dequeue lands before the waitHook reply.
	if since := time.Since(cb.Received); since > waitHookDelay-4*time.Second {
		s.Fatalf("agent answered %s after the waitHook request; too late to race", since)
	}
	s.Done()

	s = Step(t, "agent-speaks")
	time.Sleep(BridgeSettleDelay)
	if err := agent.SendWAV(wavPath); err != nil {
		s.Fatalf("agent SendWAV: %v", err)
	}
	if err := agent.SendSilence(); err != nil {
		s.Fatalf("agent SendSilence: %v", err)
	}
	// Stay well past the delayed reply so any hold audio it starts is recorded.
	if wait := time.Until(cb.Received.Add(waitHookDelay + 8*time.Second)); wait > 0 {
		time.Sleep(wait)
	}
	_ = agent.Hangup()
	_ = caller.Hangup()
	s.Done()

	s = Step(t, "assert-bridged-without-hold-audio")
	if !stt.HasKey() {
		s.Fatalf("%s unset", stt.EnvKey)
	}
	transcript, err := stt.Transcribe(ctx, rec)
	if err != nil {
		s.Fatalf("stt.Transcribe: %v", err)
	}
	s.Logf("caller transcript: %q", transcript)
	hits := 0
	for _, w := range []string{"quick", "brown", "fox", "sun", "shining", "valley", "river"} {
		if strings.Contains(transcript, w) {
			hits++
		}
	}
	if hits < 2 {
		s.Errorf("caller never heard the agent (%d keywords)", hits)
	}
	if strings.Contains(transcript, "hold") {
		s.Errorf("caller heard the waitHook hold audio after being dequeued")
	}
	s.Done()
}
