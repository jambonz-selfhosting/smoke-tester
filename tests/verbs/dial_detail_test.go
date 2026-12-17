//go:build detail

package verbs

import (
	"fmt"
	"slices"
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

// TestVerb_Dial_AnchoredPreBridgeAudioAddsNoLatency — on an anchored bridge,
// a leg that sent RTP before the bridge must not carry more one-way delay than
// a leg that did not. The media server queued the caller's pre-bridge frames
// and kept that backlog (~140 ms) for the whole call. The callee pauses its RTP
// once bridged, so whatever it queued drains and its direction is the same
// call's own baseline.
//
// Steps:
//  1. script-dial-anchored — [dial target=callee-uas anchorMedia=true]
//  2. place-caller — POST /Calls, answer, send RTP (silence) while the callee rings
//  3. callee-ring-answer — callee rings 3s, answers, records + sends silence
//  4. wait-bridge-up — both legs receive audio; callee pauses RTP 2s, resumes
//  5. measure-delay — 5 tone bursts each way, onset minus send time
//  6. assert-symmetric — median caller->callee within 60ms of callee->caller
//  7. hangup
func TestVerb_Dial_AnchoredPreBridgeAudioAddsNoLatency(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	ctx := WithTimeout(t, 120*time.Second)
	callerUAS, calleeUAS := claimUAS2(t, ctx)
	_, sess := claimSession(t)
	dir := t.TempDir()

	s := Step(t, "script-dial-anchored")
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{
		V("dial",
			"target", []any{map[string]any{
				"type": "user",
				"name": fmt.Sprintf("%s@%s", calleeUAS.Username, suite.SIPRealm),
			}},
			"timeout", 30,
			"anchorMedia", true),
		V("hangup"),
	}))
	s.Done()

	s = Step(t, "place-caller")
	caller := placeWebhookCallTo(ctx, t, callerUAS, sess, withTimeLimit(90))
	if err := caller.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := caller.StartRecording(dir + "/latency-caller.pcm"); err != nil {
		s.Fatalf("StartRecording: %v", err)
	}
	if err := caller.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	t.Cleanup(func() { _ = caller.Hangup() })
	s.Done()

	s = Step(t, "callee-ring-answer")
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
	time.Sleep(3 * time.Second)
	if err := callee.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	t.Cleanup(func() { _ = callee.Hangup() })
	if err := callee.StartRecording(dir + "/latency-callee.pcm"); err != nil {
		s.Fatalf("StartRecording: %v", err)
	}
	if err := callee.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	s.Done()

	s = Step(t, "wait-bridge-up")
	deadline := time.Now().Add(15 * time.Second)
	for callee.PCMBytesIn() < 16000 || caller.PCMBytesIn() < 16000 {
		if time.Now().After(deadline) {
			s.Fatalf("no media on both legs within 15s (callee=%d caller=%d bytes)",
				callee.PCMBytesIn(), caller.PCMBytesIn())
		}
		time.Sleep(100 * time.Millisecond)
	}
	// a pause drains what the callee sent between 200 OK and the bridge
	callee.StopSilence()
	time.Sleep(2 * time.Second)
	if err := callee.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	time.Sleep(time.Second)
	s.Done()

	s = Step(t, "measure-delay")
	oneWay := func(from, to *jsip.Call) (time.Duration, error) {
		sent, err := from.QueueTone(ctx, 1000, 100*time.Millisecond)
		if err != nil {
			return 0, err
		}
		at, err := to.ToneOnsetAfter(ctx, sent, 2*time.Second)
		if err != nil {
			return 0, err
		}
		time.Sleep(600 * time.Millisecond)
		return at.Sub(sent), nil
	}
	var ab, ba []time.Duration
	for i := 0; i < 5; i++ {
		d, err := oneWay(caller, callee)
		if err != nil {
			s.Fatalf("caller->callee burst %d: %v", i, err)
		}
		ab = append(ab, d)
		if d, err = oneWay(callee, caller); err != nil {
			s.Fatalf("callee->caller burst %d: %v", i, err)
		}
		ba = append(ba, d)
	}
	s.Logf("caller->callee %v", ab)
	s.Logf("callee->caller %v", ba)
	s.Done()

	s = Step(t, "assert-symmetric")
	mab, mba := medianDuration(ab), medianDuration(ba)
	s.Logf("median caller->callee=%v callee->caller=%v extra=%v", mab, mba, mab-mba)
	if mab-mba > 60*time.Millisecond {
		s.Errorf("caller->callee is %v slower than callee->caller (%v vs %v): "+
			"audio sent before the bridge is still queued", mab-mba, mab, mba)
	}
	s.Done()

	s = Step(t, "hangup")
	if err := callee.Hangup(); err != nil {
		s.Logf("callee Hangup: %v", err)
	}
	s.Done()
}

func medianDuration(ds []time.Duration) time.Duration {
	c := slices.Clone(ds)
	slices.Sort(c)
	return c[len(c)/2]
}
