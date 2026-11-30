// Command pcmon-kiosk is the Kiosk's service.
package main

import (
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tofupup/pi-pc-monitor/kiosk"
)

const (
	dataDir  = "/var/lib/pc-monitor"
	httpPort = 47801
)

func main() {
	configPath := flag.String("config", "/etc/pc-monitor/kiosk.toml", "config file")
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	svc, err := kiosk.Start(kiosk.Options{
		ConfigPath: *configPath,
		DataDir:    dataDir,
		HTTPPort:   httpPort,
		Clock:      systemClock{},
		Screen:     noScreen{log},
		Log:        log,
	})
	if err != nil {
		log.Error("Kiosk could not start", "error", err)
		os.Exit(1)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		svc.Close()
	}()
	if err := svc.Wait(); err != nil {
		log.Error("Kiosk stopped", "error", err)
		os.Exit(1)
	}
	log.Info("Kiosk stopped")
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) Ticker(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

// noScreen stands in for the Screen's power control, so Blank and wake only
// show in the page.
type noScreen struct{ log *slog.Logger }

func (s noScreen) Blank() error { s.log.Debug("no Screen to blank"); return nil }
func (s noScreen) Wake() error  { s.log.Debug("no Screen to wake"); return nil }
