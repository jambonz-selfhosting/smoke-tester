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

// ipCal is one utterance as the agent speaks it with nobody interrupting: where the
// body starts and ends, in samples from its first audio, and which 20 ms frames are
// loud. A long utterance has pauses between sentences; the map is what tells a
// pause from the agent stopping.
type ipCal struct {
	bodyStart, end int
	loud           []bool
}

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
	Aligned      float64  `json:"aligned"`        // share of 20 ms frames before the clip where this call matches the calibration call: low means the timing below is not to be trusted
	Interrupted  bool     `json:"interrupted"`    // the agent reported user_interruption
	QuietMs      *float64 `json:"quiet_ms"`       // clip sound start -> start of the first 500 ms where the agent is silent and the calibration call was speaking
	EndMs        float64  `json:"end_ms"`         // clip sound start -> where the utterance ends if left alone (from calibration)
	Stopped      bool     `json:"stopped"`        // interrupted, or quiet well before the utterance's own end
	Error        string   `json:"error,omitempty"`
}

const (
	ipQuiet       = 4000            // 500 ms of agent silence counts as having stopped
	ipEarly       = 2400            // quiet must start 300 ms before the utterance's own end to be the caller's doing
	ipListenAfter = 2 * time.Second // after the utterance's own end, for a late stop or event
	ipGap         = 3               // 60 ms of silence can be the pause between the lead and the body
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
	bad := map[string]string{} // utterance -> why it could not be calibrated; its trials are written as errors
	for _, tr := range trials {
		if _, ok := cals[tr.utt.ID]; ok || bad[tr.utt.ID] != "" {
			continue
		}
		var c ipCal
		var err error
		// a subtest, so the call's timeout ends with the call and not with the whole bench
		t.Run("calibrate/"+tr.utt.ID, func(t *testing.T) { c, err = ipCalibrate(t, tr.utt) })
		if err != nil {
			s.Logf("calibrate %s FAILED, its trials are skipped: %v", tr.utt.ID, err)
			bad[tr.utt.ID] = "calibration: " + err.Error()
			continue
		}
		s.Logf("%s: body from %.2f s to %.2f s", tr.utt.ID, float64(c.bodyStart)/8000, float64(c.end)/8000)
		cals[tr.utt.ID] = c
	}
	s.Done()

	if len(cals) == 0 {
		s.Fatalf("no utterance could be calibrated")
	}
	for _, tr := range trials {
		for _, c := range configs {
			tr, c := tr, c
			if why := bad[tr.utt.ID]; why != "" {
				writeBench(write, ipResult{Config: c, Speaker: tr.clip.Speaker, Clip: tr.clip.Clip, ClipKind: tr.clip.Kind,
					Utterance: tr.utt.ID, AgentKind: tr.utt.Kind, At: tr.at, Expect: tr.expect, Soft: tr.soft,
					SoundMs: tr.clip.SoundMs, Error: why})
				continue
			}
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
	c := ipCal{end: (last+1)*160 - on, loud: loud[first : last+1]}
	if u.Lead == "" {
		return c, nil
	}
	// The lead ends at the longest pause near its share of the text. A fast voice
	// leaves under 120 ms there, so any pause of 60 ms or more counts and the
	// longest wins; a fixed minimum made a 100 ms pause fail the whole utterance.
	est := first + (last-first)*len(u.Lead)/(len(u.Lead)+len(u.Body))
	span := (last - first) / 4
	best, bestLen, quiet := -1, 0, 0
	for i := first; i <= last; i++ {
		if !loud[i] {
			quiet++
			continue
		}
		if quiet >= ipGap && quiet > bestLen && abs(i-est) <= span {
			best, bestLen = i, quiet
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
	target := on + ipPlace(cal, cal.bodyStart+int(tr.at*float64(cal.end-cal.bodyStart)))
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
	var got []bool
	if on/160 < len(pcm)/320 {
		got = ipLoud(pcm[on/160*320:])
	}
	at := (sound - on) / 160
	same := 0
	for f := 0; f < at && f < len(got) && f < len(cal.loud); f++ {
		if got[f] == cal.loud[f] {
			same++
		}
	}
	if at > 0 {
		r.Aligned = math.Round(float64(same)/float64(at)*100) / 100
	}
	q := ipStopFrame(got, cal.loud, at)
	if q >= 0 {
		ms := float64(q-at) * 20
		r.QuietMs = &ms
	}
	r.Interrupted = len(findAgentEvents(DrainCallbacks(sess, time.Second), "user_interruption")) > 0
	r.Stopped = r.Interrupted || (q >= 0 && q*160 < cal.end-ipEarly)
	return nil
}

// ipPlace moves a point of the utterance (samples from its first audio) forward to
// where the calibration call is speaking from 200 ms before to 500 ms after, so a
// clip never starts in a pause between sentences. It looks at most 2 s ahead.
func ipPlace(cal ipCal, at int) int {
	for f := at / 160; f < at/160+100 && f+25 < len(cal.loud); f++ {
		ok := f >= 10
		for k := f - 10; ok && k < f+25; k++ {
			ok = cal.loud[k]
		}
		if ok {
			return f * 160
		}
	}
	return at
}

// ipStopFrame is the first frame at or after from where the agent is silent for
// 500 ms while the calibration call was speaking for most of that time: the agent
// stopped, it is not a pause in the sentence. -1 when it never does.
func ipStopFrame(got, cal []bool, from int) int {
	const win = ipQuiet / 160
	for f := from; f+win <= len(got) && f+win <= len(cal); f++ {
		g, c := 0, 0
		for k := f; k < f+win; k++ {
			if got[k] {
				g++
			}
			if cal[k] {
				c++
			}
		}
		if g == 0 && c >= win*6/10 {
			return f
		}
	}
	return -1
}
