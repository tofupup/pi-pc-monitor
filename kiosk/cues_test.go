package kiosk_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"testing"
	"time"
)

// cueStats are the temperatures with a cue of their own, and their default
// levels from the spec.
var cueStats = []struct {
	stat      string
	warm, hot float64
}{
	{"cpu_temp_c", 85, 92},
	{"gpu_temp_c", 80, 87},
	{"gpu_hotspot_temp_c", 95, 105},
	{"liquid_temp_c", 38, 42},
	{"vrm_temp_c", 85, 100},
	{"ram_temp_c", 55, 65},
}

// expectCues checks every cue in the next state pushed to the page. A Drive's is
// under its label.
func (p *page) expectCues(want map[string]string) {
	p.t.Helper()
	next := p.next()
	var state struct {
		Dashboard struct {
			Cues   map[string]string
			Drives []struct{ Label, Cue string }
		}
	}
	if err := json.Unmarshal([]byte(next), &state); err != nil {
		p.t.Fatal(err)
	}
	got := map[string]string{}
	maps.Copy(got, state.Dashboard.Cues)
	for _, d := range state.Dashboard.Drives {
		if d.Cue != "" {
			got[d.Label] = d.Cue
		}
	}
	if !maps.Equal(got, want) {
		p.t.Fatalf("cues: %v; want %v\nin %s", got, want, next)
	}
}

// expectCueOf checks that the only cue, if any, is the one named.
func (p *page) expectCueOf(name, cue string) {
	p.t.Helper()
	want := map[string]string{}
	if cue != "" {
		want[name] = cue
	}
	p.expectCues(want)
}

// reportOf is a Report with nothing readable but the Stats given.
func reportOf(t *testing.T, stats map[string]any) map[string]any {
	t.Helper()
	r := example(t, "all-null")
	maps.Copy(r["stats"].(map[string]any), stats)
	return r
}

func driveAt(label string, temp any) map[string]any {
	return map[string]any{"label": label, "temp_c": temp}
}

func TestTemperaturesHaveCuesAtTheDefaultLevels(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	// Up and back down: a cue ends exactly where it starts.
	at := func(warm, hot float64) []struct {
		temp float64
		cue  string
	} {
		return []struct {
			temp float64
			cue  string
		}{{warm - 1, ""}, {warm, "warm"}, {hot - 1, "warm"}, {hot, "hot"}, {hot + 50, "hot"},
			{hot, "hot"}, {hot - 1, "warm"}, {warm, "warm"}, {warm - 1, ""}}
	}
	for _, c := range cueStats {
		for _, step := range at(c.warm, c.hot) {
			h.send(reportOf(t, map[string]any{c.stat: step.temp}))
			page.expectCueOf(c.stat, step.cue)
		}
	}
	for _, step := range at(60, 70) {
		h.send(reportOf(t, map[string]any{"drives": []any{driveAt("C:", step.temp)}}))
		page.expectCueOf("C:", step.cue)
	}
}

func TestDrivesHaveACueEachFromOneSharedPair(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	h.send(reportOf(t, map[string]any{"drives": []any{
		driveAt("C:", 59), driveAt("D:", 60), driveAt("E:", nil), driveAt("F:", 70),
	}}))

	page.expectCues(map[string]string{"D:": "warm", "F:": "hot"})
}

func TestACueAgreesWithTheWholeDegreeShown(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	type step struct {
		temp, shown float64
		cue         string
	}
	around := func(warm, hot float64) []step {
		return []step{
			{warm - 0.51, warm - 1, ""}, {warm - 0.5, warm, "warm"},
			{hot - 0.51, hot - 1, "warm"}, {hot - 0.5, hot, "hot"},
		}
	}
	for _, c := range cueStats {
		for _, step := range around(c.warm, c.hot) {
			h.send(reportOf(t, map[string]any{c.stat: step.temp}))
			page.expectCueOf(c.stat, step.cue)
			h.clock.advance(t, time.Second)
			page.expectDashboard(fmt.Sprintf(`{%q: %v}`, c.stat, step.shown))
		}
	}
	for _, step := range around(60, 70) {
		h.send(reportOf(t, map[string]any{"drives": []any{driveAt("C:", step.temp)}}))
		page.expectCueOf("C:", step.cue)
		h.clock.advance(t, time.Second)
		page.expectDashboard(fmt.Sprintf(`{"drives": [{"label": "C:", "temp_c": %v%s}]}`, step.shown,
			map[string]string{"": "", "warm": `, "cue": "warm"`, "hot": `, "cue": "hot"`}[step.cue]))
	}
}

func TestOnlyTemperaturesHaveCues(t *testing.T) {
	h := startKiosk(t)
	page := h.openPage()
	page.expect(blankState)

	stats := map[string]any{}
	for name := range example(t, "valid")["stats"].(map[string]any) {
		stats[name] = 9999
	}
	stats["drives"] = []any{}
	h.send(reportOf(t, stats))

	want := map[string]string{}
	for _, c := range cueStats {
		want[c.stat] = "hot"
	}
	page.expectCues(want)
}

// startKioskWithSettings starts a Kiosk with settings after the required ones.
func startKioskWithSettings(t *testing.T, settings string) *harness {
	t.Helper()
	port := freeUDPPort(t)
	return startKioskWithConfig(t, fmt.Sprintf("token = %q\nport = %d\n%s", exampleToken, port, settings), port)
}

func TestEveryPairOfLevelsIsASetting(t *testing.T) {
	// Each is its own, so no other setting can stand in for it. Below zero, so a
	// "—" taken for 0 would be hot.
	level := func(i int) int { return -100 + 10*i }
	settings := ""
	for i, name := range []string{"cpu", "gpu", "gpu_hotspot", "liquid", "vrm", "ram", "drives"} {
		settings += fmt.Sprintf("[cues.%s]\nwarm = %d\nhot = %d\n", name, level(i), level(i)+5)
	}
	h := startKioskWithSettings(t, settings)
	page := h.openPage()
	page.expect(blankState)

	for i := range len(cueStats) + 1 {
		for _, step := range []struct {
			over int
			cue  string
		}{{-1, ""}, {0, "warm"}, {4, "warm"}, {5, "hot"}} {
			name, stats := "C:", map[string]any{"drives": []any{driveAt("C:", level(i)+step.over)}}
			if i < len(cueStats) {
				name = cueStats[i].stat
				stats = map[string]any{name: level(i) + step.over}
			}
			h.send(reportOf(t, stats))
			page.expectCueOf(name, step.cue)
		}
	}
	h.send(reportOf(t, nil))
	page.expectCues(map[string]string{})
	h.expectNoConfigWarnings()
}

func TestWarmAndHotCanBeTheSameOrPartOfADegree(t *testing.T) {
	h := startKioskWithSettings(t, "[cues.cpu]\nwarm = 50\nhot = 50\n[cues.gpu]\nwarm = 50.5\nhot = 51.5\n")
	page := h.openPage()
	page.expect(blankState)

	h.send(reportOf(t, map[string]any{"cpu_temp_c": 49, "gpu_temp_c": 50}))
	page.expectCues(map[string]string{})
	h.send(reportOf(t, map[string]any{"cpu_temp_c": 50, "gpu_temp_c": 51}))
	page.expectCues(map[string]string{"cpu_temp_c": "hot", "gpu_temp_c": "warm"})
	h.expectNoConfigWarnings()
}

func TestAMissingLevelUsesItsDefault(t *testing.T) {
	h := startKioskWithSettings(t, "[cues.cpu]\nwarm = 50\n[cues.gpu]\nhot = 99\n[cues.ram]\n[dials.cpu]\nmin = 45\n[dials.gpu]\nmax = 120\n")
	page := h.openPage()
	page.expect(blankState)

	for _, c := range []struct {
		stat string
		temp int
		cue  string
	}{
		{"cpu_temp_c", 50, "warm"}, {"cpu_temp_c", 91, "warm"}, {"cpu_temp_c", 92, "hot"},
		{"gpu_temp_c", 79, ""}, {"gpu_temp_c", 80, "warm"}, {"gpu_temp_c", 98, "warm"}, {"gpu_temp_c", 99, "hot"},
		{"ram_temp_c", 54, ""}, {"ram_temp_c", 55, "warm"}, {"ram_temp_c", 65, "hot"},
		{"liquid_temp_c", 37, ""}, {"liquid_temp_c", 38, "warm"}, {"liquid_temp_c", 42, "hot"},
	} {
		h.send(reportOf(t, map[string]any{c.stat: c.temp}))
		page.expectCueOf(c.stat, c.cue)
	}
	// 45 to 95, 20 to 120, and the default 20 to 45.
	h.send(withTemps(example(t, "valid"), 70, 70, 30))
	page.expectDashboard(`{"cpu_dial_pct": 50, "gpu_dial_pct": 50, "liquid_dial_pct": 40}`)
	h.expectNoConfigWarnings()
}

func TestDialRangesAreSettingsOfTheirOwn(t *testing.T) {
	h := startKioskWithSettings(t, `
		[dials.cpu]
		min = 0
		max = 200
		[dials.gpu]
		min = 20.5
		max = 23
		[dials.liquid]
		min = 30
		max = 40
	`)
	page := h.openPage()
	page.expect(blankState)

	h.send(withTemps(example(t, "valid"), 100, 22, 37))
	page.expectDashboard(`{"cpu_dial_pct": 50, "gpu_dial_pct": 60, "liquid_dial_pct": 70}`)
	h.send(withTemps(example(t, "valid"), 20, 21, 39))
	page.expectDashboard(`{"cpu_dial_pct": 10, "gpu_dial_pct": 20, "liquid_dial_pct": 90}`)
	// The cues are still the default ones.
	for _, c := range cueStats {
		for temp, cue := range map[float64]string{c.warm - 1: "", c.warm: "warm", c.hot - 1: "warm", c.hot: "hot"} {
			h.send(reportOf(t, map[string]any{c.stat: temp}))
			page.expectCueOf(c.stat, cue)
		}
	}
}

func TestADialsEndCanBePartOfADegree(t *testing.T) {
	h := startKioskWithSettings(t, "[dials.cpu]\nmin = 30\nmax = 32.5\n[dials.gpu]\nmin = 30.5\nmax = 33\n")
	page := h.openPage()
	page.expect(blankState)

	h.send(withTemps(example(t, "valid"), 31, 32, 35))

	page.expectDashboard(`{"cpu_dial_pct": 40, "gpu_dial_pct": 60}`)
}

func TestLevelsDoNotMoveTheDials(t *testing.T) {
	h := startKioskWithSettings(t, "[cues.cpu]\nwarm = 1\nhot = 2\n[cues.gpu]\nwarm = 1\nhot = 2\n[cues.liquid]\nwarm = 1\nhot = 2\n")
	page := h.openPage()
	page.expect(blankState)

	h.send(withTemps(example(t, "valid"), 50, 55, 35))

	page.expectDashboard(`{"cpu_dial_pct": 40, "gpu_dial_pct": 50, "liquid_dial_pct": 60}`)
}

func TestABadPairFallsBackToItsDefaultWithAWarning(t *testing.T) {
	for _, c := range []struct{ name, bad, key, problem string }{
		{"warm above hot", "[cues.cpu]\nwarm = 60\nhot = 50", "cues.cpu", "warm (60) is above hot (50)"},
		{"warm above the default hot", "[cues.cpu]\nwarm = 93", "cues.cpu", "warm (93) is above hot (92)"},
		{"hot below the default warm", "[cues.cpu]\nhot = 84", "cues.cpu", "warm (85) is above hot (84)"},
		{"warm not a number", "[cues.cpu]\nwarm = \"60\"\nhot = 61", "cues.cpu", "warm is not a number"},
		{"hot not a number", "[cues.cpu]\nwarm = 60\nhot = true", "cues.cpu", "hot is not a number"},
		{"hot a table", "[cues.cpu]\nwarm = 60\nhot = {}", "cues.cpu", "hot is not a number"},
		{"warm nan", "[cues.cpu]\nwarm = nan\nhot = 61", "cues.cpu", "warm is not a number"},
		{"hot nan", "[cues.cpu]\nwarm = 60\nhot = nan", "cues.cpu", "hot is not a number"},
		{"warm infinite", "[cues.cpu]\nwarm = -inf\nhot = 61", "cues.cpu", "warm is not a number"},
		{"hot infinite", "[cues.cpu]\nwarm = 60\nhot = inf", "cues.cpu", "hot is not a number"},
		{"a pair that's a number", "[cues]\ncpu = 60", "cues.cpu", "not a table"},
		{"a pair that's a list", "[[cues.cpu]]\nwarm = 60", "cues.cpu", "not a table"},
		{"a dial's min above its max", "[dials.cpu]\nmin = 90\nmax = 30", "dials.cpu", "min (90) is not below max (30)"},
		{"a dial's min at its max", "[dials.cpu]\nmin = 30\nmax = 30", "dials.cpu", "min (30) is not below max (30)"},
		{"a dial's min above the default max", "[dials.cpu]\nmin = 96", "dials.cpu", "min (96) is not below max (95)"},
		{"a dial's max below the default min", "[dials.cpu]\nmax = 19", "dials.cpu", "min (20) is not below max (19)"},
		{"a dial's min not a number", "[dials.cpu]\nmin = \"30\"\nmax = 60", "dials.cpu", "min is not a number"},
		{"a dial's max not a number", "[dials.cpu]\nmin = 30\nmax = []", "dials.cpu", "max is not a number"},
		{"a dial's max infinite", "[dials.cpu]\nmin = 30\nmax = inf", "dials.cpu", "max is not a number"},
		{"a dial that's a number", "[dials]\ncpu = 60", "dials.cpu", "not a table"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Good ones beside it, which must survive.
			h := startKioskWithSettings(t, c.bad+"\n[cues.gpu]\nwarm = 30\nhot = 40\n[dials.gpu]\nmin = 0\nmax = 200\n")
			page := h.openPage()
			page.expect(blankState)
			h.expectConfigWarning(c.key, c.problem)
			h.expectNoConfigWarnings()

			for temp, cue := range map[int]string{84: "", 85: "warm", 91: "warm", 92: "hot"} {
				h.send(reportOf(t, map[string]any{"cpu_temp_c": temp}))
				page.expectCueOf("cpu_temp_c", cue)
			}
			for temp, cue := range map[int]string{29: "", 30: "warm", 40: "hot"} {
				h.send(reportOf(t, map[string]any{"gpu_temp_c": temp}))
				page.expectCueOf("gpu_temp_c", cue)
			}
			h.send(withTemps(example(t, "valid"), 50, 100, 35))
			page.expectDashboard(`{"cpu_dial_pct": 40, "gpu_dial_pct": 50, "liquid_dial_pct": 60}`)
		})
	}
}

func TestEveryBadPairIsWarnedOfByName(t *testing.T) {
	settings := ""
	var cues, dials []string
	for _, name := range []string{"cpu", "gpu", "gpu_hotspot", "liquid", "vrm", "ram", "drives"} {
		settings += fmt.Sprintf("[cues.%s]\nwarm = 2\nhot = 1\n", name)
		cues = append(cues, "cues."+name)
	}
	for _, name := range []string{"cpu", "gpu", "liquid"} {
		settings += fmt.Sprintf("[dials.%s]\nmin = 2\nmax = 1\n", name)
		dials = append(dials, "dials."+name)
	}
	h := startKioskWithSettings(t, settings)

	for _, key := range cues {
		h.expectConfigWarning(key, "warm (2) is above hot (1)")
	}
	for _, key := range dials {
		h.expectConfigWarning(key, "min (2) is not below max (1)")
	}
	h.expectNoConfigWarnings()
}

func TestCuesOrDialsThatAreNotTablesFallBackToTheDefaultsWithAWarning(t *testing.T) {
	const (
		goodCues  = "\n[cues.cpu]\nwarm = 30\nhot = 40\n"
		goodDials = "\n[dials.cpu]\nmin = 0\nmax = 200\n"
	)
	for _, c := range []struct {
		settings, key string
		cpuCue        string // at 85 °C
		cpuDial       int    // at 50 °C
	}{
		{"cues = 5" + goodDials, "cues", "warm", 25},
		{"cues = [1]" + goodDials, "cues", "warm", 25},
		{"[[cues]]\ncpu = {warm = 1, hot = 2}" + goodDials, "cues", "warm", 25},
		{"dials = \"wide\"" + goodCues, "dials", "hot", 40},
		{"[[dials]]\ncpu = {min = 0, max = 200}" + goodCues, "dials", "hot", 40},
	} {
		h := startKioskWithSettings(t, c.settings)
		page := h.openPage()
		page.expect(blankState)
		h.expectConfigWarning(c.key, "not a table")
		h.expectNoConfigWarnings()

		h.send(reportOf(t, map[string]any{"cpu_temp_c": 85, "gpu_temp_c": 87}))
		page.expectCues(map[string]string{"cpu_temp_c": c.cpuCue, "gpu_temp_c": "hot"})
		h.send(withTemps(example(t, "valid"), 50, 55, 35))
		page.expectDashboard(fmt.Sprintf(`{"cpu_dial_pct": %d, "gpu_dial_pct": 50, "liquid_dial_pct": 60}`, c.cpuDial))
	}
}

func TestASettingInTheWrongCaseIsNotThatSetting(t *testing.T) {
	// More than once, because which of two such settings won used to be chance.
	for range 20 {
		h := startKioskWithSettings(t, `
			TOKEN = "wrong-token"
			PORT = 1
			[cues.cpu]
			warm = 30
			hot = 40
			[CUES]
			cpu = 5
			[dials.cpu]
			min = 0
			max = 200
			[Dials]
			cpu = 5
		`)
		page := h.openPage()
		page.expect(blankState)
		h.expectNoConfigWarnings()

		h.send(reportOf(t, map[string]any{"cpu_temp_c": 30}))
		page.expectCues(map[string]string{"cpu_temp_c": "warm"})
		h.send(withTemps(example(t, "valid"), 50, 55, 35))
		page.expectDashboard(`{"cpu_dial_pct": 25}`)
	}
}
