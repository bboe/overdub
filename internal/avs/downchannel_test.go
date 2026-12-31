package avs

import (
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func directiveName(t *testing.T, body []byte) string {
	t.Helper()
	var got struct {
		Directive struct {
			Header  struct{ Namespace, Name, MessageID string }
			Payload struct{ Bands []equalizerLevel }
		}
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("%q: %v", body, err)
	}
	if got.Directive.Header.Name == "SetBands" {
		bands := got.Directive.Payload.Bands
		if got.Directive.Header.Namespace != "EqualizerController" || got.Directive.Header.MessageID == "" ||
			len(bands) != 1 || bands[0] != (equalizerLevel{"BASS", 3}) {
			t.Errorf("the directive reads %s", body)
		}
	}
	return got.Directive.Header.Name
}

type equalizerLevel struct {
	Name  string
	Level int
}

func TestADirectiveGoesInBetweenAmazonsParts(t *testing.T) {
	const part = "Content-Type: application/json\r\n\r\n" + `{"directive":{"header":{"name":"Amazon"}}}` + "\r\n"
	for name, chunks := range map[string][2]string{
		"after a whole delimiter line": {"--abc\r\n" + part + "--abc\r\n", part + "--abc--\r\n"},
		"before the line ends":         {"--abc\r\n" + part + "--abc", "\r\n" + part + "--abc--\r\n"},
		"before the first part":        {"--abc\r\n", part + "--abc\r\n" + part + "--abc--\r\n"},
	} {
		t.Run(name, func(t *testing.T) {
			more := make(chan struct{})
			client, r := proxied(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "multipart/related; boundary=abc")
				io.WriteString(w, chunks[0])
				w.(http.Flusher).Flush()
				<-more
				io.WriteString(w, chunks[1])
			}))
			levels := map[string]int{"bass": 3}
			if err := r.SetBands(levels); !errors.Is(err, errNoDownchannel) {
				t.Errorf("with no downchannel it answered %v", err)
			}
			resp, err := client.Get("https://" + Endpoint + directivesPath)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			deadline := time.Now().Add(5 * time.Second)
			for err = r.SetBands(levels); err != nil && time.Now().Before(deadline); err = r.SetBands(levels) {
				time.Sleep(time.Millisecond)
			}
			close(more)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			parts := multipart.NewReader(resp.Body, "abc")
			for {
				p, err := parts.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatalf("after %v: %v", names, err)
				}
				body, err := io.ReadAll(p)
				if err != nil {
					t.Fatal(err)
				}
				names = append(names, directiveName(t, body))
			}
			want := "Amazon SetBands Amazon"
			if name == "before the first part" {
				want = "SetBands Amazon Amazon"
			}
			if got := strings.Join(names, " "); got != want {
				t.Errorf("the device read %s, want %s", got, want)
			}
			for r.down.Load() != nil {
				if time.Now().After(deadline) {
					t.Fatal("the downchannel ended and is still offered")
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
}

func TestADirectiveIsRefusedWhereItWouldBreakThePart(t *testing.T) {
	for _, sent := range []string{"", "--abc\r\nContent-Type: application/json\r\n", "--abc\r", "--abc--\r\n", "\r\n"} {
		w := httptest.NewRecorder()
		r := &Relay{}
		r.openDownchannel(w, "abc").Write([]byte(sent))
		if err := r.SetBands(map[string]int{"bass": 3}); !errors.Is(err, errNoDownchannel) {
			t.Errorf("after %q it answered %v", sent, err)
		}
		if got := w.Body.String(); got != sent {
			t.Errorf("after %q the device read %q", sent, got)
		}
	}
}

func TestAClosedDownchannelIsNotWritten(t *testing.T) {
	w := httptest.NewRecorder()
	r := &Relay{}
	d := r.openDownchannel(w, "abc")
	d.Write([]byte("--abc\r\n"))
	next := r.openDownchannel(httptest.NewRecorder(), "abc")
	r.closeDownchannel(d)
	if r.down.Load() != next {
		t.Error("the old downchannel's end dropped the new one")
	}
	if err := d.directive("EqualizerController", "SetBands", nil); !errors.Is(err, errNoDownchannel) {
		t.Errorf("a write after the handler returned answered %v, and http2 panics on one", err)
	}
	r.closeDownchannel(next)
	if r.down.Load() != nil {
		t.Error("the closed downchannel is still offered")
	}
}
