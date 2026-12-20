package bar

import (
	"math/rand"
	"strings"
	"time"
)

var previewWords = []string{
	"So", "in", "the", "overlay", "you", "should", "see", "your", "words",
	"appear", "live",
}

// previewSnapshots returns clean progressive prefixes for the scripted
// preview. No overlapping rolling tail is re-emitted: every snapshot only
// adds new words, matching a real live-preview snapshot string.
func previewSnapshots() []string {
	out := make([]string, 0, len(previewWords))
	for i := range previewWords {
		out = append(out, strings.Join(previewWords[:i+1], " "))
	}
	return out
}

// Preview replays a scripted fake session for design review; it never
// touches capture or the engine.
func (c *Controller) Preview() {
	emit := c.emit
	emit("state", map[string]string{"phase": "loading"})
	time.Sleep(700 * time.Millisecond)
	emit("state", map[string]string{"phase": "recording"})

	snapshots := previewSnapshots()
	for _, snapshot := range snapshots {
		emit("live", snapshot)
		emit("wave", fakeBars())
		time.Sleep(650 * time.Millisecond)
	}
	emit("state", map[string]string{"phase": "finishing"})
	emit("wave", flatBars())
	time.Sleep(1400 * time.Millisecond)
	emit("state", map[string]string{"phase": "done"})
	emit("final", map[string]any{
		"text":   strings.Join(previewWords, " "),
		"pasted": true,
	})
	select {}
}

func fakeBars() []float64 {
	bars := make([]float64, 12)
	for i := range bars {
		bars[i] = rand.Float64()*0.85 + 0.1
	}
	return bars
}

func flatBars() []float64 {
	bars := make([]float64, 12)
	for i := range bars {
		bars[i] = 0.08
	}
	return bars
}
