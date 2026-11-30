package kiosk_test

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tofupup/pi-pc-monitor/kiosk"
)

// What the page is told before the first Report, and for the
// example Reports valid and all-null.
const (
	blankState   = `{"screen": "blank"}`
	validState   = `{"screen": "dashboard", "dashboard": {"cpu_temp_c": 72, "gpu_temp_c": 66, "liquid_temp_c": 35}}`
	allNullState = `{"screen": "dashboard", "dashboard": {"cpu_temp_c": null, "gpu_temp_c": null, "liquid_temp_c": null}}`
)

func TestValidReportReachesThePage(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	h.send(example(t, "valid"))

	page.expect(validState)
}

func TestReportWithTheWrongTokenDoesNotChangeThePage(t *testing.T) {
	for _, token := range []any{"wrong-token", "EXAMPLE-TOKEN", "example-token ", "", nil} {
		h := startKiosk(t)
		page := h.openPage()
		page.expect(blankState)

		stray := example(t, "valid")
		stray["token"] = token
		h.send(stray)
		h.send(example(t, "all-null"))

		// The stray would have shown first, with its numbers.
		page.expect(allNullState)
	}
}

func TestReportWithAnUnknownSchemaDoesNotChangeThePage(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	h.send(example(t, "unknown-schema"))
	h.send(example(t, "all-null"))

	page.expect(allNullState)
}

func TestDatagramsThatDoNotParseDoNotChangeThePage(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	for _, junk := range []string{"", "hello", "{", "null", "[]", "\xff\xfe", `{"schema": 1, "token": "example-token", "stats": 7}`} {
		h.sendRaw([]byte(junk))
	}
	// Junk taken for an empty Report would have shown first, as nulls.
	h.send(example(t, "valid"))

	page.expect(validState)
}

func TestUnreadableStatsReachThePageAsNull(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	h.send(example(t, "all-null"))

	page.expect(allNullState)
}

func TestMissingStatsReachThePageAsNull(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	r := example(t, "valid")
	r["stats"] = map[string]any{}
	h.send(r)

	page.expect(allNullState)
}

func TestEveryKnownExampleReportIsAccepted(t *testing.T) {
	for _, name := range []string{"many-drives", "alerts", "unknown-fields"} {
		t.Run(name, func(t *testing.T) {
			h := startKiosk(t)
			page := h.openPage()
			page.expect(blankState)

			h.send(example(t, name))

			page.expect(validState)
		})
	}
}

func TestTemperaturesAreShownAsWholeDegrees(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	r := example(t, "valid")
	stats := r["stats"].(map[string]any)
	stats["cpu_temp_c"], stats["gpu_temp_c"], stats["liquid_temp_c"] = 84.49, 84.5, -0.2
	h.send(r)

	page.expect(`{"screen": "dashboard", "dashboard": {"cpu_temp_c": 84, "gpu_temp_c": 85, "liquid_temp_c": 0}}`)
}

func TestAPageOpenedLaterGetsTheFullCurrentState(t *testing.T) {
	h := startKiosk(t)
	first := h.openPage()
	first.expect(blankState)
	h.send(example(t, "valid"))
	first.expect(validState)

	h.openPage().expect(validState)
}

func TestStateIsPushedAgainEverySecondWhileTheScreenIsLit(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.send(example(t, "valid"))
	page.expect(validState)

	for range 3 {
		// Nothing is due yet, so the next push is this Report's.
		h.clock.advance(t, 999*time.Millisecond)
		h.send(example(t, "all-null"))
		page.expect(allNullState)

		h.clock.advance(t, time.Millisecond)
		page.expect(allNullState)
		h.send(example(t, "valid"))
		page.expect(validState)
	}
}

func TestScreenIsBlankUntilTheFirstValidReportWakesIt(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.screen.expect(t, "blank")

	stray := example(t, "valid")
	stray["token"] = "wrong-token"
	h.send(stray)
	h.send(example(t, "valid"))
	page.expect(validState)
	h.send(example(t, "all-null"))
	page.expect(allNullState)

	h.screen.expect(t, "blank wake")
}

func TestPageIsServedOnLoopbackOnly(t *testing.T) {
	h := startKiosk(t)

	resp, err := http.Get(h.url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "<title>PC Monitor</title>") {
		t.Fatalf("GET /: status %d, body %q", resp.StatusCode, body)
	}

	u, err := url.Parse(h.url)
	if err != nil {
		t.Fatal(err)
	}
	if u.Hostname() != "127.0.0.1" {
		t.Fatalf("page is at %s; want 127.0.0.1", h.url)
	}
	// 127.0.0.2 answers only if the Kiosk listens on every address.
	for _, other := range append(localAddresses(t), "127.0.0.2", "::1") {
		if c, err := net.DialTimeout("tcp", net.JoinHostPort(other, u.Port()), ioTimeout); err == nil {
			c.Close()
			t.Errorf("the page's port also answers on %s", other)
		}
	}
}

func TestReportsArriveOnPort47800ByDefault(t *testing.T) {
	probe, err := net.ListenPacket("udp4", ":47800")
	if err != nil {
		t.Skipf("port 47800 is in use, perhaps by a running Kiosk: %v", err)
	}
	probe.Close()
	h := startKioskWithConfig(t, `token = "example-token"`, 47800)
	page := h.openPage()
	page.expect(blankState)

	h.send(example(t, "valid"))

	page.expect(validState)
}

func TestConfigWithoutAUsableTokenOrPortIsRefused(t *testing.T) {
	for _, config := range []string{"", `token = ""`, "token = \"example-token\"\nport = 0", "token = \"example-token\"\nport = 65536", "not toml"} {
		path := filepath.Join(t.TempDir(), "kiosk.toml")
		if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		svc, err := kiosk.Start(kiosk.Options{
			ConfigPath: path, DataDir: t.TempDir(),
			Clock: newFakeClock(), Screen: &fakeScreen{}, Log: slog.New(slog.DiscardHandler),
		})
		if err == nil {
			svc.Close()
			t.Errorf("config %q was accepted", config)
		} else if !strings.Contains(err.Error(), path) {
			t.Errorf("config %q: error %q doesn't name the file", config, err)
		}
	}
}

func localAddresses(t *testing.T) []string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			out = append(out, n.IP.String())
		}
	}
	return out
}
