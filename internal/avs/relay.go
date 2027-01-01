package avs

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/http2"

	"github.com/bboe/overdub/internal/untrustedlog"
)

const (
	Endpoint = "avs-alexa-4-na.amazon.com:443"

	idleTimeout = 30 * time.Second
	pingTimeout = 15 * time.Second

	acceptPauseMin = 5 * time.Millisecond
	acceptPauseMax = time.Second
)

type Relay struct {
	addr   string
	target atomic.Pointer[string]
	cert   tls.Certificate

	log untrustedlog.Log

	tr *http2.Transport

	reqN atomic.Int64
	down atomic.Pointer[downchannel]

	watching atomic.Bool
	onSpeech func(string)
	said     chan string

	onEvent func(namespace, name string)

	intercepting atomic.Bool
	answer       Answerer
	answering    sync.WaitGroup
	decoder      func() (decoder, error)
	turnLimit    time.Duration
	quietLimit   time.Duration
	listenLimit  time.Duration
}

func New(addr, target string, cert tls.Certificate, dial func(ctx context.Context, network, addr string) (net.Conn, error)) *Relay {
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	r := &Relay{
		addr:        addr,
		said:        make(chan string, saidQueue),
		decoder:     openOpus,
		turnLimit:   turnLimit,
		quietLimit:  quietLimit,
		listenLimit: listenLimit,
		cert:        cert,
		log:         untrustedlog.Log{Subject: "avs"},
		tr: &http2.Transport{
			ReadIdleTimeout: idleTimeout,
			PingTimeout:     pingTimeout,
			DialTLSContext: func(ctx context.Context, network, addr string, cfg *tls.Config) (net.Conn, error) {
				raw, err := dial(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				conn := tls.Client(raw, cfg)
				if err := conn.HandshakeContext(ctx); err != nil {
					raw.Close()
					return nil, err
				}
				return conn, nil
			},
		},
	}
	r.SetTarget(target)
	return r
}

func (r *Relay) SetTarget(target string) { r.target.Store(&target) }

func (r *Relay) OnSpeech(heard func(text string)) {
	r.onSpeech = heard
	go r.tell()
}

func (r *Relay) OnEvent(sent func(namespace, name string)) { r.onEvent = sent }

func (r *Relay) tell() {
	for text := range r.said {
		if r.watching.Load() {
			log.Printf("avs: alexa replied, %d bytes of text", len(text))
			r.onSpeech(text)
		}
	}
}

func (r *Relay) Watch(on bool) { r.watching.Store(on) }

func (r *Relay) Listen() (net.Listener, error) {
	return tls.Listen("tcp", r.addr, &tls.Config{
		Certificates: []tls.Certificate{r.cert},
		NextProtos:   []string{"h2"},
		MinVersion:   tls.VersionTLS12,
	})
}

func (r *Relay) Serve(ln net.Listener) error {
	srv := &http2.Server{}
	h := http.HandlerFunc(r.forward)
	var pause time.Duration
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			if pause = min(2*pause, acceptPauseMax); pause == 0 {
				pause = acceptPauseMin
			}
			log.Printf("avs: accept failed, waiting %v: %v", pause, err)
			time.Sleep(pause)
			continue
		}
		pause = 0
		go func() {
			defer conn.Close()
			tc, ok := conn.(*tls.Conn)
			if !ok {
				return
			}
			if err := tc.Handshake(); err != nil {
				r.log.Printf("handshake from %s failed: %s",
					conn.RemoteAddr(), untrustedlog.Cut(err.Error()))
				return
			}
			srv.ServeConn(conn, &http2.ServeConnOpts{Handler: h})
		}()
	}
}

func (r *Relay) forward(w http.ResponseWriter, req *http.Request) {
	id := r.reqN.Add(1)
	var body io.Reader = req.Body
	if r.intercepting.Load() && req.Method == http.MethodPost && req.URL.Path == eventsPath {
		var answered bool
		if body, answered = r.intercept(w, req, id); answered {
			return
		}
	}
	if r.onEvent != nil && req.Method == http.MethodPost && req.URL.Path == eventsPath {
		if boundary := boundaryOf(req.Header.Get("Content-Type")); boundary != "" {
			names := newWatcher(boundary, func(part []byte) {
				if ev, ok := parseEvent(part); ok {
					r.onEvent(ev.namespace, ev.name)
				}
			})
			body = struct {
				io.Reader
				io.Closer
			}{io.TeeReader(body, names), req.Body}
		}
	}
	target := *r.target.Load()
	host, _, _ := net.SplitHostPort(target)
	out, err := http.NewRequestWithContext(req.Context(), req.Method,
		"https://"+target+req.URL.RequestURI(), body)
	if err != nil {
		r.log.Printf("req %d: %s", id, untrustedlog.Cut(err.Error()))
		panic(http.ErrAbortHandler)
	}
	if req.ContentLength == 0 {
		out.Body = http.NoBody
	}
	out.Header = req.Header.Clone()
	out.Host = host
	out.ContentLength = req.ContentLength

	resp, err := r.tr.RoundTrip(out)
	if err != nil {
		r.log.Printf("req %d: %s failed: %s", id,
			untrustedlog.Cut(req.URL.Path), untrustedlog.Cut(err.Error()))
		panic(http.ErrAbortHandler)
	}
	defer resp.Body.Close()
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	boundary := boundaryOf(resp.Header.Get("Content-Type"))
	if boundary != "" && req.URL.Path == directivesPath {
		d := r.openDownchannel(w, boundary)
		defer r.closeDownchannel(d)
		w = d
	}
	var src io.Reader = resp.Body
	if boundary != "" && r.onSpeech != nil {
		src = &watchedBody{body: resp.Body, relay: r, w: newWatcher(boundary, r.part)}
	}
	if err := copyFlush(w, src); err != nil {
		r.log.Printf("req %d: relaying the response: %s", id, untrustedlog.Cut(err.Error()))
	}
}

type watchedBody struct {
	body  io.Reader
	relay *Relay
	w     *watcher
}

func (b *watchedBody) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	if b.relay.watching.Load() {
		b.w.Write(p[:n])
	} else {
		b.w.state, b.w.buf = seeking, nil
	}
	return n, err
}

func (r *Relay) part(body []byte) {
	text, ok := spoken(body)
	if !ok || !r.watching.Load() {
		return
	}
	for _, piece := range pieces(text) {
		select {
		case r.said <- piece:
		default:
			log.Printf("avs: alexa replied faster than it could be published; %d bytes dropped", len(piece))
		}
	}
}

func copyFlush(w http.ResponseWriter, src io.Reader) error {
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 16<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
