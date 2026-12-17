//go:build detail

package verbs

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

// TestVerb_Play_Loop2 — source played twice. Asserts the transcript
// contains the fixture keywords at least twice (proves the loop ran);
// "sun" is unambiguous so duplicate detection is reliable.
//
// Steps:
//  1. place-call
//  2. answer-record-and-wait-end
//  3. assert-audio-content — STT-of-recording contains "sun" twice
func TestVerb_Play_Loop2(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	ctx := WithTimeout(t, 30*time.Second)
	uas := claimUAS(t, ctx)

	s := Step(t, "place-call")
	verbs := []map[string]any{V("play", "url", playFixtureURL(), "loop", 2), V("hangup")}
	call := placeCallTo(ctx, t, uas, WithWarmup(verbs), withTimeLimit(20))
	s.Done()

	s = Step(t, "answer-record-and-wait-end")
	wav := AnswerRecordAndWaitEnded(s, ctx, call, WithRecord("play-loop2"), WithSilence())
	s.Done()

	s = Step(t, "assert-audio-content-played-twice")
	// Transcript should contain "sun" at least twice (from two playbacks
	// of "The sun is shining."). A regression that ignores `loop` would
	// show "sun" once and fail.
	AssertTranscriptKeywordCount(s, ctx, wav, "sun", 2)
	s.Done()
}

// TestVerb_Play_MalformedWavKeepsServerUp — a WAV whose fmt chunk is shorter
// than 16 bytes must fail as unreadable audio, not crash the media server.
//
// Steps:
//  1. place-call — play bad_fmt.wav, then the good fixture, then hangup
//  2. answer-record-and-wait-end
//  3. assert-audio-content — the fixture after the bad file was heard
func TestVerb_Play_MalformedWavKeepsServerUp(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	ctx := WithTimeout(t, 40*time.Second)
	uas := claimUAS(t, ctx)

	s := Step(t, "place-call")
	verbs := []map[string]any{
		V("play", "url", webhookSrv.PublicURL()+"/static/bad_fmt.wav"),
		V("play", "url", playFixtureURL()),
		V("hangup"),
	}
	call := placeCallTo(ctx, t, uas, WithWarmup(verbs), withTimeLimit(25))
	s.Done()

	s = Step(t, "answer-record-and-wait-end")
	wav := AnswerRecordAndWaitEnded(s, ctx, call, WithRecord("play-bad-wav"), WithSilence())
	s.Done()

	s = Step(t, "assert-audio-content")
	AssertTranscriptContains(s, ctx, wav, "sun")
	s.Done()
}

// TestVerb_Play_HangupReleasesHTTPStream — the caller hangs up while an http
// play is still streaming; the media server must close that download. A
// leaked one stays open forever (socket + cache temp file per call).
//
// Steps:
//  1. place-call
//  2. answer-and-wait-stream — play of an endless /stream/ url has started
//  3. caller-hangup
//  4. assert-stream-closed — the url's connection closes within 10s
func TestVerb_Play_HangupReleasesHTTPStream(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	ctx := WithTimeout(t, 60*time.Second)
	uas := claimUAS(t, ctx)
	id := fmt.Sprintf("play-hangup-%d", time.Now().UnixNano())

	s := Step(t, "place-call")
	verbs := []map[string]any{V("play", "url", webhookSrv.PublicURL()+"/stream/"+id+".r8")}
	call := placeCallTo(ctx, t, uas, WithWarmup(verbs), withTimeLimit(40))
	s.Done()

	s = Step(t, "answer-and-wait-stream")
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	waitStream(s, ctx, id, func(opened, _ int) bool { return opened > 0 }, 20*time.Second)
	time.Sleep(3 * time.Second)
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

func waitStream(s *StepCtx, ctx context.Context, id string, ok func(opened, open int) bool, within time.Duration) {
	deadline := time.Now().Add(within)
	for {
		opened, open := webhookSrv.StreamStats(id)
		if ok(opened, open) {
			s.Logf("stream %s: opened=%d open=%d", id, opened, open)
			return
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			s.Fatalf("stream %s: opened=%d open=%d after %s", id, opened, open, within)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// TestVerb_Play_BadURLInListReleasesStream — a play url list whose second
// entry is invalid fails play.start; the first url, already downloading, must
// still be closed by the media server.
//
// Steps:
//  1. place-call — play [endless /stream/ url, invalid silence url], then pause
//  2. answer-and-wait-stream — the first url was fetched
//  3. assert-stream-closed — its connection closes within 10s, call still up
func TestVerb_Play_BadURLInListReleasesStream(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	ctx := WithTimeout(t, 60*time.Second)
	uas := claimUAS(t, ctx)
	id := fmt.Sprintf("play-badurl-%d", time.Now().UnixNano())

	s := Step(t, "place-call")
	verbs := []map[string]any{
		V("play", "url", []string{webhookSrv.PublicURL() + "/stream/" + id + ".r8", "silence://?duration=bad"}),
		V("pause", "length", 20),
	}
	call := placeCallTo(ctx, t, uas, WithWarmup(verbs), withTimeLimit(40))
	defer call.Hangup()
	s.Done()

	s = Step(t, "answer-and-wait-stream")
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	waitStream(s, ctx, id, func(opened, _ int) bool { return opened > 0 }, 20*time.Second)
	s.Done()

	s = Step(t, "assert-stream-closed")
	waitStream(s, ctx, id, func(_, open int) bool { return open == 0 }, 10*time.Second)
	s.Done()
}

var (
	sdpMLineRe  = regexp.MustCompile(`(?m)^(m=audio \d+ [A-Z/]+)( \d+)+\r?$`)
	sdpRtpmapRe = regexp.MustCompile(`^a=(rtpmap|fmtp):(\d+)`)
)

// g722Offer rewrites sdp into an offer of G722 (+ telephone-event 101) only.
func g722Offer(sdp []byte) []byte {
	var out []string
	for _, l := range strings.Split(strings.TrimRight(string(sdp), "\r\n"), "\n") {
		l = strings.TrimRight(l, "\r")
		if m := sdpRtpmapRe.FindStringSubmatch(l); m != nil && m[2] != "101" {
			continue
		}
		if sdpMLineRe.MatchString(l) {
			l = sdpMLineRe.ReplaceAllString(l, "${1} 9 101")
			out = append(out, l, "a=rtpmap:9 G722/8000")
			continue
		}
		out = append(out, l)
	}
	return []byte(strings.Join(out, "\r\n") + "\r\n")
}

// TestVerb_Play_CodecReinviteReleasesStream — the caller re-INVITEs to a codec
// with a different sample rate (PCMU -> G722) mid-play, so the media server
// rebuilds the session; the play on the old session must be released (it ends).
//
// Steps:
//  1. invite-app — UAC INVITE to an app that plays an endless /stream/ url
//  2. wait-stream — the url was fetched
//  3. reinvite-g722 — in-dialog re-INVITE offering only G722; assert 200
//  4. assert-stream-closed — the url's connection closes within 10s
func TestVerb_Play_CodecReinviteReleasesStream(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	ctx := WithTimeout(t, 60*time.Second)
	uas := claimUAS(t, ctx)
	id := fmt.Sprintf("play-rekey-%d", time.Now().UnixNano())

	s := Step(t, "invite-app")
	testID := t.Name()
	sess := webhookReg.New(testID)
	t.Cleanup(func() { webhookReg.Release(testID) })
	sess.ScriptCallHook(webhook.Script{
		V("answer"),
		V("play", "url", webhookSrv.PublicURL()+"/stream/"+id+".r8"),
		// the re-key ends the play; a hangup here would race the re-INVITE answer
		V("pause", "length", 20),
	})
	suffix := strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(t.Name(), "Test"), "_", "-"))
	appSID := provisionWebhookApp(t, ctx, suffix)
	call := inviteAppMode(s, ctx, uas, appSID, testID, "")
	defer call.Hangup()
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	s.Done()

	s = Step(t, "wait-stream")
	waitStream(s, ctx, id, func(opened, _ int) bool { return opened > 0 }, 20*time.Second)
	time.Sleep(2 * time.Second)
	s.Done()

	s = Step(t, "reinvite-g722")
	offer := g722Offer(call.LocalSDP())
	s.Logf("re-INVITE offer:\n%s", offer)
	reCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := call.SendReinviteWithSDP(reCtx, offer, nil)
	if err != nil {
		s.Fatalf("SendReinviteWithSDP: %v", err)
	}
	s.Logf("re-INVITE final response: %d %s; answer SDP:\n%s", res.StatusCode, res.Reason, res.Body())
	if res.StatusCode != 200 {
		s.Fatalf("re-INVITE: got %d %s, want 200", res.StatusCode, res.Reason)
	}
	if !strings.Contains(string(res.Body()), "G722") {
		s.Fatalf("answer did not select G722, the media server never re-keyed:\n%s", res.Body())
	}
	s.Done()

	s = Step(t, "assert-stream-closed")
	waitStream(s, ctx, id, func(_, open int) bool { return open == 0 }, 10*time.Second)
	s.Done()
}
