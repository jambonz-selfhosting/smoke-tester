//go:build detail

package verbs

import (
	"fmt"
	"testing"
	"time"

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
