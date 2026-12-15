//go:build detail

package verbs

import (
	"fmt"
	"testing"
	"time"

	jsip "github.com/jambonz-selfhosting/smoke-tester/internal/sip"
	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

// TestVerb_Dial_DialMusicReleasedOnAnswer — dial with an http dialMusic and no
// anchorMedia: when the callee answers, jambonz releases media and destroys the
// caller endpoint while dialMusic is still playing. The media server must close
// that download; a leaked one stays open forever (socket + cache temp file).
//
// Steps:
//  1. script-dial-with-music — [dial target=callee-uas dialMusic=/stream/<id>.r8]
//  2. place-caller — POST /Calls, answer caller leg
//  3. callee-ring — callee rings until dialMusic is streaming
//  4. callee-answer — callee answers; media is released
//  5. assert-stream-closed — the dialMusic connection closes within 10s
//  6. hangup
func TestVerb_Dial_DialMusicReleasedOnAnswer(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	ctx := WithTimeout(t, 90*time.Second)
	callerUAS, calleeUAS := claimUAS2(t, ctx)
	_, sess := claimSession(t)
	id := fmt.Sprintf("dialmusic-%d", time.Now().UnixNano())

	s := Step(t, "script-dial-with-music")
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{
		V("dial",
			"target", []any{map[string]any{
				"type": "user",
				"name": fmt.Sprintf("%s@%s", calleeUAS.Username, suite.SIPRealm),
			}},
			"timeout", 30,
			"dialMusic", webhookSrv.PublicURL()+"/stream/"+id+".r8"),
		V("hangup"),
	}))
	s.Done()

	s = Step(t, "place-caller")
	call := placeWebhookCallTo(ctx, t, callerUAS, sess, withTimeLimit(60))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	t.Cleanup(func() { _ = call.Hangup() })
	s.Done()

	s = Step(t, "callee-ring")
	var callee *jsip.Call
	select {
	case callee = <-calleeUAS.Inbound:
	case <-ctx.Done():
		s.Fatalf("callee never received INVITE: %v", ctx.Err())
	}
	if err := callee.Trying(); err != nil {
		s.Fatalf("Trying: %v", err)
	}
	if err := callee.Ringing(); err != nil {
		s.Fatalf("Ringing: %v", err)
	}
	waitStream(s, ctx, id, func(opened, _ int) bool { return opened > 0 }, 20*time.Second)
	time.Sleep(3 * time.Second)
	s.Done()

	s = Step(t, "callee-answer")
	if err := callee.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := callee.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	s.Done()

	s = Step(t, "assert-stream-closed")
	waitStream(s, ctx, id, func(_, open int) bool { return open == 0 }, 10*time.Second)
	s.Done()

	s = Step(t, "hangup")
	if err := callee.Hangup(); err != nil {
		s.Logf("callee Hangup: %v", err)
	}
	s.Done()
}
