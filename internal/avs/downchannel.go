package avs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

const directivesPath = "/v20160207/directives"

var errNoDownchannel = errors.New("avs: Alexa's downchannel cannot take a directive")

type downchannel struct {
	http.ResponseWriter
	delim []byte

	mu     sync.Mutex
	closed bool
	tail   []byte
}

func (d *downchannel) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	n, err := d.ResponseWriter.Write(p)
	d.tail = append(d.tail, p[:n]...)
	d.tail = bytes.Clone(d.tail[max(0, len(d.tail)-len(d.delim)-2):])
	return n, err
}

func (d *downchannel) Flush() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.flushLocked()
}

func (d *downchannel) flushLocked() {
	if flusher, ok := d.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (d *downchannel) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
}

func (d *downchannel) directive(namespace, name string, payload any) error {
	body, err := json.Marshal(map[string]any{"directive": map[string]any{
		"header":  map[string]string{"namespace": namespace, "name": name, "messageId": newID()},
		"payload": payload,
	}})
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	before, after := "\r\n", ""
	if bytes.HasSuffix(d.tail, []byte("\r\n")) {
		before, after = after, before
	}
	if d.closed || !bytes.HasSuffix(bytes.TrimSuffix(d.tail, []byte("\r\n")), d.delim) {
		return errNoDownchannel
	}
	_, err = fmt.Fprintf(d.ResponseWriter, "%sContent-Type: application/json; charset=UTF-8\r\n\r\n%s\r\n%s%s",
		before, body, d.delim, after)
	d.flushLocked()
	return err
}

func (r *Relay) Direct(namespace, name string, payload any) error {
	d := r.down.Load()
	if d == nil {
		return errNoDownchannel
	}
	return d.directive(namespace, name, payload)
}

func (r *Relay) SetBands(levels map[string]int) error {
	var bands []map[string]any
	for name, level := range levels {
		bands = append(bands, map[string]any{"name": strings.ToUpper(name), "level": level})
	}
	return r.Direct("EqualizerController", "SetBands", map[string]any{"bands": bands})
}

func (r *Relay) openDownchannel(w http.ResponseWriter, boundary string) *downchannel {
	d := &downchannel{ResponseWriter: w, delim: []byte("--" + boundary)}
	r.down.Store(d)
	return d
}

func (r *Relay) closeDownchannel(d *downchannel) {
	r.down.CompareAndSwap(d, nil)
	d.close()
}
