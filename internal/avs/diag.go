package avs

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"

	"github.com/bboe/overdub/internal/opus"
	"github.com/bboe/overdub/internal/untrustedlog"
)

type diagTap struct {
	mu        sync.Mutex
	id        int64
	mode      string
	body      io.ReadCloser
	w         *watcher
	newDec    func() (decoder, error)
	parsed    bool
	recognize bool
	dec       decoder
	audio     []byte
	first     []byte
	bytes     int
	packets   int
	errors    int
	zero      int
	peak      int16
	secPeak   int16
	secN      int
	peaks     []string
	done      bool
}

func (r *Relay) tap(id int64, boundary string, body io.ReadCloser) io.ReadCloser {
	mode := "pass through"
	switch {
	case r.intercepting.Load():
		mode = "intercept"
	case r.watching.Load():
		mode = "monitor"
	}
	t := &diagTap{id: id, mode: mode, body: body, newDec: r.decoder}
	t.w = newWatcher(boundary, t.part)
	t.w.onAudio = t.onAudio
	return t
}

func (t *diagTap) Read(p []byte) (int, error) {
	n, err := t.body.Read(p)
	t.mu.Lock()
	defer t.mu.Unlock()
	if n > 0 && !t.done {
		t.w.Write(p[:n])
	}
	if err != nil {
		t.finish()
	}
	return n, err
}

func (t *diagTap) Close() error {
	t.mu.Lock()
	t.finish()
	t.mu.Unlock()
	return t.body.Close()
}

func (t *diagTap) part(part []byte) {
	if t.parsed {
		return
	}
	t.parsed = true
	var msg struct {
		Event struct {
			Header struct {
				Namespace string `json:"namespace"`
				Name      string `json:"name"`
			} `json:"header"`
			Payload json.RawMessage `json:"payload"`
		} `json:"event"`
	}
	if json.Unmarshal(part, &msg) != nil {
		return
	}
	h := msg.Event.Header
	if h.Namespace != "SpeechRecognizer" || h.Name != "Recognize" {
		return
	}
	t.recognize = true
	payload := string(msg.Event.Payload)
	if len(payload) > 1024 {
		payload = payload[:1024]
	}
	log.Printf("diag: req %d (%s): Recognize payload %s", t.id, t.mode, payload)
	dec, err := t.newDec()
	if err != nil {
		log.Printf("diag: req %d: no decoder: %s", t.id, untrustedlog.Cut(err.Error()))
		return
	}
	t.dec = dec
}

func (t *diagTap) onAudio(b []byte) {
	if !t.recognize {
		return
	}
	t.bytes += len(b)
	if len(t.first) < 2*opus.PacketBytes {
		t.first = append(t.first, b[:min(len(b), 2*opus.PacketBytes-len(t.first))]...)
	}
	if t.dec == nil {
		return
	}
	t.audio = append(t.audio, b...)
	packets, rest := opus.Split(t.audio)
	for _, packet := range packets {
		t.packets++
		pcm, err := t.dec.Decode(packet)
		if err != nil {
			t.errors++
			continue
		}
		zero := true
		for _, v := range pcm {
			if v != 0 {
				zero = false
			}
			a := v
			if a < 0 {
				a = -max(a, -32767)
			}
			t.peak = max(t.peak, a)
			t.secPeak = max(t.secPeak, a)
		}
		if zero {
			t.zero++
		}
		t.secN += len(pcm)
		if t.secN >= opus.Rate {
			t.peaks = append(t.peaks, fmt.Sprint(t.secPeak))
			t.secN, t.secPeak = 0, 0
		}
	}
	t.audio = append(t.audio[:0], rest...)
}

func (t *diagTap) finish() {
	if t.done {
		return
	}
	t.done = true
	if !t.recognize {
		return
	}
	if t.secN > 0 {
		t.peaks = append(t.peaks, fmt.Sprint(t.secPeak))
	}
	log.Printf("diag: req %d (%s): audio %d bytes, %d packets, %d decode errors, %d all-zero, %d left over, peak %d, per second [%s], first bytes % x",
		t.id, t.mode, t.bytes, t.packets, t.errors, t.zero, len(t.audio), t.peak, strings.Join(t.peaks, " "), t.first)
	if t.dec != nil {
		t.dec.Close()
	}
}
