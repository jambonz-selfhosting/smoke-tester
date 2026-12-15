package webhook

import (
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

// streamMaxDuration caps one /stream/ response so a client that never closes
// cannot hang suite shutdown.
const streamMaxDuration = 3 * time.Minute

// streamTracker counts /stream/ requests per id, and how many are still open,
// so a test can tell whether the media server closed the connection.
type streamTracker struct {
	mu     sync.Mutex
	opened map[string]int
	open   map[string]int
}

var streams = streamTracker{opened: map[string]int{}, open: map[string]int{}}

// StreamStats reports how many /stream/<id>.r8 requests arrived and how many
// connections are still open.
func (s *Server) StreamStats(id string) (opened, open int) {
	streams.mu.Lock()
	defer streams.mu.Unlock()
	return streams.opened[id], streams.open[id]
}

// handleStream serves an endless raw 8 kHz PCM stream (/stream/<id>.r8) at 2x
// real time until the client disconnects. Play it to test a media server's
// release of in-flight http plays.
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSuffix(path.Base(r.URL.Path), ".r8")
	streams.mu.Lock()
	streams.opened[id]++
	streams.open[id]++
	streams.mu.Unlock()
	defer func() {
		streams.mu.Lock()
		streams.open[id]--
		streams.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	flusher, _ := w.(http.Flusher)
	// low-level noise rather than digital silence, so nothing treats it as empty
	chunk := make([]byte, 8000)
	for i := range chunk {
		if i%4 == 0 {
			chunk[i] = 8
		}
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(streamMaxDuration)
	for {
		if _, err := w.Write(chunk); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case <-deadline:
			return
		case <-tick.C:
		}
	}
}
