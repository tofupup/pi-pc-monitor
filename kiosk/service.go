// Package kiosk is the Kiosk's service: it receives Reports, owns the Screen's
// state, and pushes that state to the page (ADR 0003).
package kiosk

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/tofupup/pi-pc-monitor/kiosk/web"
)

const (
	// repeatEvery is how often the state is pushed again after a Report while
	// the Screen is lit, so the page can tell a quiet service from a dead one.
	repeatEvery = time.Second

	// badgeAfter is how long without a valid Report puts its age on the Screen.
	badgeAfter = 3 * time.Second

	// blankAfter is how long without a valid Report turns the Screen Blank.
	blankAfter = 10 * time.Second
)

// Clock tells time, so tests can control it.
type Clock interface {
	Now() time.Time
	// Ticker delivers a tick, carrying the time it was due, every d until stop
	// is called.
	Ticker(d time.Duration) (ticks <-chan time.Time, stop func())
}

// Screen blanks and wakes the physical Screen.
type Screen interface {
	Blank() error
	Wake() error
}

// Options are the service's outer edges.
type Options struct {
	ConfigPath string
	DataDir    string // for data kept between runs: the alert list
	HTTPPort   int    // on 127.0.0.1; 0 picks a free one
	Clock      Clock
	Screen     Screen
	Log        *slog.Logger
}

// Service is a running Kiosk service.
type Service struct {
	log    *slog.Logger
	clock  Clock
	screen Screen
	token  string
	look   look
	udp    net.PacketConn
	page   net.Listener
	server *http.Server
	cancel context.CancelFunc

	done    chan struct{}
	stop    sync.Once
	err     error
	running sync.WaitGroup

	pages pages
	// Only touched by Start, then by run.
	shown      pageState
	last       *report   // the last one accepted
	lastAt     time.Time // when it was, by this machine's clock
	reporting  bool      // whether Reports are arriving
	values     *dashboard
	noReportS  int
	alerts     savedAlerts
	ticks      <-chan time.Time
	stopTicks  func()
	dropLogged map[dropReason]bool
}

// Start reads the config, opens the Report port and the page's server, and
// runs until Close or a failure.
func Start(o Options) (*Service, error) {
	cfg, err := loadConfig(o.ConfigPath)
	if err != nil {
		return nil, err
	}
	for _, w := range cfg.warnings {
		o.Log.Warn("Config warning", "file", o.ConfigPath, "key", w.key, "problem", w.problem, "using", "the default")
	}
	// Every address, IPv4 only: this is the one port the LAN can reach.
	udp, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", cfg.port))
	if err != nil {
		return nil, fmt.Errorf("opening the Report port: %w", err)
	}
	// Never anything but loopback: the page is for this machine alone.
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", o.HTTPPort))
	if err != nil {
		udp.Close()
		return nil, fmt.Errorf("opening the page's port: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		log:    o.Log,
		clock:  o.Clock,
		screen: o.Screen,
		token:  cfg.token,
		look:   cfg.look,
		udp:    udp,
		page:   listener,
		cancel: cancel,
		done:   make(chan struct{}),

		stopTicks:  func() {},
		dropLogged: map[dropReason]bool{},
	}
	s.alerts = restoreAlerts(o.DataDir, o.Log)
	s.shown = s.state()
	s.power(s.shown.Screen)
	s.pages.publish(s.shown)
	s.keepTicking()

	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(web.Files))
	mux.HandleFunc("GET /events", s.pages.serve)
	s.server = &http.Server{
		Handler:     mux,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	datagrams := make(chan []byte)
	s.running.Add(3)
	go func() {
		defer s.running.Done()
		s.receive(datagrams)
	}()
	go func() {
		defer s.running.Done()
		s.run(datagrams)
	}()
	go func() {
		defer s.running.Done()
		if err := s.server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			s.shutdown(fmt.Errorf("serving the page: %w", err))
		}
	}()
	s.log.Info("Kiosk started", "report_port", cfg.port, "page", s.URL())
	return s, nil
}

// URL is where this machine opens the page.
func (s *Service) URL() string { return "http://" + s.page.Addr().String() }

// Wait blocks until the service stops, and says why if it failed.
func (s *Service) Wait() error {
	<-s.done
	s.running.Wait()
	return s.err
}

// Close stops the service.
func (s *Service) Close() {
	s.shutdown(nil)
	s.running.Wait()
}

// shutdown stops everything. err is nil for a normal stop.
func (s *Service) shutdown(err error) {
	s.stop.Do(func() {
		s.err = err
		close(s.done)
		s.cancel()
		s.udp.Close()
		s.server.Close()
	})
}

// receive passes on datagrams in the order they arrive.
func (s *Service) receive(datagrams chan<- []byte) {
	buf := make([]byte, 64*1024)
	for {
		n, _, err := s.udp.ReadFrom(buf)
		if err != nil {
			select {
			case <-s.done:
			default:
				s.shutdown(fmt.Errorf("receiving Reports: %w", err))
			}
			return
		}
		select {
		case datagrams <- bytes.Clone(buf[:n]):
		case <-s.done:
			return
		}
	}
}

// run handles datagrams and ticks one at a time.
func (s *Service) run(datagrams <-chan []byte) {
	defer func() { s.stopTicks() }()
	for {
		select {
		case d := <-datagrams:
			s.handle(d)
		case now := <-s.ticks:
			s.tick(now)
		case <-s.done:
			return
		}
	}
}

func (s *Service) handle(datagram []byte) {
	r, drop := parseReport(datagram, s.token)
	if drop == "" && !r.follows(s.last) {
		drop = dropStale
	}
	if drop != "" {
		s.logDrop(drop)
		return
	}
	s.last = &r
	s.alerts.set(r.Alerts)
	s.reporting = !r.Stopping
	s.values = r.Stats.dashboard(s.look)
	s.noReportS = 0
	s.lastAt = s.clock.Now()
	// The next push is due a second after this one.
	s.stopTicks()
	s.ticks = nil
	s.update()
}

// tick pushes the state again, now that the last Report is older. It goes by the
// time the tick was due: after a stall that's usually the past, so Reports that
// waited out the stall are handled before Reports count as stopped.
func (s *Service) tick(now time.Time) {
	if s.reporting {
		age := now.Sub(s.lastAt)
		s.reporting = age < blankAfter
		if age >= badgeAfter {
			s.noReportS = int(age / time.Second)
		}
	}
	s.update()
}

// state is what the Screen shows, by the Screen rule.
func (s *Service) state() pageState {
	var shown []shownAlert
	dismissed := 0
	for _, a := range oldestFirst(s.alerts.list) {
		if a.Dismissed {
			dismissed++
		} else {
			shown = append(shown, shownAlert{a.Title, a.Detail, a.Since})
		}
	}
	switch {
	case len(shown) > 0:
		state := pageState{Screen: screenTakeover, Alerts: shown, DismissedAlerts: dismissed}
		if s.reporting {
			state.Dashboard = s.values
		} else {
			state.PCNotReporting = true
		}
		return state
	case s.reporting:
		return pageState{Screen: screenDashboard, Dashboard: s.values, NoReportS: s.noReportS, DismissedAlerts: dismissed}
	}
	return pageState{Screen: screenBlank}
}

// update shows the state, and pushes it again every second while the Screen is
// lit.
func (s *Service) update() {
	s.show(s.state())
	s.keepTicking()
}

func (s *Service) keepTicking() {
	switch {
	case !s.shown.Screen.lit():
		s.stopTicks()
		s.ticks = nil
	case s.ticks == nil:
		s.ticks, s.stopTicks = s.clock.Ticker(repeatEvery)
	}
}

// logDrop logs the first drop for each reason, so strays can't fill the log.
func (s *Service) logDrop(reason dropReason) {
	if s.dropLogged[reason] {
		return
	}
	s.dropLogged[reason] = true
	s.log.Warn("Report dropped", "reason", reason)
}

// show is the one way the Screen's state changes: the physical Screen first, if
// it must blank or wake, then the page.
func (s *Service) show(state pageState) {
	if state.Screen.lit() != s.shown.Screen.lit() {
		s.power(state.Screen)
	}
	s.shown = state
	s.pages.publish(state)
}

func (s *Service) power(to screenState) {
	call := s.screen.Blank
	if to.lit() {
		call = s.screen.Wake
	}
	s.log.Info("Screen", "to", to)
	if err := call(); err != nil {
		s.log.Error("Screen", "to", to, "error", err)
	}
}
