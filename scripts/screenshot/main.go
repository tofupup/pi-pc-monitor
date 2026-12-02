// Command screenshot saves what the Screen shows as a PNG, from a real Kiosk fed
// by the fake Reporter.
//
//	go run ./scripts/screenshot [-after 2s] OUT.png [kind[:seconds] ...]
//
// The kinds are the fake Reporter's script. The picture is taken -after its start,
// so this one shows the badge:
//
//	go run ./scripts/screenshot -after 7s badge.png valid silent:10
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/tofupup/pi-pc-monitor/internal/chromium"
	"github.com/tofupup/pi-pc-monitor/kiosk"
)

const token = "example-token"

func main() {
	after := flag.Duration("after", 2*time.Second, "how long after the script starts to take the picture")
	flag.Parse()
	if flag.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: screenshot [-after 2s] OUT.png [kind[:seconds] ...]")
		os.Exit(2)
	}
	if err := screenshot(flag.Arg(0), *after, flag.Args()[1:]); err != nil {
		log.Fatal(err)
	}
}

func screenshot(out string, after time.Duration, script []string) error {
	dir, err := os.MkdirTemp("", "screenshot-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	port, err := freeUDPPort()
	if err != nil {
		return err
	}
	config := filepath.Join(dir, "kiosk.toml")
	if err := os.WriteFile(config, fmt.Appendf(nil, "token = %q\nport = %d\n", token, port), 0o600); err != nil {
		return err
	}
	reporter := filepath.Join(dir, "fake-reporter")
	build := exec.Command("go", "build", "-o", reporter, "github.com/tofupup/pi-pc-monitor/kiosk/cmd/fake-reporter")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("building the fake Reporter: %w", err)
	}

	svc, err := kiosk.Start(kiosk.Options{
		ConfigPath: config, DataDir: dir, Clock: clock{}, Screen: noScreen{},
		Log: slog.New(slog.NewTextHandler(os.Stderr, nil)),
	})
	if err != nil {
		return err
	}
	defer svc.Close()

	chromium.UseSharedTemp()
	ctx, cancel := chromium.New(context.Background())
	defer cancel()
	// The page is open before the script starts, so that its times hold.
	if err := chromedp.Do(ctx, chromedp.EmulateViewport(1024, 600), chromedp.Navigate(svc.URL())); err != nil {
		return fmt.Errorf("opening the page (is Chromium or Chrome on the PATH?): %w", err)
	}
	run := exec.Command(reporter, append([]string{"-to", fmt.Sprintf("127.0.0.1:%d", port), "-token", token}, script...)...)
	run.Stderr = os.Stderr
	if err := run.Start(); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- run.Wait() }()
	defer run.Process.Kill()
	select {
	case err := <-ended:
		return fmt.Errorf("the fake Reporter stopped: %w", err)
	case <-time.After(after):
	}

	if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.fonts.ready.then(() => true)`, chromedp.EvalAwaitPromise)); err != nil {
		return err
	}
	png, err := chromedp.Run(ctx, chromedp.CaptureScreenshot())
	if err != nil {
		return err
	}
	return os.WriteFile(out, png, 0o644)
}

func freeUDPPort() (int, error) {
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port, nil
}

type clock struct{}

func (clock) Now() time.Time { return time.Now() }

func (clock) Ticker(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

type noScreen struct{}

func (noScreen) Blank() error { return nil }
func (noScreen) Wake() error  { return nil }
