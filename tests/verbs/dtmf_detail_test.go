//go:build detail

package verbs

import (
	"testing"
	"time"
)

// TestVerb_Dtmf_Symbols — non-numeric digits "*#0".
func TestVerb_Dtmf_Symbols(t *testing.T) { expectDTMF(t, "*#0", "*#0", "dtmf-symbols", 3) }

// TestVerb_Dtmf_Pause — 'w' and 'W' pause 500ms and 1s between digits, as the
// schema documents; they must not drop the string.
func TestVerb_Dtmf_Pause(t *testing.T) {
	ev := expectDTMF(t, "1w2W3", "123", "dtmf-pause", 5)
	if len(ev) != 3 {
		return
	}
	plain := expectDTMF(t, "123", "123", "dtmf-nopause", 4)
	if len(plain) != 3 {
		return
	}
	g1, g2 := ev[1].Timestamp.Sub(ev[0].Timestamp), ev[2].Timestamp.Sub(ev[1].Timestamp)
	b1, b2 := plain[1].Timestamp.Sub(plain[0].Timestamp), plain[2].Timestamp.Sub(plain[1].Timestamp)
	t.Logf("gaps with pause: %v %v; without: %v %v", g1, g2, b1, b2)
	if d := g1 - b1; d < 400*time.Millisecond || d > 700*time.Millisecond {
		t.Errorf("'w' added %v between digits, want ~500ms", d)
	}
	if d := g2 - b2; d < 900*time.Millisecond || d > 1200*time.Millisecond {
		t.Errorf("'W' added %v between digits, want ~1s", d)
	}
}

// TestVerb_Dtmf_SkipsInvalid — characters that are not DTMF digits are
// skipped, not a reason to drop the whole string.
func TestVerb_Dtmf_SkipsInvalid(t *testing.T) {
	expectDTMF(t, "1 2-3,x", "123", "dtmf-skip-invalid", 4)
}
