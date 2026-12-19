//go:build detail

package verbs

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jambonz-selfhosting/smoke-tester/internal/tts"
	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

// TestVerb_Agent_ToolHook_OpenAI_GPT6 — TestVerb_Agent_ToolHook on gpt-6.x. Chat Completions
// rejects function tools there; needs @jambonz/llm with the Responses API path.
// The prompt asks for a full sentence: gpt-6 otherwise answers in one word, too short for the audio check.
func TestVerb_Agent_ToolHook_OpenAI_GPT6(t *testing.T) {
	t.Parallel()
	requireWebhook(t)

	if !cfg.HasOpenAI() {
		t.Skip("needs OPENAI_API_KEY")
	}

	s := Step(t, "preflight-skips")
	if !agentSkipPreflight(t, s) {
		return
	}
	s.Done()

	ctx := WithTimeout(t, 150*time.Second)
	uas := claimUAS(t, ctx)

	// secretWord is what the test's toolHook will return to the LLM. We
	// pick a phonetically-clean unique word that survives Deepgram TTS →
	// SIP → Deepgram STT without collision; "kingfisher" is unambiguous
	// and not common enough to be a false positive from background noise.
	const secretWord = "kingfisher"
	const promptText = "What is the secret word?"

	s = Step(t, "ensure-prompt-wav")
	wavPath, err := tts.EnsureWAV(ctx, "testdata/agent", promptText, tts.PromptOptions{
		Model: "aura-asteria-en",
	})
	if err != nil {
		s.Fatalf("EnsureWAV: %v", err)
	}
	s.Done()

	_, sess := claimSession(t)

	s = Step(t, "script-agent-verb-with-tool")
	tool := map[string]any{
		"name":        "get_secret_word",
		"description": "Returns the daily secret word. You MUST call this whenever the user asks for the secret word — you do NOT know the word yourself.",
		"parameters": map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
	systemPrompt := "You are a voice assistant. You don't know any secret words. " +
		"The ONLY way to learn the secret word is to call the get_secret_word tool. " +
		"When the user asks for the secret word, immediately call get_secret_word. " +
		"After the tool returns, say exactly: The secret word for today is <word>. Then stop."
	ScriptAgent(sess, agentVerbOpts{
		SystemPrompt: systemPrompt,
		Tools:        []map[string]any{tool},
		LLMVendor:    "openai",
		LLMModel:     "gpt-6.1-terra",
		LLMApiKey:    cfg.OpenAIAPIKey,
	})
	// agent-tool gets a JSON body (not a verb array): feature-server takes
	// our response body verbatim and feeds it to the LLM as the tool result.
	toolBody := []byte(`{"word":"` + secretWord + `"}`)
	sess.ScriptActionHookBody("agent-tool", toolBody)
	SessionAckEmpty(sess, "agent-complete", "agent-turn")
	s.Done()

	s = Step(t, "place-call")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(120))
	s.Done()

	s = Step(t, "answer-record-and-silence")
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	recPath := t.TempDir() + "/agent-tool-reply.pcm"
	if err := call.StartRecording(recPath); err != nil {
		s.Fatalf("StartRecording: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	s.Done()

	s = Step(t, "wait-for-stt")
	time.Sleep(1500 * time.Millisecond)
	s.Done()

	s = Step(t, "send-prompt-wav")
	if err := call.SendWAV(wavPath); err != nil {
		s.Fatalf("SendWAV: %v", err)
	}
	s.Done()

	s = Step(t, "wait-for-tool-call")
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence (post): %v", err)
	}
	// Tool call typically fires within 2-4s of the user transcript landing
	// (LLM emits tool_call as its first chunk). Routes back to THIS
	// session via the X-Test-Id query param we appended to the toolHook
	// URL — no _anon contention with parallel agent tests.
	waitCtx, wcancel := context.WithTimeout(ctx, 30*time.Second)
	defer wcancel()
	// Collect rather than discard: turn_end for this turn races the toolHook
	// POST, and WaitCallbackFor would throw it away (see the sibling test).
	toolCB, earlyCBs, err := WaitCallbackForCollecting(waitCtx, sess, "action/agent-tool")
	if err != nil {
		s.Fatalf("waiting for action/agent-tool: %v", err)
	}
	s.Logf("action/agent-tool body: %s", string(toolCB.Body))
	// Restart recording here so the reply audio gets its own file. The
	// cumulative Call.RMS/PCMBytesIn counters span the whole call and would
	// pass on any answered leg; a file bracketing just the reply is what
	// actually shows TTS reached the caller.
	call.StopRecording()
	replyPath := t.TempDir() + "/agent-tool-reply-window.pcm"
	if err := call.StartRecording(replyPath); err != nil {
		s.Fatalf("StartRecording (reply window): %v", err)
	}
	s.Done()

	s = Step(t, "assert-tool-payload")
	if got := toolCB.String("name"); got != "get_secret_word" {
		s.Errorf("tool name = %q, want %q", got, "get_secret_word")
	}
	if got := toolCB.String("tool_call_id"); got == "" {
		s.Errorf("tool_call_id missing in payload: %s", string(toolCB.Body))
	}
	// `arguments` must exist AND be empty (the tool is parameterless).
	// A regression that leaks system-prompt fragments / random tokens
	// into the args would have passed the old "non-nil" check but fails
	// here. Accept both `{}` (object) and `"{}"` (JSON-string) shapes
	// since some LLM vendors serialize differently.
	args := toolCB.NestedAny("arguments")
	if args == nil {
		s.Errorf("arguments missing in payload: %s", string(toolCB.Body))
	} else {
		switch v := args.(type) {
		case map[string]any:
			if len(v) != 0 {
				s.Errorf("arguments expected empty {}, got %v", v)
			}
		case string:
			t := strings.TrimSpace(v)
			if t != "" && t != "{}" {
				s.Errorf("arguments expected empty {}, got string %q", v)
			}
		default:
			s.Errorf("arguments has unexpected type %T: %v", args, args)
		}
	}
	s.Done()

	s = Step(t, "wait-for-turn-end")
	// Tool result fed back to LLM → second LLM round-trip → TTS streams the
	// word. Wait for the turn_end summary naming the tool rather than sleeping a
	// fixed budget: measurements on the sibling test show turn_end lands ~20-24s
	// after the tool call, so a 12s sleep truncated the recording this test then
	// reads. Callbacks are collected, not discarded.
	teCtx, tecancel := context.WithTimeout(ctx, 45*time.Second)
	defer tecancel()
	seen := WaitCallbacksUntil(teCtx, sess, func(cbs []webhook.Callback) bool {
		return agentTurnEndNamesTool(append(earlyCBs, cbs...), "get_secret_word")
	})
	if !agentTurnEndNamesTool(append(earlyCBs, seen...), "get_secret_word") {
		s.Logf("no turn_end naming get_secret_word within budget; %d callback(s) seen",
			len(earlyCBs)+len(seen))
	}
	// Short pad so TTS finishes streaming into the recording, then stop
	// recording explicitly rather than relying on teardown ordering.
	time.Sleep(2 * time.Second)
	call.StopRecording()
	s.Done()

	HangupAndWaitEnded(t, ctx, call)

	s = Step(t, "assert-secret-word-spoken")
	// Assert on the agent's own response text, not on STT of the reply audio.
	// Deepgram reliably mangles "kingfisher" out of Deepgram TTS over PCMU
	// ("skinfisher", "disking fisher", "skin fissure"), so a transcript check
	// here failed on a working tool round trip — the same trap the gptlive
	// test documents for "aardvark". The response field proves what matters:
	// the tool result was fed back and the agent spoke it.
	if !agentEventResponseContains(append(earlyCBs, seen...), secretWord) {
		s.Errorf("no agent event whose response contains %q; responses=%v",
			secretWord, agentEventResponses(append(earlyCBs, seen...)))
	}
	// Separately, the reply audio has to actually reach the caller. Kept
	// phonetics-free on purpose: this is a media check, not a speech check.
	// Measured over the reply window only — the whole-call counters would
	// pass on silence.
	spokenMS, err := NonSilentMS(replyPath, 500)
	if err != nil {
		s.Fatalf("NonSilentMS: %v", err)
	}
	// Runs measure ~1300ms of speech here. 800ms is clear of that margin while
	// staying far above anything stray frames could accumulate to across a
	// window this long — the point is that the reply was actually spoken, not
	// that a few samples crossed the threshold.
	if spokenMS < 800 {
		s.Errorf("reply window carries only %dms of audio; TTS did not reach the caller", spokenMS)
	} else {
		s.Logf("reply window: %dms of non-silent audio", spokenMS)
	}
	s.Done()
}

// TestVerb_Agent_Echo_OpenAI_GPT6 — the agent verb on OpenAI gpt-6.x echoes
// each turn. The verb sends maxTokens, which gpt-6.x accepts only as
// max_completion_tokens (@jambonz/llm >= 0.6.18).
func TestVerb_Agent_Echo_OpenAI_GPT6(t *testing.T) {
	t.Parallel()
	requireWebhook(t)

	if !cfg.HasOpenAI() {
		t.Skip("needs OPENAI_API_KEY")
	}
	s := Step(t, "preflight-skips")
	if !agentSkipPreflight(t, s) {
		return
	}
	s.Done()

	ctx := WithTimeout(t, 180*time.Second)
	uas := claimUAS(t, ctx)

	wavs := make([]string, len(agentEchoTurns))
	for i, turn := range agentEchoTurns {
		s = Step(t, "ensure-prompt-wav")
		path, err := tts.EnsureWAV(ctx, "testdata/agent", turn.prompt, tts.PromptOptions{
			Model: "aura-asteria-en",
		})
		if err != nil {
			s.Fatalf("EnsureWAV turn %d: %v", i+1, err)
		}
		wavs[i] = path
		s.Done()
	}

	_, sess := claimSession(t)

	s = Step(t, "script-agent-verb-openai-gpt6")
	// turn 2 lands ~12s after turn 1 ends; keep the default no-response nudge out of the way
	noResp := 30
	ScriptAgent(sess, agentVerbOpts{
		SystemPrompt:      agentEchoSystemPrompt,
		LLMVendor:         "openai",
		LLMModel:          "gpt-6.1-terra",
		LLMApiKey:         cfg.OpenAIAPIKey,
		NoResponseTimeout: &noResp,
	})
	s.Done()

	s = Step(t, "place-call")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(120))
	s.Done()

	s = Step(t, "answer-and-silence")
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	s.Done()

	WaitFor(t, "wait-for-stt", RecognizerArmDelayLong)

	for i, turn := range agentEchoTurns {
		recPath := filepath.Join(t.TempDir(), formatAgentTurnRecPath(i+1))

		s = Step(t, formatAgentTurnStep(i+1, "record-and-speak"))
		if err := call.StartRecording(recPath); err != nil {
			s.Fatalf("StartRecording: %v", err)
		}
		if err := call.SendSilence(); err != nil {
			s.Fatalf("SendSilence (pre): %v", err)
		}
		if err := call.SendWAV(wavs[i]); err != nil {
			s.Fatalf("SendWAV turn %d: %v", i+1, err)
		}
		if err := call.SendSilence(); err != nil {
			s.Fatalf("SendSilence (post): %v", err)
		}
		time.Sleep(LLMReplyWindow)
		call.StopRecording()
		s.Done()

		s = Step(t, formatAgentTurnStep(i+1, "assert-echo"))
		AssertTranscriptHasMost(s, ctx, recPath, 2, contentWords(turn.prompt)...)
		s.Done()
	}

	HangupAndWaitEnded(t, ctx, call)
}
