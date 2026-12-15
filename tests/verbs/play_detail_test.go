//go:build detail

package verbs

import (
	"context"
	"fmt"
	"testing"
	"time"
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
