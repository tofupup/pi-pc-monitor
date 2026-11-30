package kiosk_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tofupup/pi-pc-monitor/examples"
	"github.com/tofupup/pi-pc-monitor/kiosk"
)

// ioTimeout bounds waits for real loopback I/O. Passing tests never reach it.
const ioTimeout = 5 * time.Second

const exampleToken = "example-token"

// harness is a running Kiosk service with its outer edges in reach: a UDP
// socket to send Reports from, its HTTP address, and the fakes it was given.
type harness struct {
	t      *testing.T
	url    string
	clock  *fakeClock
	screen *fakeScreen
	udp    net.Conn
}

func startKiosk(t *testing.T) *harness {
	t.Helper()
	port := freeUDPPort(t)
	return startKioskWithConfig(t, fmt.Sprintf("token = %q\nport = %d\n", exampleToken, port), port)
}

func startKioskWithConfig(t *testing.T, config string, port int) *harness {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kiosk.toml")
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, clock: newFakeClock(), screen: &fakeScreen{}}
	svc, err := kiosk.Start(kiosk.Options{
		ConfigPath: path,
		DataDir:    t.TempDir(),
		Clock:      h.clock,
		Screen:     h.screen,
		Log:        slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("starting the Kiosk: %v", err)
	}
	t.Cleanup(svc.Close)
	h.url = svc.URL()

	h.udp, err = net.Dial("udp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.udp.Close() })
	return h
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

// example returns an example Report as JSON-shaped values a test can change.
func example(t *testing.T, name string) map[string]any {
	t.Helper()
	raw, err := examples.Report(name)
	if err != nil {
		t.Fatal(err)
	}
	var r map[string]any
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func (h *harness) send(report map[string]any) {
	h.t.Helper()
	b, err := json.Marshal(report)
	if err != nil {
		h.t.Fatal(err)
	}
	h.sendRaw(b)
}

func (h *harness) sendRaw(b []byte) {
	h.t.Helper()
	if _, err := h.udp.Write(b); err != nil {
		h.t.Fatal(err)
	}
}

// page is one connection to the Kiosk's page state, as the page opens it.
type page struct {
	t      *testing.T
	states chan string
}

func (h *harness) openPage() *page {
	h.t.Helper()
	resp, err := http.Get(h.url + "/events")
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { resp.Body.Close() })
	if ct := resp.Header.Get("Content-Type"); resp.StatusCode != 200 || ct != "text/event-stream" {
		h.t.Fatalf("GET /events: status %d, content type %q", resp.StatusCode, ct)
	}
	p := &page{t: h.t, states: make(chan string, 100)}
	go func() {
		defer close(p.states)
		lines := bufio.NewScanner(resp.Body)
		for lines.Scan() {
			if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				p.states <- data
			}
		}
	}()
	return p
}

// expect checks that the next state pushed to the page is exactly want.
func (p *page) expect(want string) {
	p.t.Helper()
	if got := p.next(); canonical(p.t, got) != canonical(p.t, want) {
		p.t.Fatalf("page state:\n got %s\nwant %s", got, want)
	}
}

// expectDashboard checks that the next state pushed to the page is a Dashboard
// with at least the fields in want.
func (p *page) expectDashboard(want string) {
	p.t.Helper()
	next := p.next()
	var got struct {
		Screen    string                     `json:"screen"`
		Dashboard map[string]json.RawMessage `json:"dashboard"`
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(next), &got); err != nil {
		p.t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &fields); err != nil {
		p.t.Fatal(err)
	}
	if got.Screen != "dashboard" {
		p.t.Fatalf("page state: %s; want a Dashboard", next)
	}
	for name, w := range fields {
		g, ok := got.Dashboard[name]
		if !ok {
			p.t.Errorf("the Dashboard has no %s", name)
		} else if canonical(p.t, string(g)) != canonical(p.t, string(w)) {
			p.t.Errorf("%s:\n got %s\nwant %s", name, g, w)
		}
	}
}

// next is the next state pushed to the page.
func (p *page) next() string {
	p.t.Helper()
	select {
	case got, ok := <-p.states:
		if !ok {
			p.t.Fatal("the Kiosk closed the event stream")
		}
		return got
	case <-time.After(ioTimeout):
		p.t.Fatal("no page state arrived")
	}
	return ""
}

func canonical(t *testing.T, s string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("not JSON: %s: %v", s, err)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// fakeClock only moves when a test advances it.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	tickers []*fakeTicker
}

type fakeTicker struct {
	every time.Duration
	next  time.Time
	c     chan time.Time
	stop  chan struct{}
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 11, 30, 13, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Ticker(d time.Duration) (<-chan time.Time, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTicker{every: d, next: c.now.Add(d), c: make(chan time.Time), stop: make(chan struct{})}
	c.tickers = append(c.tickers, t)
	return t.c, sync.OnceFunc(func() { close(t.stop) })
}

// advance moves time on, handing every due tick to whoever waits for it.
func (c *fakeClock) advance(t *testing.T, d time.Duration) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.tickers) == 0 {
		t.Fatal("nothing is waiting on the fake clock")
	}
	c.now = c.now.Add(d)
	for _, tk := range c.tickers {
		for !tk.next.After(c.now) {
			select {
			case tk.c <- tk.next:
			case <-tk.stop:
			case <-time.After(ioTimeout):
				t.Fatal("a tick of the fake clock was never taken")
			}
			tk.next = tk.next.Add(tk.every)
		}
	}
}

// fakeScreen records what the Kiosk asked of the Screen.
type fakeScreen struct {
	mu    sync.Mutex
	calls []string
}

func (s *fakeScreen) Blank() error { return s.record("blank") }
func (s *fakeScreen) Wake() error  { return s.record("wake") }

func (s *fakeScreen) record(call string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, call)
	return nil
}

func (s *fakeScreen) expect(t *testing.T, want string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if got := strings.Join(s.calls, " "); got != want {
		t.Fatalf("Screen calls: %q; want %q", got, want)
	}
}
