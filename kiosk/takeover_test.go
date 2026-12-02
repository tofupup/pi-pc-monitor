package kiosk_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What the page is told for the example Report alerts: two alerts that aren't
// Dismissed, oldest first, and one that is.
const exampleAlerts = `[
	{"title": "Hardware error logged by Windows", "detail": "WHEA-Logger event 18: fatal machine check on processor core 3 (cache hierarchy).", "since": "Mon 30 Nov 03:14"},
	{"title": "Test alert", "detail": "", "since": "Mon 30 Nov 13:02"}
]`

// takeover is the takeover of alerts, with dismissed more not shown, while
// validState's Report is the last to have arrived.
func takeover(t *testing.T, alerts string, dismissed int) string {
	t.Helper()
	return merge(t, validState, `{"screen": "takeover", "alerts": `+alerts+`, "dismissed_alerts": `+itoa(dismissed)+`}`)
}

// takeoverNotReporting is the takeover of alerts once Reports have stopped.
func takeoverNotReporting(t *testing.T, alerts string, dismissed int) string {
	t.Helper()
	return merge(t, `{"screen": "takeover", "pc_not_reporting": true}`, `{"alerts": `+alerts+`, "dismissed_alerts": `+itoa(dismissed)+`}`)
}

// merge is state with fields added or replaced. A field set to 0 is left out, as
// the service leaves it out.
func merge(t *testing.T, state, fields string) string {
	t.Helper()
	var s, f map[string]any
	if err := json.Unmarshal([]byte(state), &s); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(fields), &f); err != nil {
		t.Fatal(err)
	}
	for k, v := range f {
		if v == 0.0 {
			delete(s, k)
		} else {
			s[k] = v
		}
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// withAlerts is a Report carrying these alerts in place of its own.
func withAlerts(t *testing.T, report map[string]any, alerts string) map[string]any {
	t.Helper()
	var list any
	if err := json.Unmarshal([]byte(alerts), &list); err != nil {
		t.Fatal(err)
	}
	report["alerts"] = list
	return report
}

// dismissedState is validState with the Dismissed sign for n alerts.
func dismissedState(t *testing.T, n int) string {
	t.Helper()
	return merge(t, validState, `{"dismissed_alerts": `+itoa(n)+`}`)
}

const (
	testAlert          = `{"id": "test@2026-11-30T13:02:44.1234567Z", "title": "Test alert", "detail": "", "since": "Mon 30 Nov 13:02", "dismissed": false}`
	dismissedTestAlert = `{"id": "test@2026-11-30T13:02:44.1234567Z", "title": "Test alert", "detail": "", "since": "Mon 30 Nov 13:02", "dismissed": true}`
	shownTestAlert     = `[{"title": "Test alert", "detail": "", "since": "Mon 30 Nov 13:02"}]`
	driveAlert         = `{"id": "drive-d-failing@2026-11-22T09:41:12.3456789Z", "title": "Drive D: is failing", "detail": "Back up D:.", "since": "Sun 22 Nov 09:41", "dismissed": true}`
)

func TestAnAlertThatIsNotDismissedTakesOverTheScreen(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	h.send(example(t, "alerts"))

	page.expect(takeover(t, exampleAlerts, 1))
	h.screen.expect(t, "blank wake")
	h.expectLogged("INFO", "Alerts", map[string]any{"active": 2, "dismissed": 1})
}

func TestTheTakeoverShowsEveryAlertAsGiven(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	h.send(withAlerts(t, example(t, "valid"), `[
		{"id": "a@2026-11-30T13:02:44.1234567Z", "title": " <b>Größe</b> &amp;  ", "detail": "Line one\nline two", "since": "", "dismissed": false},
		{"id": "b@2026-11-30T13:02:45.1234567Z", "title": "", "detail": "", "since": "Mon 30 Nov 13:02", "dismissed": false, "severity": "high"}
	]`))

	page.expect(takeover(t, `[
		{"title": " <b>Größe</b> &amp;  ", "detail": "Line one\nline two", "since": ""},
		{"title": "", "detail": "", "since": "Mon 30 Nov 13:02"}
	]`, 0))
}

func TestTheTakeoverShowsAlertsOldestFirst(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	// "@" may be in a key, and an id that doesn't say when goes last.
	h.send(withAlerts(t, example(t, "valid"), `[
		{"id": "no-time", "title": "E", "detail": "", "since": "", "dismissed": false},
		{"id": "c@2026-12-01T00:00:00.0000000Z", "title": "D", "detail": "", "since": "", "dismissed": false},
		{"id": "bad@yesterday", "title": "F", "detail": "", "since": "", "dismissed": false},
		{"id": "a@x@2026-11-01T00:00:00.0000001Z", "title": "B", "detail": "", "since": "", "dismissed": false},
		{"id": "b@2026-11-01T00:00:00.0000000Z", "title": "A", "detail": "", "since": "", "dismissed": false},
		{"id": "z@2026-11-15T00:00:00.0000000Z", "title": "C1", "detail": "", "since": "", "dismissed": false},
		{"id": "y@2026-11-15T00:00:00.0000000Z", "title": "C2", "detail": "", "since": "", "dismissed": false},
		{"id": "2026-10-01T00:00:00.0000000Z", "title": "G", "detail": "", "since": "", "dismissed": false}
	]`))

	page.expect(takeover(t, `[
		{"title": "A", "detail": "", "since": ""}, {"title": "B", "detail": "", "since": ""},
		{"title": "C1", "detail": "", "since": ""}, {"title": "C2", "detail": "", "since": ""},
		{"title": "D", "detail": "", "since": ""}, {"title": "E", "detail": "", "since": ""},
		{"title": "F", "detail": "", "since": ""}, {"title": "G", "detail": "", "since": ""}
	]`, 0))
}

func TestAlertsThatBeganTogetherKeepTheirOrder(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	// Enough that an unstable sort would reorder them.
	var given, want []string
	for i := range 40 {
		id := "k@2026-11-30T13:02:44.1234567Z"
		if i%3 == 0 {
			id = "no-time"
		}
		title := itoa(i)
		given = append(given, `{"id": "`+id+`", "title": "`+title+`", "detail": "", "since": "", "dismissed": false}`)
		if i%3 != 0 {
			want = append(want, `{"title": "`+title+`", "detail": "", "since": ""}`)
		}
	}
	for i := 0; i < 40; i += 3 {
		want = append(want, `{"title": "`+itoa(i)+`", "detail": "", "since": ""}`)
	}
	h.send(withAlerts(t, example(t, "valid"), "["+strings.Join(given, ",")+"]"))

	page.expect(takeover(t, "["+strings.Join(want, ",")+"]", 0))
}

func TestOnlyDismissedAlertsLeaveTheDashboardWithTheirCount(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	h.send(withAlerts(t, example(t, "valid"), `[`+driveAlert+`]`))
	page.expect(dismissedState(t, 1))
	h.send(withAlerts(t, example(t, "valid"), `[`+driveAlert+`, `+dismissedTestAlert+`]`))
	page.expect(dismissedState(t, 2))

	h.send(example(t, "valid"))
	page.expect(validState)
	h.screen.expect(t, "blank wake")
}

func TestDismissingTheLastAlertBringsBackTheDashboardAndClearingItTheSign(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.send(withAlerts(t, example(t, "valid"), `[`+testAlert+`]`))
	page.expect(takeover(t, shownTestAlert, 0))

	h.send(withAlerts(t, example(t, "valid"), `[`+dismissedTestAlert+`]`))
	page.expect(dismissedState(t, 1))

	h.send(withAlerts(t, example(t, "valid"), `[`+testAlert+`]`))
	page.expect(takeover(t, shownTestAlert, 0))

	h.send(example(t, "valid"))
	page.expect(validState)
	h.screen.expect(t, "blank wake")
}

func TestAReportWithoutAlertsClearsThemAll(t *testing.T) {
	for _, alerts := range []any{nil, "missing"} {
		h := startKiosk(t)
		page := h.openPage()
		page.expect(blankState)
		h.send(example(t, "alerts"))
		page.expect(takeover(t, exampleAlerts, 1))

		r := example(t, "valid")
		if alerts == "missing" {
			delete(r, "alerts")
		} else {
			r["alerts"] = alerts
		}
		h.send(r)

		page.expect(validState)
	}
}

func TestAReportWhoseAlertsDoNotParseIsDropped(t *testing.T) {
	for _, alerts := range []string{`7`, `{}`, `[7]`, `[{"title": 7}]`, `[{"dismissed": "yes"}]`} {
		h := startKiosk(t)
		page := h.openPage()
		page.expect(blankState)

		h.send(withAlerts(t, example(t, "valid"), alerts))
		h.expectDropped("does not parse")
		h.send(example(t, "all-null"))

		page.expect(allNullState)
	}
}

func TestTheTakeoverStaysUpWhenReportsStopAndSaysSo(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.clock.advance(t, 300*time.Millisecond)
	h.send(example(t, "alerts"))
	page.expect(takeover(t, exampleAlerts, 1))

	// With the last values until then, and no age.
	h.clock.advance(t, 9999*time.Millisecond)
	for range 9 {
		page.expect(takeover(t, exampleAlerts, 1))
	}
	h.clock.advance(t, time.Millisecond)
	page.expect(takeoverNotReporting(t, exampleAlerts, 1))

	// Pushed every second, for as long as it lasts.
	for range 3600 {
		h.clock.advance(t, time.Second)
		page.expect(takeoverNotReporting(t, exampleAlerts, 1))
	}
	h.screen.expect(t, "blank wake")

	// A Report that Clears the alerts brings the Dashboard back.
	h.send(example(t, "valid"))
	page.expect(validState)
	h.screen.expect(t, "blank wake")
}

func TestReportsReturningBringTheirValuesBackToTheTakeover(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.send(example(t, "alerts"))
	page.expect(takeover(t, exampleAlerts, 1))
	h.clock.advance(t, 10*time.Second)
	for range 9 {
		page.expectScreen("takeover")
	}
	page.expect(takeoverNotReporting(t, exampleAlerts, 1))

	h.send(example(t, "alerts"))

	page.expect(takeover(t, exampleAlerts, 1))
}

func TestAStoppingReportWithAnAlertSaysThePCIsNotReportingAtOnce(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.send(example(t, "valid"))
	page.expect(validState)

	h.send(withAlerts(t, example(t, "stopping"), `[`+driveAlert+`, `+testAlert+`]`))

	page.expect(takeoverNotReporting(t, shownTestAlert, 1))
	h.clock.advance(t, time.Second)
	page.expect(takeoverNotReporting(t, shownTestAlert, 1))
	h.screen.expect(t, "blank wake")
}

func TestTheScreenGoesBlankWhenReportsStopAndEveryAlertIsDismissed(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		h := startKiosk(t)
		page := h.openPage()
		page.expect(blankState)
		h.send(withAlerts(t, example(t, "valid"), `[`+driveAlert+`]`))
		page.expect(dismissedState(t, 1))

		h.clock.advance(t, 10*time.Second)
		for range 9 {
			page.expectScreen("dashboard")
		}

		page.expect(blankState)
		h.screen.expect(t, "blank wake blank")
	})
	t.Run("stopping", func(t *testing.T) {
		h := startKiosk(t)
		page := h.openPage()
		page.expect(blankState)
		h.send(example(t, "alerts"))
		page.expect(takeover(t, exampleAlerts, 1))

		h.send(withAlerts(t, example(t, "stopping"), `[`+driveAlert+`]`))

		page.expect(blankState)
		h.screen.expect(t, "blank wake blank")
	})
}

func TestTheDashboardsAgeIsSentWithTheDismissedSign(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.send(withAlerts(t, example(t, "valid"), `[`+driveAlert+`]`))
	page.expect(dismissedState(t, 1))

	h.clock.advance(t, 3*time.Second)
	page.expect(dismissedState(t, 1))
	page.expect(dismissedState(t, 1))
	page.expect(merge(t, dismissedState(t, 1), `{"no_report_s": 3}`))
}

func TestAnAlertComesBackAfterARestartUntilAReportArrives(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.send(example(t, "alerts"))
	page.expect(takeover(t, exampleAlerts, 1))
	// Reports stopping Clears nothing.
	h.clock.advance(t, time.Minute)

	h.restart()

	page = h.openPage()
	page.expect(takeoverNotReporting(t, exampleAlerts, 1))
	h.screen.expect(t, "wake")
	h.clock.advance(t, time.Second)
	page.expect(takeoverNotReporting(t, exampleAlerts, 1))
	h.expectLogged("INFO", "Alerts restored", map[string]any{"active": 2, "dismissed": 1})

	// A Report Clears them, and the list is saved without them.
	h.send(example(t, "valid"))
	page.expect(validState)
	h.restart()
	h.openPage().expect(blankState)
	h.screen.expect(t, "blank")
}

func TestEveryChangeToTheAlertsIsSaved(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	for _, c := range []struct{ alerts, restored string }{
		{`[` + testAlert + `]`, takeoverNotReporting(t, shownTestAlert, 0)},
		// The same occurrence, rewritten: only its text changes.
		{`[{"id": "test@2026-11-30T13:02:44.1234567Z", "title": "New title", "detail": "", "since": "Mon 30 Nov 13:02", "dismissed": false}]`,
			takeoverNotReporting(t, `[{"title": "New title", "detail": "", "since": "Mon 30 Nov 13:02"}]`, 0)},
		{`[{"id": "test@2026-11-30T13:02:44.1234567Z", "title": "New title", "detail": "New detail", "since": "Mon 30 Nov 13:02", "dismissed": false}]`,
			takeoverNotReporting(t, `[{"title": "New title", "detail": "New detail", "since": "Mon 30 Nov 13:02"}]`, 0)},
		{`[{"id": "test@2026-11-30T13:02:44.1234567Z", "title": "New title", "detail": "New detail", "since": "Now", "dismissed": false}]`,
			takeoverNotReporting(t, `[{"title": "New title", "detail": "New detail", "since": "Now"}]`, 0)},
		{`[` + dismissedTestAlert + `]`, blankState},
		{`[` + dismissedTestAlert + `, ` + driveAlert + `]`, blankState},
		{`[` + driveAlert + `, ` + testAlert + `]`, takeoverNotReporting(t, shownTestAlert, 1)},
	} {
		h.send(withAlerts(t, example(t, "valid"), c.alerts))
		h.sendMarker("does not parse")
		h.restart()
		h.openPage().expect(c.restored)
	}
}

func TestOnlyDismissedAlertsRestoredLeaveTheScreenBlank(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.send(withAlerts(t, example(t, "valid"), `[`+driveAlert+`]`))
	page.expect(dismissedState(t, 1))

	h.restart()

	page = h.openPage()
	page.expect(blankState)
	h.screen.expect(t, "blank")
	// The sign comes back with Reports.
	h.send(withAlerts(t, example(t, "valid"), `[`+driveAlert+`]`))
	page.expect(dismissedState(t, 1))
}

func TestASavedListThatCannotBeReadIsLost(t *testing.T) {
	for _, saved := range []string{"", "not json", `{"id": "a"}`, `[{"title": 7}]`} {
		h := startKiosk(t)
		if err := os.WriteFile(filepath.Join(h.dataDir, "alerts.json"), []byte(saved), 0o600); err != nil {
			t.Fatal(err)
		}

		h.restart()

		h.openPage().expect(blankState)
		h.screen.expect(t, "blank")
		h.expectLogged("WARN", "Saved alerts could not be read", map[string]any{"file": filepath.Join(h.dataDir, "alerts.json")})
	}
}

func TestAnAlertIsShownEvenIfItCannotBeSaved(t *testing.T) {
	h := startKiosk(t)
	// A file where the data folder should be.
	h.dataDir = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(h.dataDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.restart()
	page := h.openPage()
	page.expect(blankState)

	h.send(example(t, "alerts"))

	page.expect(takeover(t, exampleAlerts, 1))
	h.expectLogged("ERROR", "Alerts could not be saved", map[string]any{"file": filepath.Join(h.dataDir, "alerts.json")})
}

func TestAFailedSaveIsTriedAgainWithTheNextReport(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only folder")
	}
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.send(example(t, "alerts"))
	page.expect(takeover(t, exampleAlerts, 1))
	h.expectNotLogged("Alerts saved again")
	// The data folder turns read-only, and Reports Clear the alerts.
	if err := os.Chmod(h.dataDir, 0o500); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		h.send(example(t, "valid"))
		page.expect(validState)
	}
	h.expectLoggedTimes("Alerts could not be saved", 1)

	// Once it can be written, the same Report saves the list.
	if err := os.Chmod(h.dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	h.send(example(t, "valid"))
	page.expect(validState)
	h.expectLogged("INFO", "Alerts saved again", nil)
	h.expectLoggedTimes("Alerts could not be saved", 1)
	h.restart()

	h.openPage().expect(blankState)
}

func TestAnUnchangedAlertListIsNotWrittenAgain(t *testing.T) {
	h := startKiosk(t)
	h.send(example(t, "alerts"))
	h.sendMarker("does not parse")
	path := filepath.Join(h.dataDir, "alerts.json")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	h.send(example(t, "alerts"))
	h.sendMarker("wrong token")

	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Fatal("the alert list was written again, unchanged")
	}
}

func TestAFirstStartHasNoSavedAlertsAndSaysNothingOfIt(t *testing.T) {
	h := startKiosk(t)

	h.openPage().expect(blankState)

	h.expectNotLogged("Saved alerts could not be read")
	h.expectNotLogged("Alerts restored")
}

func TestARestoredEmptyListSaysNothingOfIt(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)
	h.send(example(t, "alerts"))
	page.expect(takeover(t, exampleAlerts, 1))
	h.send(example(t, "valid"))
	page.expect(validState)

	h.restart()

	h.openPage().expect(blankState)
	h.expectNotLogged("Alerts restored")
}

func TestTheDataFolderIsMadeIfItIsMissing(t *testing.T) {
	h := startKiosk(t)
	h.dataDir = filepath.Join(t.TempDir(), "new", "folder")
	h.restart()
	h.openPage().expect(blankState)

	h.send(example(t, "alerts"))
	h.sendMarker("does not parse")
	h.restart()

	h.openPage().expect(takeoverNotReporting(t, exampleAlerts, 1))
}
