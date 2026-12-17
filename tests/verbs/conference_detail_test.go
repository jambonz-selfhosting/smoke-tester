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

// TestVerb_Conference_RoomPlayReleasedOnReap — a room play is still streaming
// when the only member hangs up; reaping the room must close the download.
//
// Steps:
//  1. place-call — the leg joins a fresh conference room
//  2. lcc-room-play — LCC room_play of an endless /stream/ url
//  3. caller-hangup — last member leaves, room is reaped
//  4. assert-stream-closed — the url's connection closes within 10s
func TestVerb_Conference_RoomPlayReleasedOnReap(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	ctx := WithTimeout(t, 60*time.Second)
	uas := claimUAS(t, ctx)
	id := fmt.Sprintf("roomplay-reap-%d", time.Now().UnixNano())

	s := Step(t, "place-call")
	testID := t.Name()
	sess := webhookReg.New(testID)
	t.Cleanup(func() { webhookReg.Release(testID) })
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{V("conference", "name", "jambonz-it-"+id)}))
	callSID, call := placeWebhookCallToWithSID(ctx, t, uas, sess, withTimeLimit(40))
	defer call.Hangup()
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	WaitFor(t, "join-room", BridgeSettleDelay)
	s.Done()

	s = Step(t, "lcc-room-play")
	body := map[string]any{"room_play": map[string]any{"url": webhookSrv.PublicURL() + "/stream/" + id + ".r8"}}
	if err := client.UpdateCall(ctx, callSID, body); err != nil {
		s.Fatalf("UpdateCall(room_play) sid=%s: %v", callSID, err)
	}
	waitStream(s, ctx, id, func(opened, _ int) bool { return opened > 0 }, 20*time.Second)
	time.Sleep(2 * time.Second)
	s.Done()

	s = Step(t, "caller-hangup")
	if err := call.Hangup(); err != nil {
		s.Fatalf("Hangup: %v", err)
	}
	s.Done()

	s = Step(t, "assert-stream-closed")
	waitStream(s, ctx, id, func(_, open int) bool { return open == 0 }, 10*time.Second)
	s.Done()
}

// waitHookDelay holds the waiter's waitHook reply long enough for the
// moderator to join while jambonz is still fetching it.
const waitHookDelay = 8 * time.Second

// TestVerb_Conference_WaitHookAfterJoin — the conference starts while the
// waiter's waitHook request is in flight; the hold audio it returns must not
// be played once the waiter is in the room.
//
// Steps:
//  1. script-legs — waiter: conference startConferenceOnEnter=false +
//     waitHook (reply delayed, "please hold the line" loop); moderator:
//     conference startConferenceOnEnter=true
//  2. place-waiter-call — answer, record, send silence
//  3. wait-waithook-request — jambonz is now fetching the waitHook
//  4. place-moderator-call — joins and starts the room before the reply
//  5. moderator-speaks — stream speech, then stay until the reply has landed
//  6. assert-joined-without-hold-audio — waiter heard the moderator, never
//     "hold"
func TestVerb_Conference_WaitHookAfterJoin(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	ctx := WithTimeout(t, 120*time.Second)
	modUAS, waiterUAS := claimUAS2(t, ctx)

	s := Step(t, "script-legs")
	room := fmt.Sprintf("jambonz-it-whrace-%d", time.Now().UnixNano())
	waiterID, modID := t.Name()+"-waiter", t.Name()+"-mod"
	waiterSess, modSess := webhookReg.New(waiterID), webhookReg.New(modID)
	t.Cleanup(func() {
		webhookReg.Release(waiterID)
		webhookReg.Release(modID)
	})
	waiterSess.ScriptCallHook(WithWarmupScript(webhook.Script{
		V("conference", "name", room, "startConferenceOnEnter", false,
			"waitHook", SessionURL(waiterSess, "wait")),
	}))
	waiterSess.ScriptActionHookBodyFunc("wait", func(webhook.Callback) []byte {
		time.Sleep(waitHookDelay)
		return []byte(`[{"verb":"say","text":"Please hold the line.","loop":20}]`)
	})
	modSess.ScriptCallHook(WithWarmupScript(webhook.Script{
		V("conference", "name", room, "startConferenceOnEnter", true, "endConferenceOnExit", true),
	}))
	wavPath, err := tts.EnsureWAV(ctx, "testdata/conf", confSpeechText, tts.PromptOptions{Model: "aura-asteria-en"})
	if err != nil {
		s.Fatalf("EnsureWAV: %v", err)
	}
	s.Done()

	s = Step(t, "place-waiter-call")
	waiter := placeWebhookCallTo(ctx, t, waiterUAS, waiterSess, withTimeLimit(60))
	if err := waiter.Answer(); err != nil {
		s.Fatalf("waiter Answer: %v", err)
	}
	rec := filepath.Join(t.TempDir(), "waiter.pcm")
	if err := waiter.StartRecording(rec); err != nil {
		s.Fatalf("StartRecording: %v", err)
	}
	if err := waiter.SendSilence(); err != nil {
		s.Fatalf("waiter SendSilence: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = waiter.WaitState(ctx, jsip.StateEnded)
	}()
	t.Cleanup(func() {
		_ = waiter.Hangup()
		wg.Wait()
	})
	s.Done()

	s = Step(t, "wait-waithook-request")
	cb, err := waiterSess.WaitCallbackFor(ctx, "action/wait")
	if err != nil {
		s.Fatalf("waitHook never requested: %v", err)
	}
	s.Done()

	s = Step(t, "place-moderator-call")
	mod := placeWebhookCallTo(ctx, t, modUAS, modSess, withTimeLimit(60))
	if err := mod.Answer(); err != nil {
		s.Fatalf("moderator Answer: %v", err)
	}
	if err := mod.SendSilence(); err != nil {
		s.Fatalf("moderator SendSilence: %v", err)
	}
	// The race only exists if the room starts before the waitHook reply.
	if since := time.Since(cb.Received); since > waitHookDelay-4*time.Second {
		s.Fatalf("moderator answered %s after the waitHook request; too late to race", since)
	}
	s.Done()

	s = Step(t, "moderator-speaks")
	time.Sleep(BridgeSettleDelay)
	if err := mod.SendWAV(wavPath); err != nil {
		s.Fatalf("moderator SendWAV: %v", err)
	}
	if err := mod.SendSilence(); err != nil {
		s.Fatalf("moderator SendSilence: %v", err)
	}
	// Stay well past the delayed reply so any hold audio it starts is recorded.
	if wait := time.Until(cb.Received.Add(waitHookDelay + 8*time.Second)); wait > 0 {
		time.Sleep(wait)
	}
	_ = mod.Hangup()
	if err := waiter.WaitState(ctx, jsip.StateEnded); err != nil {
		s.Fatalf("waiter did not end with the conference: %v", err)
	}
	s.Done()

	s = Step(t, "assert-joined-without-hold-audio")
	if !stt.HasKey() {
		s.Fatalf("%s unset", stt.EnvKey)
	}
	transcript, err := stt.Transcribe(ctx, rec)
	if err != nil {
		s.Fatalf("stt.Transcribe: %v", err)
	}
	s.Logf("waiter transcript: %q", transcript)
	hits := 0
	for _, w := range []string{"quick", "brown", "fox", "sun", "shining", "valley", "river"} {
		if strings.Contains(transcript, w) {
			hits++
		}
	}
	if hits < 2 {
		s.Errorf("waiter never heard the moderator (%d keywords)", hits)
	}
	if strings.Contains(transcript, "hold") {
		s.Errorf("waiter heard the waitHook hold audio after joining the conference")
	}
	s.Done()
}
