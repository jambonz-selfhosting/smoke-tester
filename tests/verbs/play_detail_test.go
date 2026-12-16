//go:build detail

package verbs

import (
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
