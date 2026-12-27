package avs

import (
	"math"
	"testing"
)

func tone(peak float64, samples int) []int16 {
	pcm := make([]int16, samples)
	for i := range pcm {
		pcm[i] = int16(peak * math.Sin(2*math.Pi*float64(i)/40))
	}
	return pcm
}

func loudest(pcm []int16) int {
	peak := 0
	for _, v := range pcm {
		peak = max(peak, int(math.Abs(float64(v))))
	}
	return peak
}

func TestAVoiceIsRaisedToOneLevel(t *testing.T) {
	for _, c := range []struct {
		name      string
		peak      float64
		low, high int
	}{
		{"quiet", 100, 6300, 100 * maxGain},
		{"normal", 400, 15500, targetPeak},
		{"loud", 1250, 15500, targetPeak},
		{"full scale", math.MaxInt16, 15500, targetPeak},
	} {
		l := newLeveler()
		l.apply(tone(c.peak, sendSamples))
		if got := loudest(l.apply(tone(c.peak, sendSamples))); got < c.low || got > c.high {
			t.Errorf("%s: a peak of %v came out at %d, want %d to %d", c.name, c.peak, got, c.low, c.high)
		}
	}
}

func TestASuddenShoutDoesNotWrap(t *testing.T) {
	l := newLeveler()
	l.apply(tone(50, sendSamples))
	in := tone(math.MaxInt16, sendSamples)
	in[0] = math.MinInt16
	out := l.apply(append([]int16(nil), in...))
	for i := range in {
		if int(in[i])*int(out[i]) < 0 {
			t.Fatalf("sample %d went from %d to %d", i, in[i], out[i])
		}
	}
}

func TestAPauseDoesNotRaiseTheNoise(t *testing.T) {
	l := newLeveler()
	l.apply(tone(1000, sendSamples))
	if got := loudest(l.apply(tone(10, sendSamples))); got > 10*targetPeak/1000 {
		t.Errorf("noise after speech came out at %d", got)
	}
}

func TestSilenceStaysSilent(t *testing.T) {
	l := newLeveler()
	if got := loudest(l.apply(make([]int16, sendSamples))); got != 0 {
		t.Errorf("silence came out at %d", got)
	}
	if l.gain != maxGain {
		t.Errorf("silence moved the gain to %v", l.gain)
	}
}
