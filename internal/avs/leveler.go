package avs

import "math"

const (
	maxGain    = 64
	targetPeak = 16000
)

type leveler struct {
	peak float64
	gain float64
}

func newLeveler() *leveler { return &leveler{gain: maxGain} }

func (l *leveler) apply(pcm []int16) []int16 {
	loudest := 0.0
	for _, v := range pcm {
		loudest = max(loudest, math.Abs(float64(v)))
	}
	if loudest == 0 {
		return pcm
	}
	l.peak = max(l.peak, loudest)
	from, to := l.gain, min(maxGain, targetPeak/l.peak)
	limit := math.MaxInt16 / loudest
	for i, v := range pcm {
		gain := from + (to-from)*float64(i+1)/float64(len(pcm))
		pcm[i] = int16(math.Round(float64(v) * min(gain, limit)))
	}
	l.gain = to
	return pcm
}
