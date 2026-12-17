//go:build detail

package verbs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jambonz-selfhosting/smoke-tester/internal/provision"
	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

// TestVerb_Agent_Minimax_Models — one echo turn on each other MiniMax model;
// MiniMax-M3 is the one that leaks <think> unless the adapter disables thinking.
func TestVerb_Agent_Minimax_Models(t *testing.T) {
	requireWebhook(t)
	if !minimaxAgentPreflight(t) {
		return
	}
	for _, model := range []string{"MiniMax-M4-Highspeed", "MiniMax-M4", "MiniMax-M3.1-Flash", "MiniMax-M3"} {
		t.Run(model, func(t *testing.T) {
			runMinimaxEchoTurn(t, agentVerbOpts{LLMModel: model, LLMApiKey: cfg.MinimaxAPIKey})
		})
	}
}

// TestVerb_Agent_Minimax_InvalidModel — MiniMax rejects an unknown model id, so
// the agent ends with llm_failure; proves the model id reaches the vendor.
func TestVerb_Agent_Minimax_InvalidModel(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	if !minimaxAgentPreflight(t) {
		return
	}

	ctx := WithTimeout(t, 120*time.Second)
	uas := claimUAS(t, ctx)
	wavs := ensurePromptWAVs(ctx, t, agentEchoPrompt)
	_, sess := claimSession(t)

	s := Step(t, "script-agent-verb-invalid-model")
	ScriptAgent(sess, agentVerbOpts{
		SystemPrompt: agentEchoSystemPrompt,
		LLMVendor:    "minimax",
		LLMModel:     "MiniMax-NoSuchModel",
		LLMApiKey:    cfg.MinimaxAPIKey,
		LLMFallback:  []map[string]any{},
	})
	s.Done()

	call := startAgentCall(ctx, t, uas, sess, "")
	all := speakAndWait(ctx, t, call, sess, "send-prompt", wavs[0], nil, func(c []webhook.Callback) bool {
		return findHook(c, "action/agent-complete") != nil
	})
	actionCB := awaitAgentComplete(ctx, t, sess, all)

	s = Step(t, "assert-llm-failure")
	if got := actionCB.String("completion_reason"); got != "llm_failure" {
		s.Errorf("completion_reason=%q, want llm_failure", got)
	}
	s.Done()
	_ = call.Hangup()
}

// TestVerb_Agent_ToolHook_MinimaxDeepSeekFlash — the tool call reaches the
// toolHook and the tool result is spoken back, so the tool round trip works
// without echoing the model's reasoning.
func TestVerb_Agent_ToolHook_MinimaxDeepSeekFlash(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	if !minimaxAgentPreflight(t) {
		return
	}

	ctx := WithTimeout(t, 150*time.Second)
	uas := claimUAS(t, ctx)

	const secretWord = "kingfisher"
	wavs := ensurePromptWAVs(ctx, t, "What is the secret word?")
	_, sess := claimSession(t)

	s := Step(t, "script-agent-verb-with-tool")
	ScriptAgent(sess, agentVerbOpts{
		SystemPrompt: "You are a voice assistant. You don't know any secret words. " +
			"The ONLY way to learn the secret word is to call the get_secret_word tool. " +
			"When the user asks for the secret word, immediately call get_secret_word. " +
			"After the tool returns, say exactly: The secret word for today is <word>. Then stop.",
		Tools: []map[string]any{{
			"name":        "get_secret_word",
			"description": "Returns the daily secret word. You MUST call this whenever the user asks for the secret word.",
			"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
		}},
		LLMVendor: "minimax",
		LLMModel:  minimaxLlmModel,
		LLMApiKey: cfg.MinimaxAPIKey,
	})
	sess.ScriptActionHookBody("agent-tool", []byte(`{"word":"`+secretWord+`"}`))
	SessionAckEmpty(sess, "agent-complete", "agent-turn")
	s.Done()

	call := startAgentCall(ctx, t, uas, sess, "")

	s = Step(t, "send-prompt-wav")
	if err := call.SendWAV(wavs[0]); err != nil {
		s.Fatalf("SendWAV: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence: %v", err)
	}
	s.Done()

	s = Step(t, "wait-for-tool-call")
	waitCtx, wcancel := context.WithTimeout(ctx, 30*time.Second)
	defer wcancel()
	toolCB, earlyCBs, err := WaitCallbackForCollecting(waitCtx, sess, "action/agent-tool")
	if err != nil {
		s.Fatalf("waiting for action/agent-tool: %v", err)
	}
	s.Logf("action/agent-tool body: %s", string(toolCB.Body))
	if got := toolCB.String("name"); got != "get_secret_word" {
		s.Errorf("tool name = %q, want get_secret_word", got)
	}
	replyPath := t.TempDir() + "/agent-tool-reply-window.pcm"
	if err := call.StartRecording(replyPath); err != nil {
		s.Fatalf("StartRecording: %v", err)
	}
	s.Done()

	s = Step(t, "wait-for-turn-end")
	teCtx, tecancel := context.WithTimeout(ctx, 45*time.Second)
	defer tecancel()
	seen := WaitCallbacksUntil(teCtx, sess, func(cbs []webhook.Callback) bool {
		return agentTurnEndNamesTool(append(earlyCBs, cbs...), "get_secret_word")
	})
	time.Sleep(2 * time.Second) // let the reply finish streaming into the recording
	call.StopRecording()
	s.Done()

	HangupAndWaitEnded(t, ctx, call)

	s = Step(t, "assert-secret-word-spoken")
	all := append(earlyCBs, seen...)
	if !agentEventResponseContains(all, secretWord) {
		s.Errorf("no agent event whose response contains %q; responses=%v", secretWord, agentEventResponses(all))
	}
	spokenMS, err := NonSilentMS(replyPath, 500)
	if err != nil {
		s.Fatalf("NonSilentMS: %v", err)
	}
	if spokenMS < 800 {
		s.Errorf("reply window carries only %dms of audio; TTS did not reach the caller", spokenMS)
	} else {
		s.Logf("reply window: %dms of non-silent audio", spokenMS)
	}
	s.Done()
}

// TestVerb_Agent_MinimaxDeepSeekFlash_StoredCredential — a minimax credential
// (no api_url) stored through the API: /test passes (a bad key fails), /models
// lists DeepSeek-Flash without the retired M2 models, and an agent using it by
// label answers.
func TestVerb_Agent_MinimaxDeepSeekFlash_StoredCredential(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	if !minimaxAgentPreflight(t) {
		return
	}

	ctx := WithTimeout(t, 150*time.Second)

	s := Step(t, "create-credentials")
	label := provision.Name("minimax-llm")
	sid := client.ManagedAccountLlmCredential(t, ctx, suite.AccountSID, map[string]any{
		"vendor": "minimax", "label": label, "api_key": cfg.MinimaxAPIKey,
	})
	badSID := client.ManagedAccountLlmCredential(t, ctx, suite.AccountSID, map[string]any{
		"vendor": "minimax", "label": provision.Name("minimax-llm-bad"), "api_key": "not-a-real-key",
	})
	s.Done()

	s = Step(t, "credential-test-endpoint")
	if got := minimaxLlmCredentialGet(ctx, s, sid, "test"); got["status"] != "ok" {
		s.Errorf("good key: test = %v, want status ok", got)
	}
	if got := minimaxLlmCredentialGet(ctx, s, badSID, "test"); got["status"] != "fail" {
		s.Errorf("bad key: test = %v, want status fail", got)
	} else {
		s.Logf("bad key reason: %v", got["reason"])
	}
	s.Done()

	s = Step(t, "credential-models")
	found := false
	if models, ok := minimaxLlmCredentialGet(ctx, s, sid, "models")["models"].([]any); ok {
		for _, m := range models {
			mm, _ := m.(map[string]any)
			id, _ := mm["id"].(string)
			if id == minimaxLlmModel {
				found = true
			}
			if strings.HasPrefix(id, "MiniMax-M2") {
				s.Errorf("retired model listed: %s", id)
			}
		}
		s.Logf("%d models listed", len(models))
	}
	if !found {
		s.Errorf("model list has no %s", minimaxLlmModel)
	}
	s.Done()

	uas := claimUAS(t, ctx)
	wavs := ensurePromptWAVs(ctx, t, agentEchoPrompt)
	_, sess := claimSession(t)

	s = Step(t, "script-agent-verb-minimax-label")
	ScriptAgent(sess, agentVerbOpts{
		SystemPrompt: agentEchoSystemPrompt,
		LLMVendor:    "minimax",
		LLMModel:     minimaxLlmModel,
		LLMLabel:     label,
		LLMNoAuth:    true,
	})
	s.Done()

	call := startAgentCall(ctx, t, uas, sess, "")
	cbs := speakAndWait(ctx, t, call, sess, "send-prompt", wavs[0], nil, func(c []webhook.Callback) bool {
		return len(findAgentEvents(c, "turn_end")) > 0
	})

	s = Step(t, "assert-llm-response-minimax-label")
	minimaxAssertEchoKeyword(s, findAgentEvents(cbs, "llm_response"))
	s.Done()
	_ = call.Hangup()
}

func minimaxLlmCredentialGet(ctx context.Context, s *StepCtx, sid, what string) map[string]any {
	raw, err := client.Request(ctx, http.MethodGet,
		fmt.Sprintf("/Accounts/%s/LlmCredentials/%s/%s", suite.AccountSID, sid, what), nil, "", http.StatusOK)
	if err != nil {
		s.Fatalf("GET %s %s: %v", what, sid, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		s.Fatalf("decode %s result: %v", what, err)
	}
	return out
}
