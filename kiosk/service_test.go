package kiosk_test

import (
	"fmt"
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
	blankState = `{"screen": "blank"}`
	validState = `{"screen": "dashboard", "dashboard": {
		"cpu_temp_c": 72, "cpu_load_pct": 41, "cpu_power_w": 86,
		"gpu_temp_c": 66, "gpu_hotspot_temp_c": 78, "gpu_load_pct": 97, "gpu_power_w": 413, "gpu_fan_rpm": 1460,
		"liquid_temp_c": 35, "pump_rpm": 2688, "radiator_fan_rpm": 970,
		"case_fan_rear_rpm": 1090, "case_fan_top_rpm": 1050, "case_fan_bottom_rpm": 1140,
		"ram_used_gb": 23, "ram_temp_c": 45, "vrm_temp_c": 59,
		"drives": [{"label": "C: Smsng 9100", "temp_c": 48}, {"label": "D: Smsng 980", "temp_c": 40}, {"label": "E: TEAM", "temp_c": 36}],
		"cpu_dial_pct": 69, "gpu_dial_pct": 66, "liquid_dial_pct": 60
	}}`
	allNullState = `{"screen": "dashboard", "dashboard": {
		"cpu_temp_c": null, "cpu_load_pct": null, "cpu_power_w": null,
		"gpu_temp_c": null, "gpu_hotspot_temp_c": null, "gpu_load_pct": null, "gpu_power_w": null, "gpu_fan_rpm": null,
		"liquid_temp_c": null, "pump_rpm": null, "radiator_fan_rpm": null,
		"case_fan_rear_rpm": null, "case_fan_top_rpm": null, "case_fan_bottom_rpm": null,
		"ram_used_gb": null, "ram_temp_c": null, "vrm_temp_c": null,
		"drives": [{"label": "C: Smsng 9100", "temp_c": null}],
		"cpu_dial_pct": null, "gpu_dial_pct": null, "liquid_dial_pct": null
	}}`
)

// agedState is validState with no Report since, for age seconds.
func agedState(age int) string {
	return strings.Replace(validState, "{", fmt.Sprintf(`{"no_report_s": %d, `, age), 1)
}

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

	r := example(t, "all-null")
	drives := r["stats"].(map[string]any)["drives"]
	delete(drives.([]any)[0].(map[string]any), "temp_c")
	r["stats"] = map[string]any{"drives": drives}
	h.send(r)

	page.expect(allNullState)
}

func TestUnknownFieldsAndAlertsDoNotChangeTheDashboard(t *testing.T) {
	for _, name := range []string{"alerts", "unknown-fields"} {
		t.Run(name, func(t *testing.T) {
			h := startKiosk(t)
			page := h.openPage()
			page.expect(blankState)

			r := example(t, name)
			// The unknown-fields example has fewer Drives, so keep those the same.
			stats := r["stats"].(map[string]any)
			stats["drives"] = append(stats["drives"].([]any)[:2], map[string]any{"label": "E: TEAM", "temp_c": 36})
			h.send(r)

			page.expect(validState)
		})
	}
}

func TestEveryDriveReachesThePageInOrderWithItsLabelAsGiven(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	r := example(t, "many-drives")
	stats := r["stats"].(map[string]any)
	stats["drives"] = append(stats["drives"].([]any), map[string]any{"label": " <b>&  ünï…", "temp_c": 39.5})
	h.send(r)

	page.expectDashboard(`{"drives": [
		{"label": "C: Smsng 9100", "temp_c": 48}, {"label": "D: Smsng 980", "temp_c": 40},
		{"label": "E: TEAM", "temp_c": 36}, {"label": "F:", "temp_c": 33},
		{"label": "G: Backup HDD", "temp_c": 38}, {"label": "H: Media HDD", "temp_c": 41},
		{"label": "I:", "temp_c": 35}, {"label": "Samsung PSS…", "temp_c": 30},
		{"label": "WD Elements…", "temp_c": null}, {"label": "WDC WD40EZR…", "temp_c": 39},
		{"label": " <b>&  ünï…", "temp_c": 40}
	]}`)
}

func TestMissingNullOrEmptyDrivesReachThePageAsNoDrives(t *testing.T) {
	for _, stats := range []map[string]any{{}, {"drives": nil}, {"drives": []any{}}} {
		h := startKiosk(t)
		page := h.openPage()
		page.expect(blankState)

		r := example(t, "valid")
		r["stats"] = stats
		h.send(r)

		page.expectDashboard(`{"drives": []}`)
	}
}

func TestStatsAreShownAsWholeNumbers(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	h.send(withTemps(example(t, "valid"), 84.49, 84.5, -0.2))

	page.expectDashboard(`{"cpu_temp_c": 84, "gpu_temp_c": 85, "liquid_temp_c": 0}`)
}

func TestDialsFillAcrossTheirDefaultRanges(t *testing.T) {
	for _, tc := range []struct {
		cpu, gpu, liquid float64
		want             string
	}{
		{20, 20, 20, `{"cpu_dial_pct": 0, "gpu_dial_pct": 0, "liquid_dial_pct": 0}`},
		{50, 55, 35, `{"cpu_dial_pct": 40, "gpu_dial_pct": 50, "liquid_dial_pct": 60}`},
		{95, 90, 45, `{"cpu_dial_pct": 100, "gpu_dial_pct": 100, "liquid_dial_pct": 100}`},
	} {
		h := startKiosk(t)
		page := h.openPage()
		page.expect(blankState)

		h.send(withTemps(example(t, "valid"), tc.cpu, tc.gpu, tc.liquid))

		page.expectDashboard(tc.want)
	}
}

func TestAValueOutsideItsDialsRangePinsTheArcAndKeepsTheRealNumber(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	h.send(withTemps(example(t, "valid"), 110, 104, 61))
	page.expectDashboard(`{
		"cpu_temp_c": 110, "gpu_temp_c": 104, "liquid_temp_c": 61,
		"cpu_dial_pct": 100, "gpu_dial_pct": 100, "liquid_dial_pct": 100
	}`)

	h.send(withTemps(example(t, "valid"), -3, 12, 4))
	page.expectDashboard(`{
		"cpu_temp_c": -3, "gpu_temp_c": 12, "liquid_temp_c": 4,
		"cpu_dial_pct": 0, "gpu_dial_pct": 0, "liquid_dial_pct": 0
	}`)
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

		// A push is due a second after the last one, whatever it was.
		h.clock.advance(t, 999*time.Millisecond)
		h.send(example(t, "valid"))
		page.expect(validState)
		h.clock.advance(t, time.Second)
		page.expect(validState)
		h.clock.advance(t, time.Second)
		page.expect(validState)
	}
}

func TestOnlyRejectedDatagramsLeaveTheScreenBlank(t *testing.T) {
	for _, c := range []struct {
		name, reason, marker string
		change               func(r map[string]any)
	}{
		{"wrong token", "wrong token", "does not parse", func(r map[string]any) { r["token"] = "wrong-token" }},
		{"unknown schema", "unknown schema", "does not parse", func(r map[string]any) { r["schema"] = 2 }},
		{"does not parse", "does not parse", "wrong token", func(r map[string]any) { r["stats"] = 7 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := startKiosk(t)
			page := h.openPage()
			page.expect(blankState)

			stray := example(t, "valid")
			c.change(stray)
			h.send(stray)
			h.expectDropped(c.reason)
			h.sendMarker(c.marker)

			h.screen.expect(t, "blank")
			h.send(example(t, "all-null"))
			page.expect(allNullState)
		})
	}
}

func TestReportWithASequenceNumberThatIsNotHigherIsDropped(t *testing.T) {
	for _, seq := range []int{10, 9, 0, -1} {
		h := startKiosk(t)
		page := h.openPage()
		page.expect(blankState)
		h.sendSeq(example(t, "valid"), "run-a", 10)
		page.expect(validState)

		h.sendSeq(example(t, "all-null"), "run-a", seq)

		h.expectDropped("stale")
		h.sendSeq(example(t, "valid"), "run-a", 11)
		page.expect(validState)
	}
}

func TestADroppedReportsSequenceNumberDoesNotCount(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.sendSeq(example(t, "valid"), "run-a", 10)
	page.expect(validState)

	stray := example(t, "valid")
	stray["token"] = "wrong-token"
	h.sendSeq(stray, "run-a", 1000)
	h.sendSeq(stray, "run-b", 1000)
	h.sendSeq(example(t, "valid"), "run-a", 9)
	h.expectDropped("wrong token")
	h.expectDropped("stale")
	h.sendSeq(example(t, "all-null"), "run-a", 11)

	page.expect(allNullState)
}

func TestReportWithANewRunIDIsAlwaysAccepted(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.sendSeq(example(t, "valid"), "run-a", 10)
	page.expect(validState)

	h.sendSeq(example(t, "all-null"), "run-b", 1)
	page.expect(allNullState)
	h.sendSeq(example(t, "valid"), "run-b", 2)
	page.expect(validState)
}

func TestScreenGoesBlank10SecondsAfterTheLastValidReport(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	// Part of a second in, so the 10 s can't count from the Kiosk's start.
	h.clock.advance(t, 300*time.Millisecond)
	h.send(example(t, "valid"))
	page.expect(validState)

	h.clock.advance(t, 9999*time.Millisecond)
	for range 9 {
		page.expectScreen("dashboard")
	}
	h.screen.expect(t, "blank wake")
	h.clock.advance(t, time.Millisecond)
	page.expect(blankState)
	h.screen.expect(t, "blank wake blank")

	// Nothing more is pushed until a Report wakes the Screen.
	h.clock.advance(t, time.Hour)
	h.send(example(t, "all-null"))
	page.expect(allNullState)
	h.screen.expect(t, "blank wake blank wake")
}

func TestEveryValidReportRestartsThe10Seconds(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	for range 3 {
		h.send(example(t, "valid"))
		page.expect(validState)
		h.clock.advance(t, 9999*time.Millisecond)
		for range 9 {
			page.expectScreen("dashboard")
		}
	}
	h.screen.expect(t, "blank wake")
}

func TestTheReportsTimestampIsNeverUsed(t *testing.T) {
	for _, sentAt := range []any{"2001-01-01T00:00:00.000Z", "2099-01-01T00:00:00.000Z", "not a time", nil} {
		h := startKiosk(t)
		page := h.openPage()
		page.expect(blankState)
		r := example(t, "valid")
		r["sent_at"] = sentAt
		h.send(r)
		page.expect(validState)

		h.clock.advance(t, 9999*time.Millisecond)
		for range 9 {
			page.expectScreen("dashboard")
		}
		h.clock.advance(t, time.Millisecond)
		page.expect(blankState)
	}
}

func TestRejectedDatagramsDoNotPostponeBlank(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.sendSeq(example(t, "valid"), "run-a", 10)
	page.expect(validState)
	h.clock.advance(t, 9999*time.Millisecond)
	for range 9 {
		page.expectScreen("dashboard")
	}

	h.sendSeq(example(t, "valid"), "run-a", 10)
	h.expectDropped("stale")
	h.sendMarker("wrong token")
	h.sendMarker("does not parse")
	h.clock.advance(t, time.Millisecond)

	page.expect(blankState)
}

func TestAStaleReportDoesNotWakeTheScreen(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.sendSeq(example(t, "valid"), "run-a", 10)
	page.expect(validState)
	h.clock.advance(t, 10*time.Second)
	for range 9 {
		page.expectScreen("dashboard")
	}
	page.expect(blankState)

	h.sendSeq(example(t, "valid"), "run-a", 10)
	h.expectDropped("stale")
	h.sendMarker("does not parse")

	h.screen.expect(t, "blank wake blank")
	h.sendSeq(example(t, "all-null"), "run-a", 11)
	page.expect(allNullState)
}

func TestAStoppingReportBlanksTheScreenAtOnceAndTheNextReportWakesIt(t *testing.T) {
	for _, next := range []struct {
		name, runID string
		seq         int
	}{{"same run", "run-a", 13}, {"new run", "run-b", 1}} {
		t.Run(next.name, func(t *testing.T) {
			h := startKiosk(t)
			page := h.openPage()
			page.expect(blankState)
			h.sendSeq(example(t, "valid"), "run-a", 10)
			page.expect(validState)

			h.sendSeq(example(t, "stopping"), "run-a", 12)
			page.expect(blankState)
			h.screen.expect(t, "blank wake blank")

			// One it overtook on the way doesn't wake the Screen.
			h.sendSeq(example(t, "valid"), "run-a", 11)
			h.expectDropped("stale")
			h.sendMarker("does not parse")
			h.screen.expect(t, "blank wake blank")

			h.sendSeq(example(t, "all-null"), next.runID, next.seq)
			page.expect(allNullState)
			h.screen.expect(t, "blank wake blank wake")
		})
	}
}

func TestAStoppingReportWhileBlankLeavesTheScreenBlank(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	h.send(example(t, "stopping"))
	h.sendMarker("does not parse")

	h.screen.expect(t, "blank")
}

func TestTheReportsAgeIsSentFrom3SecondsWithTheLastValues(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	for range 2 {
		h.clock.advance(t, 300*time.Millisecond)
		h.send(example(t, "valid"))
		page.expect(validState)

		for range 2 {
			h.clock.advance(t, time.Second)
			page.expect(validState)
		}
		h.clock.advance(t, 999*time.Millisecond)
		h.clock.advance(t, time.Millisecond)
		page.expect(agedState(3))
		for age := 4; age <= 9; age++ {
			h.clock.advance(t, time.Second)
			page.expect(agedState(age))
		}
	}

	// The next valid Report ends it; a stray one doesn't.
	stray := example(t, "all-null")
	stray["token"] = "wrong-token"
	h.send(stray)
	h.send(example(t, "valid"))
	page.expect(validState)
}

func TestARejectedStoppingReportDoesNotBlankTheScreen(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.sendSeq(example(t, "valid"), "run-a", 10)
	page.expect(validState)

	h.sendSeq(example(t, "stopping"), "run-a", 10)
	h.expectDropped("stale")
	stray := example(t, "stopping")
	stray["token"] = "wrong-token"
	h.sendSeq(stray, "run-a", 11)
	h.expectDropped("wrong token")
	h.sendMarker("does not parse")

	h.screen.expect(t, "blank wake")
	h.sendSeq(example(t, "all-null"), "run-a", 11)
	page.expect(allNullState)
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

func withTemps(report map[string]any, cpu, gpu, liquid float64) map[string]any {
	stats := report["stats"].(map[string]any)
	stats["cpu_temp_c"], stats["gpu_temp_c"], stats["liquid_temp_c"] = cpu, gpu, liquid
	return report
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
