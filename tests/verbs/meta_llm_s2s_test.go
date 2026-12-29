// Tests for the `llm` verb with vendor "meta" (Meta Muse Realtime Voice).
//
// OPTIONAL vendor (config.HasMetaLlm): with META_LLM_API_KEY unset each test
// passes without exercising it. Deepgram synthesizes the caller's speech and
// transcribes the recorded replies.
//
// llmOptions.session_update is Meta's session object; response_create makes the
// agent speak first. The caller speaks only once the agent has greeted.
package verbs

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	jsip "github.com/jambonz-selfhosting/smoke-tester/internal/sip"
	"github.com/jambonz-selfhosting/smoke-tester/internal/tts"
	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

const (
	metaS2SEventHook = "action/llm-meta-event"
	// words the caller can only hear if response_create reached Meta
	metaS2SGreeting = "Say exactly this sentence and nothing else: Welcome to the Juniper Cafe pineapple line, how can I help?"
	// warmup pause + session setup + the greeting
	metaS2SGreetWait = 9 * time.Second
)

func metaS2SPreflight(t *testing.T) bool {
	s := Step(t, "preflight-skips")
	defer s.Done()
	if !cfg.HasMetaLlm() {
		t.Log("META_LLM_API_KEY not set — passing without exercising meta S2S")
		return false
	}
	if !cfg.HasDeepgram() {
		t.Log("Deepgram not available — passing without exercising meta S2S")
		return false
	}
	return true
}

// metaS2SVerb is the llm verb with an inline key, a greeting and the given session.
func metaS2SVerb(actionURL string, session map[string]any, extra ...any) map[string]any {
	args := []any{
		"vendor", "meta",
		"model", "muse-realtime-voice-1.0",
		"auth", map[string]any{"apiKey": cfg.MetaLlmAPIKey},
		"actionHook", actionURL,
		"llmOptions", map[string]any{
			"session_update":  session,
			"response_create": map[string]any{"instructions": metaS2SGreeting},
		},
	}
	return V("llm", append(args, extra...)...)
}

func metaS2SEvents(cbs []webhook.Callback, typ string) []webhook.Callback {
	var out []webhook.Callback
	for _, cb := range cbs {
		if cb.Hook == metaS2SEventHook && cb.String("type") == typ {
			out = append(out, cb)
		}
	}
	return out
}

func metaS2SCallerWAV(s *StepCtx, ctx context.Context, dir, text string) string {
	wav, err := tts.EnsureWAV(ctx, "testdata/"+dir, text, tts.PromptOptions{Model: "aura-asteria-en"})
	if err != nil {
		s.Fatalf("EnsureWAV: %v", err)
	}
	return wav
}

// metaS2SSpeak lets the agent greet, then plays the caller's line.
func metaS2SSpeak(s *StepCtx, call *jsip.Call, wav string) {
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence (pre): %v", err)
	}
	WaitFor(s.t, "let-model-greet", metaS2SGreetWait)
	if err := call.SendWAV(wav); err != nil {
		s.Fatalf("SendWAV: %v", err)
	}
	if err := call.SendSilence(); err != nil {
		s.Fatalf("SendSilence (post): %v", err)
	}
}

// TestVerb_LLM_Meta_ToolHook: the agent greets first, calls a function tool with
// an argument from the caller's speech, speaks the toolHook's result, and the
// eventHook carries Meta's events plus the normalized turn events.
func TestVerb_LLM_Meta_ToolHook(t *testing.T) {
	t.Parallel()
	requireWebhook(t)
	if !metaS2SPreflight(t) {
		return
	}
	ctx := WithTimeout(t, 180*time.Second)
	uas := claimUAS(t, ctx)
	_, sess := claimSession(t)

	s := Step(t, "script-llm-verb")
	promptWAV := metaS2SCallerWAV(s, ctx, "llm", llmWeatherUserPrompt)
	verb := metaS2SVerb(SessionURL(sess, "llm"), map[string]any{
		"instructions": llmWeatherSystemPrompt,
		"delegation": map[string]any{"type": "RESPONSES", "responses": map[string]any{
			"tools": []any{map[string]any{
				"type":        "function",
				"name":        "get_weather",
				"description": "Get the current weather conditions for a city. Call this whenever the user asks about weather.",
				"parameters": map[string]any{
					"type":       "object",
					"properties": map[string]any{"location": map[string]any{"type": "string", "description": "the city name"}},
					"required":   []string{"location"},
				},
			}},
		}},
	}, "toolHook", SessionURL(sess, "llm-meta-tool"),
		"eventHook", SessionURL(sess, "llm-meta-event"), "events", []string{"all"})
	sess.ScriptCallHook(WithWarmupScript(webhook.Script{verb, V("hangup")}))
	SessionAckEmpty(sess, "llm")
	SessionAckEmpty(sess, "llm-meta-event")
	sess.ScriptActionHookBodyFunc("llm-meta-tool", func(webhook.Callback) []byte {
		b, _ := json.Marshal(map[string]any{"weather": llmWeatherToolResult})
		return b
	})
	s.Done()

	s = Step(t, "place-call-and-speak")
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(90))
	if err := call.Answer(); err != nil {
		s.Fatalf("Answer: %v", err)
	}
	recPath := filepath.Join(t.TempDir(), "meta-tool.pcm")
	if err := call.StartRecording(recPath); err != nil {
		s.Fatalf("StartRecording: %v", err)
	}
	metaS2SSpeak(s, call, promptWAV)
	s.Done()

	s = Step(t, "collect-callbacks")
	cbs := DrainCallbacks(sess, 20*time.Second)
	call.StopRecording()
	s.Done()

	HangupAndWaitEnded(t, ctx, call)

	s = Step(t, "assert-tool-call")
	var tools []webhook.Callback
	for _, cb := range cbs {
		if cb.Hook == "action/llm-meta-tool" {
			tools = append(tools, cb)
		}
	}
	if len(tools) == 0 {
		s.Fatal("the toolHook was never called")
	}
	s.Logf("tool call: %s", tools[0].Body)
	if got := tools[0].String("name"); got != "get_weather" {
		s.Errorf("tool name=%q want get_weather", got)
	}
	if tools[0].String("tool_call_id") == "" {
		s.Errorf("tool call without tool_call_id")
	}
	if loc := strings.ToLower(tools[0].NestedString("args.location")); !strings.Contains(loc, "chicago") {
		s.Errorf("args.location=%q does not contain chicago", loc)
	}
	s.Done()

	s = Step(t, "assert-events")
	for _, typ := range []string{"session.created", "input_audio_buffer.speech_started", "delegation.tool_call",
		"output_audio.playback_started", "user_transcript", "llm_response"} {
		if len(metaS2SEvents(cbs, typ)) == 0 {
			s.Errorf("no %s event on the eventHook", typ)
		}
	}
	for _, typ := range []string{"response.output_audio.delta", "error"} {
		if evs := metaS2SEvents(cbs, typ); len(evs) > 0 {
			s.Errorf("unexpected %s on the eventHook: %.300s", typ, evs[0].Body)
		}
	}
	s.Done()

	s = Step(t, "assert-greeting-and-result-heard")
	AssertTranscriptHasMost(s, ctx, recPath, 2, "juniper", "pineapple", "hail")
	AssertTranscriptHasMost(s, ctx, recPath, 1, "hail")
	s.Done()
}
