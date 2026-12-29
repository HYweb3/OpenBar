package main

import (
	"math"

	"github.com/egoist/mygo/audio"
)

// newAlertSound is what plays the alerts' sound. Alerts firing together, or
// before it is over, sound once.
func newAlertSound() func() {
	const rate = 48000
	return audio.NewSound(rate, 1, chime(rate)).NewPlayer().Play
}

// chime is a bell's two notes, the second a fifth over the first, each struck
// and dying away: made here, so that no recording is needed.
func chime(rate int) []float32 {
	out := make([]float32, rate*7/10)
	for i := range out {
		at := float64(i) / float64(rate)
		v := 0.0
		for n, freq := range []float64{880, 1320} {
			if t := at - 0.13*float64(n); t > 0 {
				v += 0.3 * min(t/0.004, 1) * math.Exp(-t*8) * math.Sin(2*math.Pi*freq*t)
			}
		}
		out[i] = float32(v * min(float64(len(out)-1-i)/float64(rate)/0.02, 1)) // no click at its end
	}
	return out
}
