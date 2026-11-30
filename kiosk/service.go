// Package kiosk is the Kiosk's service: it receives Reports, owns the Screen's
// state, and pushes that state to the page (ADR 0003).
package kiosk

import (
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

// repeatEvery is how often an unchanged state is pushed again while the Screen
// is lit, so the page can tell a quiet service from a dead one.
const repeatEvery = time.Second

// Clock tells time, so tests can control it.
type Clock interface {
	// Ticker delivers a tick every d until stop is called.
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
	DataDir    string // where the Kiosk keeps its data between runs
	HTTPPort   int    // on 127.0.0.1; 0 picks a free one
	Clock      Clock
	Screen     Screen
	Log        *slog.Logger
}

// Service is a running Kiosk service.
type Service struct {
	log    *slog.Logger
	screen Screen
	token  string
	udp    net.PacketConn
	web    net.Listener
	server *http.Server
	cancel context.CancelFunc

	done    chan struct{}
	stop    sync.Once
	err     error
	running sync.WaitGroup

	pages pages
	lit   bool // only touched by receive
}

// Start reads the config, opens the Report port and the page's server, and
// runs until Close or a failure.
func Start(o Options) (*Service, error) {
	cfg, err := loadConfig(o.ConfigPath)
	if err != nil {
		return nil, err
	}
	// Every address, IPv4 only: this is the one port the LAN can reach.
	udp, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", cfg.Port))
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
		screen: o.Screen,
		token:  cfg.Token,
		udp:    udp,
		web:    listener,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	s.pages.publish(pageState{Screen: "blank"})
	s.tell("blank", s.screen.Blank)

	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(web.Files))
	mux.HandleFunc("GET /events", s.pages.serve)
	s.server = &http.Server{
		Handler:     mux,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	ticks, stopTicks := o.Clock.Ticker(repeatEvery)
	s.running.Add(3)
	go func() {
		defer s.running.Done()
		defer stopTicks()
		for {
			select {
			case <-ticks:
				s.pages.repeat()
			case <-s.done:
				return
			}
		}
	}()
	go func() {
		defer s.running.Done()
		s.receive()
	}()
	go func() {
		defer s.running.Done()
		if err := s.server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			s.fail(fmt.Errorf("serving the page: %w", err))
		}
	}()
	s.log.Info("Kiosk started", "report_port", cfg.Port, "page", s.URL())
	return s, nil
}

// URL is where this machine opens the page.
func (s *Service) URL() string { return "http://" + s.web.Addr().String() }

// Wait blocks until the service stops, and says why if it failed.
func (s *Service) Wait() error {
	<-s.done
	s.running.Wait()
	return s.err
}

// Close stops the service.
func (s *Service) Close() {
	s.fail(nil)
	s.running.Wait()
}

func (s *Service) fail(err error) {
	s.stop.Do(func() {
		s.err = err
		close(s.done)
		s.cancel()
		s.udp.Close()
		s.server.Close()
	})
}

// receive handles datagrams one at a time, in the order they arrive.
func (s *Service) receive() {
	buf := make([]byte, 64*1024)
	for {
		n, _, err := s.udp.ReadFrom(buf)
		if err != nil {
			select {
			case <-s.done:
			default:
				s.fail(fmt.Errorf("receiving Reports: %w", err))
			}
			return
		}
		r, ok := parseReport(buf[:n], s.token)
		if !ok {
			continue
		}
		s.pages.publish(pageState{Screen: "dashboard", Dashboard: r.dashboard()})
		if !s.lit {
			s.lit = true
			s.tell("wake", s.screen.Wake)
		}
	}
}

func (s *Service) tell(what string, call func() error) {
	s.log.Info("Screen", "to", what)
	if err := call(); err != nil {
		s.log.Error("Screen", "to", what, "error", err)
	}
}
