package bar

import (
	"math/rand"
	"strings"
	"time"
)

// Preview replays a scripted fake session for design review; it never
// touches capture or the engine.
func (c *Controller) Preview() {
	emit := c.emit
	emit("state", map[string]string{"phase": "loading"})
	time.Sleep(700 * time.Millisecond)
	emit("state", map[string]string{"phase": "recording"})

	sentence := []string{"so", "so in", "so in the", "so in the overlay",
		"so in the overlay you", "so in the overlay you should",
		"so in the overlay you should see", "so in the overlay you should see your",
		"so in the overlay you should see your words", "so in the overlay you should see your words appear",
		"so in the overlay you should see your words appear live."}

	confirmed := ""
	for i := range sentence {
		partial := strings.Join(sentence[max(0, i-2):i+1], " ")
		emit("live", map[string]string{"confirmed": confirmed, "partial": partial})
		emit("wave", fakeBars())
		time.Sleep(650 * time.Millisecond)
		if i%3 == 2 {
			confirmed = strings.Join(sentence[:i+1], " ")
			emit("live", map[string]string{"confirmed": confirmed, "partial": ""})
		}
	}
	emit("live", map[string]string{"confirmed": strings.Join(sentence, " "), "partial": ""})
	emit("state", map[string]string{"phase": "finishing"})
	emit("wave", flatBars())
	time.Sleep(1400 * time.Millisecond)
	emit("state", map[string]string{"phase": "done"})
	emit("final", map[string]any{
		"text":   strings.Join(sentence, " "),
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
