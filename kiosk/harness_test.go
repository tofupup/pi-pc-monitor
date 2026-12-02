package kiosk_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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
	t          *testing.T
	url        string
	clock      *fakeClock
	screen     *fakeScreen
	udp        net.Conn
	drops      dropLog
	log        *configLog
	logged     *logLines
	configPath string
	dataDir    string
	port       int
	svc        *kiosk.Service
	seq        int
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
	h := &harness{t: t, configPath: path, dataDir: t.TempDir(), port: port, clock: newFakeClock()}
	h.start()
	udp, err := net.Dial("udp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	h.udp = udp
	t.Cleanup(func() { h.udp.Close() })
	return h
}

// start starts the Kiosk with the harness's config and data folder, and a Screen
// that has been asked nothing yet.
func (h *harness) start() {
	h.t.Helper()
	h.screen, h.drops, h.log, h.logged = &fakeScreen{}, make(dropLog, 100), &configLog{}, &logLines{}
	svc, err := kiosk.Start(kiosk.Options{
		ConfigPath: h.configPath,
		DataDir:    h.dataDir,
		Clock:      h.clock,
		Screen:     h.screen,
		Log:        slog.New(slog.NewJSONHandler(io.MultiWriter(h.drops, h.log, h.logged), nil)),
	})
	if err != nil {
		h.t.Fatalf("starting the Kiosk: %v", err)
	}
	h.t.Cleanup(svc.Close)
	h.svc = svc
	h.url = svc.URL()
}

// restart stops the Kiosk and starts it again, as when the Pi reboots. Its open
// pages are lost.
func (h *harness) restart() {
	h.t.Helper()
	h.svc.Close()
	h.start()
}

// logLines keeps every line the Kiosk logs.
type logLines struct {
	mu    sync.Mutex
	lines []map[string]any
}

func (l *logLines) Write(line []byte) (int, error) {
	var r map[string]any
	if err := json.Unmarshal(line, &r); err != nil {
		return 0, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, r)
	return len(line), nil
}

// expectNotLogged checks that no line with msg has been logged.
func (h *harness) expectNotLogged(msg string) {
	h.t.Helper()
	h.logged.mu.Lock()
	defer h.logged.mu.Unlock()
	for _, l := range h.logged.lines {
		if l["msg"] == msg {
			h.t.Fatalf("logged: %v", l)
		}
	}
}

// expectLoggedTimes checks how many lines with msg have been logged.
func (h *harness) expectLoggedTimes(msg string, want int) {
	h.t.Helper()
	h.logged.mu.Lock()
	defer h.logged.mu.Unlock()
	got := 0
	for _, l := range h.logged.lines {
		if l["msg"] == msg {
			got++
		}
	}
	if got != want {
		h.t.Fatalf("%q was logged %d times; want %d", msg, got, want)
	}
}

// expectLogged checks that a line with msg was logged at level, with at least
// the attributes given.
func (h *harness) expectLogged(level, msg string, attrs map[string]any) {
	h.t.Helper()
	h.logged.mu.Lock()
	defer h.logged.mu.Unlock()
	for _, l := range h.logged.lines {
		match := l["level"] == level && l["msg"] == msg
		for k, v := range attrs {
			match = match && fmt.Sprint(l[k]) == fmt.Sprint(v)
		}
		if match {
			return
		}
	}
	h.t.Fatalf("no %s %q with %v was logged; got %v", level, msg, attrs, h.logged.lines)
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

// send sends a Report as the next one of its run.
func (h *harness) send(report map[string]any) {
	h.t.Helper()
	h.seq++
	report["seq"] = h.seq
	h.sendAsIs(report)
}

func (h *harness) sendSeq(report map[string]any, runID string, seq int) {
	h.t.Helper()
	report["run_id"], report["seq"] = runID, seq
	h.sendAsIs(report)
}

func (h *harness) sendAsIs(report map[string]any) {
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

// dropLog reads the reason out of each dropped datagram the Kiosk logs.
type dropLog chan string

func (l dropLog) Write(line []byte) (int, error) {
	var r struct{ Msg, Reason string }
	if err := json.Unmarshal(line, &r); err != nil {
		return 0, err
	}
	if r.Msg == "Report dropped" {
		l <- r.Reason
	}
	return len(line), nil
}

// expectDropped waits until the Kiosk says it dropped a datagram for reason.
// Only the first drop for each reason is logged.
func (h *harness) expectDropped(reason string) {
	h.t.Helper()
	select {
	case got := <-h.drops:
		if got != reason {
			h.t.Fatalf("dropped for %q; want %q", got, reason)
		}
	case <-time.After(ioTimeout):
		h.t.Fatalf("no drop was logged; want %q", reason)
	}
}

// configLog keeps the warnings the Kiosk logs about its config, all logged
// before it has started.
type configLog struct{ warnings []configWarning }

type configWarning struct{ File, Key, Problem string }

func (l *configLog) Write(line []byte) (int, error) {
	var r struct {
		Level, Msg string
		configWarning
	}
	if err := json.Unmarshal(line, &r); err != nil {
		return 0, err
	}
	if r.Msg == "Config warning" && r.Level == "WARN" {
		l.warnings = append(l.warnings, r.configWarning)
	}
	return len(line), nil
}

// expectConfigWarning checks what the Kiosk warned of next.
func (h *harness) expectConfigWarning(key, problem string) {
	h.t.Helper()
	want := configWarning{h.configPath, key, problem}
	if len(h.log.warnings) == 0 || h.log.warnings[0] != want {
		h.t.Fatalf("config warnings: %q; want %q first", h.log.warnings, want)
	}
	h.log.warnings = h.log.warnings[1:]
}

func (h *harness) expectNoConfigWarnings() {
	h.t.Helper()
	if len(h.log.warnings) > 0 {
		h.t.Fatalf("config warnings: %q; want none", h.log.warnings)
	}
}

// sendMarker sends a datagram that's dropped for reason, and waits until it is.
// Datagrams are handled in order, so everything sent before it has been handled.
func (h *harness) sendMarker(reason string) {
	h.t.Helper()
	switch reason {
	case "does not parse":
		h.sendRaw([]byte("{"))
	case "wrong token":
		stray := example(h.t, "valid")
		stray["token"] = "marker"
		h.sendAsIs(stray)
	default:
		h.t.Fatalf("no marker is dropped for %q", reason)
	}
	h.expectDropped(reason)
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

// expectScreen checks only what the next state pushed to the page shows.
func (p *page) expectScreen(want string) {
	p.t.Helper()
	got := p.next()
	var state struct{ Screen string }
	if err := json.Unmarshal([]byte(got), &state); err != nil || state.Screen != want {
		p.t.Fatalf("page state: %s; want the Screen to be %q", got, want)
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

// advanceToJustBeforeBlank moves time to 1 ms short of 10 s after a Report, and
// checks that the Dashboard stays up throughout.
func (h *harness) advanceToJustBeforeBlank(p *page) {
	h.t.Helper()
	h.clock.advance(h.t, 9999*time.Millisecond)
	for range 9 {
		p.expectScreen("dashboard")
	}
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

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Ticker(d time.Duration) (<-chan time.Time, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTicker{every: d, next: c.now.Add(d), c: make(chan time.Time), stop: make(chan struct{})}
	c.tickers = append(c.tickers, t)
	return t.c, sync.OnceFunc(func() {
		close(t.stop)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.tickers = slices.DeleteFunc(c.tickers, func(o *fakeTicker) bool { return o == t })
	})
}

// advance moves time on, handing every due tick, in order, to whoever waits for
// it. The last tick may still be being handled when it returns.
func (c *fakeClock) advance(t *testing.T, d time.Duration) {
	t.Helper()
	c.mu.Lock()
	target := c.now.Add(d)
	c.mu.Unlock()
	for {
		tk, at := c.nextTick(target)
		if tk == nil {
			return
		}
		select {
		case tk.c <- at:
		case <-tk.stop:
		case <-time.After(ioTimeout):
			t.Fatal("a tick of the fake clock was never taken")
		}
	}
}

// nextTick moves time to the first tick due by target, or to target if none is.
func (c *fakeClock) nextTick(target time.Time) (*fakeTicker, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var first *fakeTicker
	for _, tk := range c.tickers {
		if !tk.next.After(target) && (first == nil || tk.next.Before(first.next)) {
			first = tk
		}
	}
	if first == nil {
		c.now = target
		return nil, target
	}
	at := first.next
	c.now = at
	first.next = at.Add(first.every)
	return first, at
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
