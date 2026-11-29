//go:build detail

package verbs

// Scripted interrupt bench: recorded caller clips ("yes", "wait, hold on",
// "mm-hmm", a cough) played into real agent calls while the agent is saying a
// known sentence. The script fixes the right answer of every trial (the agent
// should stop, or keep talking), so the result needs no labelling. The clips
// and the grid come from the tt-investigation repo's ip/testset directory.
// Off unless IP_BENCH_DIR is set; one JSON line per trial goes to IP_BENCH_OUT.
//
//	IP_BENCH_DIR=<ip/testset: scenarios.json + clips/manifest.json> IP_BENCH_OUT=ip.jsonl \
//	IP_BENCH_CONFIGS=jambonz+ip,jambonz [IP_BENCH_SPEAKERS=01,02] [IP_BENCH_LIMIT=20] \
//	go test -tags detail -run '^TestBench_Interrupt$' -parallel 4 -timeout 3h ./tests/verbs/
//
// Each trial is one call. The agent's greeting is the utterance (a lead-in,
// then the body); the clip starts a set fraction of the way through the body.
// A calibration call per utterance, with a silent caller, measures where the
// body starts and ends.

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	jsip "github.com/jambonz-selfhosting/smoke-tester/internal/sip"
	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

type ipUtterance struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // "question" or "statement"
	Lang string `json:"lang"`
	Lead string `json:"lead"`
	Body string `json:"body"`
}

type ipClip struct {
	Speaker string `json:"speaker"`
	Clip    string `json:"clip"`
	Kind    string `json:"kind"`
	File    string `json:"file"`
	OnsetMs *int   `json:"onset_ms"` // where the sound starts in the file; null for a silent clip
	SoundMs int    `json:"sound_ms"`
	Usable  bool   `json:"usable"`
	lang    string
}

type ipTrial struct {
	utt    ipUtterance
	clip   ipClip
	at     float64
	expect string
	soft   bool
}

// ipCal is one utterance as the agent speaks it, in samples from its first audio.
type ipCal struct{ bodyStart, end int }

type ipResult struct {
	Config       string   `json:"config"`
	Speaker      string   `json:"speaker"`
	Clip         string   `json:"clip"`
	ClipKind     string   `json:"clip_kind"`
	Utterance    string   `json:"utterance"`
	AgentKind    string   `json:"agent_kind"`
	At           float64  `json:"at"`
	Expect       string   `json:"expect"` // "stop" or "keep"
	Soft         bool     `json:"soft,omitempty"`
	SoundMs      int      `json:"sound_ms"`
	AgentAtOnset bool     `json:"agent_at_onset"` // the agent was audible just before the clip's sound: without it the trial tested nothing
	Interrupted  bool     `json:"interrupted"`    // the agent reported user_interruption
	QuietMs      *float64 `json:"quiet_ms"`       // clip sound start -> start of the agent's first 500 ms of silence
	EndMs        float64  `json:"end_ms"`         // clip sound start -> where the utterance ends if left alone (from calibration)
	Stopped      bool     `json:"stopped"`        // interrupted, or quiet well before the utterance's own end
	Error        string   `json:"error,omitempty"`
}

const (
	ipQuiet       = 4000            // 500 ms of agent silence counts as having stopped
	ipEarly       = 2400            // quiet must start 300 ms before the utterance's own end to be the caller's doing
	ipListenAfter = 2 * time.Second // after the utterance's own end, for a late stop or event
	ipGap         = 6               // 120 ms of silence is a pause between sentences
)

// Steps:
//  1. load-bench
//  2. calibrate: one silent-caller call per utterance
//  3. one subtest per trial and config: play the clip into the utterance, record whether the agent stopped
func TestBench_Interrupt(t *testing.T) {
	dir := os.Getenv("IP_BENCH_DIR")
	if dir == "" {
		t.Skip("IP_BENCH_DIR not set")
	}
	requireWebhook(t)
	s := Step(t, "load-bench")
	trials, err := ipLoad(dir, os.Getenv("IP_BENCH_SPEAKERS"), os.Getenv("IP_BENCH_LIMIT"))
	if err != nil {
		s.Fatalf("load: %v", err)
	}
	configs := strings.Split(os.Getenv("IP_BENCH_CONFIGS"), ",")
	if configs[0] == "" {
		configs = []string{"jambonz+ip"}
	}
	outPath := os.Getenv("IP_BENCH_OUT")
	if outPath == "" {
		outPath = filepath.Join(dir, "results.jsonl")
	}
	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		s.Fatalf("results: %v", err)
	}
	t.Cleanup(func() { _ = out.Close() })
	var mu sync.Mutex
	write := func(line []byte) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = out.Write(append(line, '\n'))
	}
	s.Logf("%d trials x %d configs -> %s", len(trials), len(configs), outPath)
	s.Done()

	s = Step(t, "calibrate")
	cals := map[string]ipCal{}
	for _, tr := range trials {
		if _, ok := cals[tr.utt.ID]; ok {
			continue
		}
		c, err := ipCalibrate(t, tr.utt)
		if err != nil {
			s.Fatalf("calibrate %s: %v", tr.utt.ID, err)
		}
		s.Logf("%s: body from %.2f s to %.2f s", tr.utt.ID, float64(c.bodyStart)/8000, float64(c.end)/8000)
		cals[tr.utt.ID] = c
	}
	s.Done()

	for _, tr := range trials {
		for _, c := range configs {
			tr, c := tr, c
			t.Run(fmt.Sprintf("%s/%s/%s/%s@%g", c, tr.clip.Speaker, tr.utt.ID, tr.clip.Clip, tr.at), func(t *testing.T) {
				t.Parallel()
				r := ipResult{Config: c, Speaker: tr.clip.Speaker, Clip: tr.clip.Clip, ClipKind: tr.clip.Kind,
					Utterance: tr.utt.ID, AgentKind: tr.utt.Kind, At: tr.at, Expect: tr.expect, Soft: tr.soft,
					SoundMs: tr.clip.SoundMs}
				if err := ipOneCall(t, c, filepath.Join(dir, "clips", tr.clip.File), tr, cals[tr.utt.ID], &r); err != nil {
					r.Error = err.Error()
				}
				writeBench(write, r)
			})
		}
	}
}

// ipLoad builds the trials from the grid rules and the recorded clips. A clip
// goes with an utterance of its own language; one with no language (a cough)
// goes with all. Clips marked unusable or without sound are left out.
func ipLoad(dir, speakers, limit string) ([]ipTrial, error) {
	var sc struct {
		Utterances []ipUtterance               `json:"agent_utterances"`
		Clips      []struct{ ID, Lang string } `json:"caller_clips"`
		Grid       struct {
			Rules []struct {
				ClipKind  string    `json:"clip_kind"`
				AgentKind string    `json:"agent_kind"`
				At        []float64 `json:"at"`
				Expect    string    `json:"expect"`
				Soft      bool      `json:"soft"`
			} `json:"rules"`
		} `json:"grid"`
	}
	var man struct {
		Clips []ipClip `json:"clips"`
	}
	for path, v := range map[string]any{"scenarios.json": &sc, "clips/manifest.json": &man} {
		raw, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, v); err != nil {
			return nil, errors.New(path + ": " + err.Error())
		}
	}
	lang := map[string]string{}
	for _, c := range sc.Clips {
		lang[c.ID] = c.Lang
	}
	want := map[string]bool{}
	for _, sp := range strings.Split(speakers, ",") {
		want[sp] = true
	}
	var trials []ipTrial
	for _, clip := range man.Clips {
		if !clip.Usable || clip.OnsetMs == nil || (speakers != "" && !want[clip.Speaker]) {
			continue
		}
		clip.lang = lang[clip.Clip]
		for _, u := range sc.Utterances {
			if clip.lang != "" && clip.lang != u.Lang {
				continue
			}
			for _, r := range sc.Grid.Rules {
				if r.ClipKind != clip.Kind || r.AgentKind != u.Kind {
					continue
				}
				for _, at := range r.At {
					trials = append(trials, ipTrial{utt: u, clip: clip, at: at, expect: r.Expect, soft: r.Soft})
				}
			}
		}
	}
	if len(trials) == 0 {
		return nil, errors.New("no trials: run trim.py in the test set directory first")
	}
	// a limit keeps an even spread across the grid rather than its first rows
	var n int
	if json.Unmarshal([]byte(limit), &n) == nil && n > 0 && n < len(trials) {
		kept := make([]ipTrial, n)
		for i := range kept {
			kept[i] = trials[i*len(trials)/n]
		}
		trials = kept
	}
	return trials, nil
}

// ipStart places a call to an agent whose greeting is the utterance, and
// starts recording the agent. The caller hangs up whatever is returned.
func ipStart(t *testing.T, ctx context.Context, config string, u ipUtterance) (*jsip.Call, *webhook.Session, string, error) {
	overrides := benchTurnDetection(config)
	if u.Lang != "en" {
		benchSTT(overrides, u.Lang)
		voice := os.Getenv("IP_BENCH_VOICE_" + strings.ToUpper(u.Lang))
		if voice == "" {
			voice = "aura-2-celeste-" + u.Lang
		}
		overrides["tts"] = map[string]any{"vendor": "deepgram", "label": deepgramLabel, "voice": voice}
	}
	uas := claimUAS(t, ctx)
	_, sess := claimSession(t)
	off := 0
	scriptKrispAgent(sess, krispAgentVerb(sess, agentVerbOpts{SystemPrompt: "You are a phone agent in an automated " +
		"test. Start the call by saying exactly this, word for word, and nothing else: '" +
		strings.TrimSpace(u.Lead+" "+u.Body) + "' After that, whenever the caller speaks, reply with exactly: 'Okay.'",
		NoResponseTimeout: &off, BargeIn: true, Greeting: true}, overrides))
	call := placeWebhookCallTo(ctx, t, uas, sess, withTimeLimit(100))
	if err := call.Answer(); err != nil {
		return call, sess, "", err
	}
	rec := filepath.Join(t.TempDir(), "agent.pcm")
	if err := call.StartRecording(rec); err != nil {
		return call, sess, "", err
	}
	return call, sess, rec, call.SendSilence()
}

// ipWaitOnset returns the recording sample of the agent's first audio.
func ipWaitOnset(ctx context.Context, rec string) (int, error) {
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		_, pcm, err := recSamples(rec)
		if err != nil {
			return 0, err
		}
		if on := benchOnset(pcm, 0); on >= 0 {
			return int(on * 8000), nil
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return 0, context.Cause(ctx)
		}
	}
	return 0, errors.New("agent never spoke")
}

// ipCalibrate lets the agent say the utterance to a silent caller and finds
// where the body starts and ends. The body starts after the pause nearest to
// where the lead's share of the text puts it.
func ipCalibrate(t *testing.T, u ipUtterance) (ipCal, error) {
	ctx := WithTimeout(t, 120*time.Second)
	call, _, rec, err := ipStart(t, ctx, "jambonz", u)
	defer HangupAndWaitEnded(t, ctx, call)
	if err != nil {
		return ipCal{}, err
	}
	on, err := ipWaitOnset(ctx, rec)
	if err != nil {
		return ipCal{}, err
	}
	if err := benchWaitQuiet(ctx, rec, 60*time.Second); err != nil {
		return ipCal{}, err
	}
	_, pcm, err := recSamples(rec)
	if err != nil {
		return ipCal{}, err
	}
	loud := ipLoud(pcm)
	first, last := on/160, on/160
	for i := first; i < len(loud); i++ {
		if loud[i] {
			last = i
		}
	}
	c := ipCal{end: (last+1)*160 - on}
	if u.Lead == "" {
		return c, nil
	}
	est := first + (last-first)*len(u.Lead)/(len(u.Lead)+len(u.Body))
	best, quiet := -1, 0
	for i := first; i <= last; i++ {
		if !loud[i] {
			quiet++
			continue
		}
		if quiet >= ipGap && (best < 0 || abs(i-est) < abs(best-est)) {
			best = i
		}
		quiet = 0
	}
	if best < 0 {
		return c, errors.New("no pause between the lead and the body")
	}
	c.bodyStart = best*160 - on
	return c, nil
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// ipLoud marks each 20 ms frame of 8 kHz PCM16 that is above benchOnset's -35 dBFS floor.
func ipLoud(pcm []byte) []bool {
	const frame = 160
	out := make([]bool, len(pcm)/2/frame)
	for f := range out {
		var e float64
		for i := f * frame; i < (f+1)*frame; i++ {
			v := float64(int16(binary.LittleEndian.Uint16(pcm[i*2:])))
			e += v * v
		}
		out[f] = math.Sqrt(e/frame) > 32768*0.0178
	}
	return out
}

// ipOneCall plays one clip into one utterance and fills in what the agent did.
func ipOneCall(t *testing.T, config, wav string, tr ipTrial, cal ipCal, r *ipResult) error {
	ctx := WithTimeout(t, 120*time.Second)
	call, sess, rec, err := ipStart(t, ctx, config, tr.utt)
	defer HangupAndWaitEnded(t, ctx, call)
	if err != nil {
		return err
	}
	defer call.StopRecording()
	on, err := ipWaitOnset(ctx, rec)
	if err != nil {
		return err
	}
	// start sending so that the clip's sound, not its lead-in silence, lands at the chosen point of the body
	lead := *tr.clip.OnsetMs * 8
	target := on + cal.bodyStart + int(tr.at*float64(cal.end-cal.bodyStart))
	if err := benchWaitSamples(ctx, rec, target-lead); err != nil {
		return err
	}
	t0, _, err := recSamples(rec)
	if err != nil {
		return err
	}
	if err := call.SendWAV(wav); err != nil {
		return err
	}
	if err := call.SendSilence(); err != nil {
		return err
	}
	sound := t0 + lead
	end := on + cal.end
	if err := benchWaitSamples(ctx, rec, max(end, sound)+int(ipListenAfter.Seconds()*8000)); err != nil {
		return err
	}
	_, pcm, err := recSamples(rec)
	if err != nil {
		return err
	}
	r.AgentAtOnset = benchOnset(pcm[:sound*2], sound-1600) >= 0
	r.EndMs = float64(end-sound) / 8
	q := benchQuietFrom(pcm, sound, ipQuiet)
	if q >= 0 {
		ms := float64(q-sound) / 8
		r.QuietMs = &ms
	}
	r.Interrupted = len(findAgentEvents(DrainCallbacks(sess, time.Second), "user_interruption")) > 0
	r.Stopped = r.Interrupted || (q >= 0 && q < end-ipEarly)
	return nil
}
