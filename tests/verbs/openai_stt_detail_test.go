//go:build detail

package verbs

import (
	"strings"
	"testing"
)

// Same flow on gpt-4o-transcribe, which endpoints server-side: pins that adding
// the client-endpointed family did not disturb it.
func TestVerb_Gather_Speech_OpenAI_ServerVad(t *testing.T) {
	gatherWithOpenaiRecognizer(t, serverEndpointedRecognizer)
}

// Same flow on gpt-transcribe, the replacement for gpt-4o-transcribe.
//
// Steps:
//  1. load-ground-truth
//  2. script-gather-speech-openai
//  3. place-call
//  4. answer-and-silence
//  5. wait-for-recognizer
//  6. send-wav
//  7. post-speech-silence
//  8. wait-action-gather-callback
//  9. hangup
//  10. assert-transcript
func TestVerb_Gather_Speech_OpenAI_GptTranscribe(t *testing.T) {
	gatherWithOpenaiRecognizer(t, gptTranscribeRecognizer)
}

// A model OpenAI does not know fails the gather with OpenAI's model_not_found,
// which proves openaiOptions.model reaches OpenAI (the transcripts look alike
// on every model). The gather ends before any speech, so no audio is sent.
//
// Steps:
//  1. load-ground-truth
//  2. script-gather-speech-openai
//  3. place-call
//  4. answer-and-silence
//  5. wait-for-recognizer
//  6. wait-action-gather-callback
//  7. hangup
//  8. assert-model-rejected
func TestVerb_Gather_Speech_OpenAI_InvalidModel(t *testing.T) {
	cb, ok := openaiGather(t, func() map[string]any {
		r := gptTranscribeRecognizer()
		r["openaiOptions"].(map[string]any)["model"] = "gpt-transcribe-jambonz-invalid"
		return r
	}, false)
	if !ok {
		return
	}
	s := Step(t, "assert-model-rejected")
	if body := string(cb.Body); !strings.Contains(body, "model_not_found") || extractTranscript(cb) != "" {
		s.Errorf("want a model_not_found failure and no transcript, got %s", body)
	}
	s.Done()
}
