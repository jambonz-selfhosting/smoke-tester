// Tests for the `agent` verb on the native `minimax` LLM vendor (MiniMax
// API, incl. DeepSeek V4.1 Flash). MINIMAX_API_KEY unset = pass without
// exercising minimax (never t.Skip).
package verbs

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

const (
	minimaxLlmModel = "DeepSeek-Flash" // DeepSeek V4.1 Flash 1214
	// DeepSeek-Flash reasons before answering; ~2-3s to first token live.
	minimaxAgentTurnWait = 30 * time.Second
)

// TestVerb_Agent_MinimaxDeepSeekFlash — one echo turn on DeepSeek-Flash: the
// llm_response and turn_end events arrive and the reply echoes the prompt.
//
// Steps:
//  1. ensure-prompt-wav
//  2. script-agent-verb-minimax
//  3. send-prompt
//  4. assert-llm-response-minimax
//  5. assert-turn-end-minimax
func TestVerb_Agent_MinimaxDeepSeekFlash(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	if !minimaxAgentPreflight(t) {
		return
	}
	cbs := runMinimaxEchoTurn(t, agentVerbOpts{LLMModel: minimaxLlmModel, LLMApiKey: cfg.MinimaxAPIKey})

	s := Step(t, "assert-turn-end-minimax")
	turnEnds := findAgentEvents(cbs, "turn_end")
	if len(turnEnds) == 0 {
		s.Errorf("no turn_end event in %d agent events: %s", len(cbs), summarizeEventTypes(cbs))
	} else {
		s.Logf("turn_end latency: %v", turnEnds[0].JSON["latency"])
	}
	s.Done()
}

// runMinimaxEchoTurn speaks the echo prompt to a vendor-minimax agent and
// asserts the reply echoes it with no <think> text in it.
func runMinimaxEchoTurn(t *testing.T, opts agentVerbOpts) []webhook.Callback {
	t.Helper()
	ctx := WithTimeout(t, 120*time.Second)
	uas := claimUAS(t, ctx)
	wavs := ensurePromptWAVs(ctx, t, agentEchoPrompt)
	_, sess := claimSession(t)

	s := Step(t, "script-agent-verb-minimax")
	opts.SystemPrompt = agentEchoSystemPrompt
	opts.LLMVendor = "minimax"
	ScriptAgent(sess, opts)
	s.Done()

	call := startAgentCall(ctx, t, uas, sess, "")
	defer func() { _ = call.Hangup() }()
	waitCtx, cancel := context.WithTimeout(ctx, minimaxAgentTurnWait+10*time.Second)
	defer cancel()
	cbs := speakAndWait(waitCtx, t, call, sess, "send-prompt", wavs[0], nil, func(c []webhook.Callback) bool {
		return len(findAgentEvents(c, "turn_end")) > 0
	})

	s = Step(t, "assert-llm-response-minimax")
	minimaxAssertEchoKeyword(s, findAgentEvents(cbs, "llm_response"))
	s.Done()
	return cbs
}

func minimaxAgentPreflight(t *testing.T) bool {
	t.Helper()
	if !cfg.HasMinimax() {
		t.Log("MINIMAX_API_KEY not set — passing without exercising minimax agent LLM")
		return false
	}
	if !cfg.HasDeepgram() || deepgramLabel == "" {
		t.Log("Deepgram STT/TTS not available — passing without exercising minimax agent LLM")
		return false
	}
	return true
}

// minimaxAssertEchoKeyword fails unless some llm_response holds one of the
// echo prompt's keywords, and fails on any <think> text (TTS would speak it).
func minimaxAssertEchoKeyword(s *StepCtx, events []webhook.Callback) {
	if len(events) == 0 {
		s.Errorf("no llm_response events")
		return
	}
	var all string
	for _, e := range events {
		all += " " + strings.ToLower(e.String("response"))
	}
	if strings.Contains(all, "<think>") {
		s.Errorf("response carries <think> text: %q", truncate(all, 200))
	}
	for _, kw := range []string{"alpha", "bravo", "charlie", "delta"} {
		if strings.Contains(all, kw) {
			s.Logf("response matched %q: %q", kw, truncate(all, 120))
			return
		}
	}
	s.Errorf("no response contains alpha/bravo/charlie/delta: %q", truncate(all, 200))
}
