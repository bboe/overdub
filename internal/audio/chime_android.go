package audio

/*
#cgo LDFLAGS: -ldl
#include "audio.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"log"
	"math"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

var open atomic.Bool

type Chime struct {
	mu     sync.Mutex
	mix    *mixer
	rate   int
	clips  map[int]*clip
	errs   map[int]*clip
	stream atomic.Pointer[Stream]
	stop   chan struct{}
	done   chan struct{}
	closed bool
	output *outputFinder
	lagMS  func(rate int) int
	cut    float64
	clip   atomic.Uint64
	opened bool
	linger linger
	broken bool
	taken  int
	retry  time.Time
}

func NewChime(lagMS func(rate int) int, lingers bool) (*Chime, error) {
	if !open.CompareAndSwap(false, true) {
		return nil, errors.New("audio: a chime is already open, and the player is process-wide")
	}
	if C.audio_open(ChimeRate, ChimeChannels) != 0 {
		open.Store(false)
		return nil, errors.New("audio_open: the mixer would not open")
	}
	C.audio_close()
	clips, errs := map[int]*clip{}, map[int]*clip{}
	for _, rate := range Rates() {
		clips[rate] = &clip{pcm: decode(chimePCM(rate))}
		errs[rate] = &clip{pcm: decode(errorPCM(rate))}
	}
	c := &Chime{
		mix:    newMixer(),
		rate:   ChimeRate,
		clips:  clips,
		errs:   errs,
		output: newOutputFinder(),
		lagMS:  lagMS,
		linger: linger{on: lingers, bluetooth: func() bool { return overBluetooth(socketsPath) }},
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
	go c.write()
	return c, nil
}

func (c *Chime) Play() error { return c.sound(c.clips) }

func (c *Chime) PlayError() error { return c.sound(c.errs) }

func (c *Chime) sound(clips map[int]*clip) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("audio: play after close")
	}
	c.mix.start(clips[c.rate])
	return nil
}

func (c *Chime) OpenStream(rate int, say func(string, ...any)) (*Stream, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("audio: a stream after close")
	}
	if c.clips[rate] == nil {
		return nil, fmt.Errorf("audio: this player does not open at %d Hz", rate)
	}
	if held := c.stream.Load(); held != nil {
		if !held.Spent() {
			return nil, errors.New("audio: a stream is already open, and this player" +
				" holds one")
		}
		held.Close()
		c.stream.CompareAndSwap(held, nil)
	}
	s := &Stream{rate: rate, say: say, cut: c.cut, cutTo: c.cut}
	s.closer = func() { c.stream.CompareAndSwap(s, nil) }
	if !c.stream.CompareAndSwap(nil, s) {
		return nil, errors.New("audio: a stream is already open, and this player holds one")
	}
	if rate == c.rate {
		c.mix.add(s)
	} else {
		c.mix.wake()
	}
	return s, nil
}

func (c *Chime) OpenFeed(rate int, done func()) (*Feed, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("audio: a clip after close")
	}
	f := newFeed(rate, func() int { return c.rate }, done)
	f.cutTo = func() float64 { return math.Float64frombits(c.clip.Load()) }
	c.mix.add(f)
	return f, nil
}

func (c *Chime) Duck(percent int) {
	cut := duckCut(percent)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cut = cut
	if s := c.stream.Load(); s != nil {
		s.duck(cut)
	}
}

func (c *Chime) DuckClips(percent int) {
	c.clip.Store(math.Float64bits(duckCut(percent)))
}

func (c *Chime) retune() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.live()
	if c.closed || s == nil || s.rate == c.rate || s.Spent() {
		return true
	}
	c.mix.remove(c.clips[c.rate])
	c.mix.remove(c.errs[c.rate])
	c.shut()
	c.rate = s.rate
	c.mix.add(s)
	return true
}

func (c *Chime) live() *Stream { return c.stream.Load() }

func (c *Chime) Streaming() bool {
	s := c.live()
	return s != nil && !s.Spent()
}

func (c *Chime) look() {
	s := c.live()
	if s == nil {
		return
	}
	if s.Spent() {
		s.Close()
		return
	}
	if !s.wants() {
		return
	}
	p, err := c.ahead()
	if err != nil {
		s.blind(err)
		return
	}
	s.observe(p)
}

func (c *Chime) write() {
	defer close(c.done)
	block := make([]int16, BlockSamples)
	buf := make([]byte, BlockBytes)
	for {
		c.look()
		if !c.retune() {
			return
		}
		streaming := c.Streaming()
		if c.mix.next(block) {
			if streaming {
				c.linger.arm()
			}
		} else if c.look(); c.opened && c.linger.more() {
			clear(block)
		} else {
			c.rest()
			select {
			case <-c.stop:
				return
			case <-c.mix.woke:
				continue
			}
		}
		encode(block, buf)
		if !c.wake() {
			if !c.skip() {
				return
			}
			continue
		}
		if !c.push(buf) {
			return
		}
	}
}

func (c *Chime) wake() bool {
	if c.opened {
		return true
	}
	if time.Now().Before(c.retry) {
		return false
	}
	if C.audio_open(C.int(c.rate), ChimeChannels) != 0 {
		if !c.broken {
			log.Printf("audio: the player would not open at %d Hz; sounds are dropped until"+
				" it does, trying again every %v", c.rate, openRetry)
		}
		c.broken, c.taken = true, 0
		c.retry = time.Now().Add(openRetry)
		return false
	}
	c.opened = true
	return true
}

func (c *Chime) skip() bool {
	select {
	case <-c.stop:
		return false
	case <-time.After(time.Duration(BlockFrames) * time.Second / time.Duration(c.rate)):
		return true
	}
}

func (c *Chime) rest() {
	if !c.opened {
		return
	}
	C.audio_start()
	tail := time.Duration(C.audio_tail_ms()) * time.Millisecond
	for deadline := time.Now().Add(drainWait); C.audio_pending() > 0 && time.Now().Before(deadline); {
		if !c.waiting() {
			break
		}
		if tail > 0 && c.mix.sounding() {
			return
		}
	}
	if tail > 0 {
		select {
		case <-c.stop:
		case <-time.After(tail):
		}
	}
	c.shut()
}

func (c *Chime) shut() {
	if c.opened {
		C.audio_close()
		c.opened = false
	}
}

func (c *Chime) push(buf []byte) bool {
	err := writeAll(buf, writeChunk, c.waiting)
	if errors.Is(err, errStopping) {
		return false
	}
	if err != nil {
		if !c.broken {
			log.Printf("audio: the player was lost at %d Hz: %v; sounds are dropped until"+
				" it opens again, trying every %v", c.rate, err, openRetry)
		}
		c.broken, c.taken = true, 0
		c.retry = time.Now().Add(openRetry)
		c.shut()
		return true
	}
	c.taken++
	if c.broken && c.taken > int(C.audio_proven_blocks()) {
		log.Printf("audio: the player opened again at %d Hz", c.rate)
		c.broken = false
	}
	return true
}

func writeChunk(buf []byte) (int, error) {
	n := int(C.audio_write((*C.uchar)(unsafe.Pointer(&buf[0])), C.size_t(len(buf))))
	if n < 0 {
		return 0, errors.New("audio_write would not take the block")
	}
	return n, nil
}

func (c *Chime) waiting() bool {
	select {
	case <-c.stop:
		return false
	case <-time.After(writeWait):
		return true
	}
}

func (c *Chime) ahead() (Point, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return Point{}, errors.New("audio: asked after close")
	}
	if !c.mix.sounding() || !c.opened {
		return Point{}, errors.New("audio: nothing of ours is playing, so the queue the" +
			" output reports is somebody else's")
	}
	st, err := outputStatus(socketsPath, int64(C.audio_a2dp_ms()), int64(C.audio_pipe_ms()), int64(c.lagMS(c.rate)),
		func() string { return c.output.find(time.Now()) })
	if err != nil {
		return Point{}, err
	}
	at := time.Now()
	return point(int64(C.audio_pending()), st, at, c.rate)
}

func (c *Chime) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	close(c.stop)
	c.mu.Unlock()

	<-c.done
	if s := c.stream.Load(); s != nil {
		s.Close()
	}
	C.audio_close()
	open.Store(false)
}
