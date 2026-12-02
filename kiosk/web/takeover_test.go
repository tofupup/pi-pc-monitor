package web_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

type alert struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Since  string `json:"since"`
}

var (
	wheaAlert = alert{"Hardware error logged by Windows", "WHEA-Logger event 18: fatal machine check on processor core 3 (cache hierarchy).", "Mon 30 Nov 03:14"}
	testAlert = alert{"Test alert", "", "Mon 30 Nov 13:02"}
)

// takeoverOf is the takeover of alerts, with dismissed more not shown, and the
// values of a Dashboard changed as given. Without values, the PC isn't reporting.
func takeoverOf(t *testing.T, alerts []alert, dismissed int, values fields) string {
	t.Helper()
	state := map[string]any{"screen": "takeover", "alerts": alerts}
	if dismissed > 0 {
		state["dismissed_alerts"] = dismissed
	}
	if values == nil {
		state["pc_not_reporting"] = true
	} else {
		var d map[string]any
		if err := json.Unmarshal([]byte(dashboard(t, values)), &d); err != nil {
			t.Fatal(err)
		}
		state["dashboard"] = d["dashboard"]
	}
	b, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const (
	live          = "CPU 72° GPU 66° Liquid 35° live from the PC"
	notReporting  = "CPU —° GPU —° Liquid —° PC not reporting"
	wheaText      = "Hardware error logged by Windows WHEA-Logger event 18: fatal machine check on processor core 3 (cache hierarchy). since Mon 30 Nov 03:14"
	testAlertText = "Test alert since Mon 30 Nov 13:02"
)

func TestTheTakeoverShowsEachAlertAndTheLiveTemperatures(t *testing.T) {
	s := open(t)

	s.show(takeoverOf(t, []alert{wheaAlert, testAlert}, 0, fields{}))

	s.expectText("⚠ CRITICAL ALERT · 2 " + wheaText + " " + testAlertText + " " + live)
	s.expectNothingOverflows()
}

func TestOneAlertHasNoCount(t *testing.T) {
	s := open(t)

	s.show(takeoverOf(t, []alert{wheaAlert}, 0, fields{}))

	s.expectText("⚠ CRITICAL ALERT " + wheaText + " " + live)
}

func TestTheTakeoverSaysHowManyDismissedAlertsItIsNotShowing(t *testing.T) {
	s := open(t)

	for n, want := range map[int]string{1: "+ 1 dismissed alert not shown", 2: "+ 2 dismissed alerts not shown"} {
		s.show(takeoverOf(t, []alert{testAlert}, n, fields{}))
		s.expectText("⚠ CRITICAL ALERT " + testAlertText + " " + want + " " + live)
	}
	s.show(takeoverOf(t, []alert{testAlert}, 0, fields{}))
	s.expectText("⚠ CRITICAL ALERT " + testAlertText + " " + live)
}

func TestTheTakeoverSaysWhenThePCIsNotReporting(t *testing.T) {
	s := open(t)

	s.show(takeoverOf(t, []alert{testAlert}, 1, nil))
	s.expectText("⚠ CRITICAL ALERT " + testAlertText + " + 1 dismissed alert not shown " + notReporting)
	s.expectNothingOverflows()
	if got := s.eval(colourOf("not-reporting", "backgroundColor")); got != "red" {
		t.Fatalf(`"PC not reporting" is on %s; want red`, got)
	}

	s.show(takeoverOf(t, []alert{testAlert}, 1, fields{}))
	s.expectText("⚠ CRITICAL ALERT " + testAlertText + " + 1 dismissed alert not shown " + live)
}

func TestAnUnreadableTemperatureBesideTheAlertsIsADash(t *testing.T) {
	s := open(t)

	s.show(takeoverOf(t, []alert{testAlert}, 0, fields{"gpu_temp_c": nil}))

	s.expectText("⚠ CRITICAL ALERT " + testAlertText + " CPU 72° GPU —° Liquid 35° live from the PC")
}

func TestAlertsAreShownExactlyAsGiven(t *testing.T) {
	s := open(t)

	s.show(takeoverOf(t, []alert{{"<b>Größe</b> &amp;  two", "<i>Line</i> one\nline two", "<i>Today</i> 03:10"}}, 0, fields{}))

	s.expectText("⚠ CRITICAL ALERT <b>Größe</b> &amp; two <i>Line</i> one line two since <i>Today</i> 03:10 " + live)
	got := s.eval(`document.body.innerText`)
	for _, kept := range []string{"&amp;  two", "<i>Line</i> one\nline two"} {
		if !strings.Contains(got, kept) {
			t.Errorf("visible text: %q; want %q kept", got, kept)
		}
	}
}

func TestAnAlertWithoutASinceHasNoSinceLine(t *testing.T) {
	s := open(t)

	s.show(takeoverOf(t, []alert{{"Test alert", "Detail", ""}, testAlert}, 0, fields{}))

	s.expectText("⚠ CRITICAL ALERT · 2 Test alert Detail " + testAlertText + " " + live)
}

// longest is an alert with the longest title and detail, 60 and 200 characters,
// in wide letters.
var (
	longest     = alert{strings.Repeat("W", 60), strings.Repeat("Wide words ", 18) + "Wi", "Mon 30 Nov 13:02"}
	longestText = fmt.Sprintf("%s %s since Mon 30 Nov 13:02", longest.Title, strings.Join(strings.Fields(longest.Detail), " "))
)

// repeated is n copies of an alert, and of its visible text.
func repeated(n int, a alert, text string) ([]alert, string) {
	alerts, texts := make([]alert, n), make([]string, n)
	for i := range n {
		alerts[i], texts[i] = a, text
	}
	return alerts, strings.Join(texts, " ")
}

func TestTheLongestAlertFitsInFull(t *testing.T) {
	s := open(t)

	s.show(takeoverOf(t, []alert{longest}, 2, fields{"cpu_temp_c": 188, "gpu_temp_c": -18, "liquid_temp_c": 100}))

	s.expectText("⚠ CRITICAL ALERT " + longestText + " + 2 dismissed alerts not shown CPU 188° GPU -18° Liquid 100° live from the PC")
	s.expectFit("title 3, detail 4, since 1")
	s.expectNothingOverflows()
}

func TestAlertsThatFitInFullAreShownInFull(t *testing.T) {
	s := open(t)
	alerts, text := repeated(2, wheaAlert, wheaText)

	s.show(takeoverOf(t, append(alerts, testAlert), 0, fields{}))

	s.expectText("⚠ CRITICAL ALERT · 3 " + text + " " + testAlertText + " " + live)
	s.expectFit("title 1, detail 2, since 1 | title 1, detail 2, since 1 | title 1, since 1")
	s.expectNothingOverflows()
}

func TestDetailsAreClippedToOneLineWhenFullRowsDontFit(t *testing.T) {
	s := open(t)
	alerts, text := repeated(2, longest, longestText)

	s.show(takeoverOf(t, alerts, 2, nil))

	s.expectText("⚠ CRITICAL ALERT · 2 " + text + " + 2 dismissed alerts not shown " + notReporting)
	s.expectFit("title 3, detail 1, since 1 | title 3, detail 1, since 1")
	s.expectNothingOverflows()
}

func TestOnlyTitlesAreShownWhenClippedRowsDontFit(t *testing.T) {
	s := open(t)
	alerts, text := repeated(3, longest, longest.Title)

	s.show(takeoverOf(t, alerts, 2, nil))

	s.expectText("⚠ CRITICAL ALERT · 3 " + text + " + 2 dismissed alerts not shown " + notReporting)
	s.expectFit("title 3 | title 3 | title 3")
	s.expectNothingOverflows()
}

func TestTitlesThatDontFitEndInHowManyMore(t *testing.T) {
	s := open(t)

	for _, c := range []struct {
		alerts, dismissed, shown int
	}{{4, 0, 3}, {4, 2, 2}, {40, 0, 3}} {
		// Each alert's title starts with its number, so it shows which are kept.
		alerts, titles := make([]alert, c.alerts), make([]string, c.shown)
		for i := range alerts {
			alerts[i] = longest
			alerts[i].Title = fmt.Sprintf("%02d%s", i+1, longest.Title[2:])
			if i < c.shown {
				titles[i] = alerts[i].Title
			}
		}
		text := strings.Join(titles, " ")
		more := fmt.Sprintf("+%d more", c.alerts-c.shown)
		s.show(takeoverOf(t, alerts, c.dismissed, fields{}))

		want := fmt.Sprintf("⚠ CRITICAL ALERT · %d %s %s ", c.alerts, text, more)
		if c.dismissed > 0 {
			want += fmt.Sprintf("+ %d dismissed alerts not shown ", c.dismissed)
		}
		s.expectText(want + live)
		fit := strings.Repeat("title 3 | ", c.shown) + more
		s.expectFit(fit)
		s.expectNothingOverflows()
	}
}

func TestEachTitleIsClippedToThreeLinesWhenOnlyTitlesFit(t *testing.T) {
	s := open(t)
	// Longer than any Trigger should write, so no step fits without the clipping.
	huge := alert{strings.TrimSpace(strings.Repeat("Wide words ", 60)), "", ""}

	s.show(takeoverOf(t, []alert{huge, huge, testAlert}, 0, fields{}))

	s.expectText("⚠ CRITICAL ALERT · 3 " + huge.Title + " " + huge.Title + " Test alert " + live)
	s.expectFit("title 3 | title 3 | title 1")
	s.expectNothingOverflows()
}

func TestAlertsThatGrowAfterTheyAreFittedAreCutOffNotDrawnOverTheTakeover(t *testing.T) {
	s := open(t)
	alerts, _ := repeated(6, longest, "")
	s.show(takeoverOf(t, alerts, 2, fields{}))
	s.expectFit("title 3 | title 3 | +4 more")

	// As if text took more room than when it was fitted.
	got := s.eval(`(() => {
		document.head.insertAdjacentHTML("beforeend", "<style>#alerts h3 { font-size: 60px; line-height: 70px; }</style>");
		const list = document.getElementById("alerts");
		if (list.scrollHeight <= list.clientHeight) return "the alerts didn't grow";
		const box = list.getBoundingClientRect();
		return (` + textRects + `)(list).filter(([, r]) => r.bottom > box.bottom + 1).map(([text]) => "drawn below the alerts: " + text).join("\n");
	})()`)
	if got != "" {
		t.Fatal(got)
	}
}

func TestOnlyLinesBetweenAlertsDivideThem(t *testing.T) {
	s := open(t)
	const dividers = `[...document.querySelectorAll("#alerts > li")].filter(li => li.getBoundingClientRect().height)
		.map(li => getComputedStyle(li).borderBottomWidth).join(" ")`

	s.show(takeoverOf(t, []alert{wheaAlert, testAlert}, 0, fields{}))
	s.expectFit("title 1, detail 2, since 1 | title 1, since 1")
	if got := s.eval(dividers); got != "1px 0px" {
		t.Errorf("under the full rows: %s; want 1px 0px", got)
	}

	alerts, _ := repeated(6, longest, "")
	s.show(takeoverOf(t, alerts, 2, fields{}))
	s.expectFit("title 3 | title 3 | +4 more")
	if got := s.eval(dividers); got != "1px 1px 0px" {
		t.Errorf(`under the titles and "+N more": %s; want 1px 1px 0px`, got)
	}
}

func TestAlertsDrawnBeforeTheFontLoadsAreFittedAgainOnceItHas(t *testing.T) {
	for _, c := range []struct {
		name      string
		alerts    []alert
		dismissed int
		fit       string
	}{
		{"1 longest", []alert{longest}, 0, "title 3, detail 4, since 1"},
		{"2 longest", []alert{longest, longest}, 0, "title 3, detail 1, since 1 | title 3, detail 1, since 1"},
		{"3 longest", []alert{longest, longest, longest}, 0, "title 3 | title 3 | title 3"},
		{"4 longest", []alert{longest, longest, longest, longest}, 0, "title 3 | title 3 | title 3 | +1 more"},
		// Fits in full only once the font has loaded: before, the longest title
		// takes a line more.
		{"just fitting", []alert{longest, wheaAlert}, 1, "title 3, detail 4, since 1 | title 1, detail 2, since 1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := openBeforeTheFont(t, takeoverOf(t, c.alerts, c.dismissed, fields{}))

			s.expectFit(c.fit)
			s.expectNothingOverflows()
		})
	}
}

func TestTheTakeoverIsLightInsideARedBorderOnAllFourSides(t *testing.T) {
	s := open(t)

	s.show(takeoverOf(t, []alert{testAlert}, 0, fields{}))

	s.expectText("⚠ CRITICAL ALERT " + testAlertText + " " + live)
	got := s.eval(`(() => {
		const style = getComputedStyle(document.getElementById("takeover"));
		const problems = [];
		for (const side of ["Top", "Right", "Bottom", "Left"]) {
			const width = parseFloat(style["border" + side + "Width"]);
			if (width < 12 || ` + nameColour + `(style["border" + side + "Color"]) !== "red") problems.push(side + " border: " + width + "px " + style["border" + side + "Color"]);
		}
		const [r, g, b] = style.backgroundColor.match(/[\d.]+/g).map(Number);
		if (Math.min(r, g, b) < 220) problems.push("page is " + style.backgroundColor);
		const title = getComputedStyle(document.querySelector("#alerts h3")).color.match(/[\d.]+/g).map(Number);
		if (Math.max(...title) > 60) problems.push("a title is " + title);
		return problems.join(", ");
	})()`)
	if got != "" {
		t.Fatal(got)
	}
}

func TestTheTakeoversTemperaturesHaveTheirCues(t *testing.T) {
	s := open(t)

	s.show(takeoverOf(t, []alert{testAlert}, 0, fields{
		"cpu_temp_c": 86, "gpu_temp_c": 88, "liquid_temp_c": 30,
		"cues": map[string]string{"cpu_temp_c": "warm", "gpu_temp_c": "hot"},
	}))

	s.expectText("⚠ CRITICAL ALERT " + testAlertText + " CPU 86° GPU 88° Liquid 30° live from the PC")
	s.expectColoured("⚠ CRITICAL ALERT rgb(181, 18, 26), 86 amber, 88 red")
}

func TestNothingOnTheTakeoverMoves(t *testing.T) {
	s := open(t)

	alerts, _ := repeated(6, longest, "")
	s.show(takeoverOf(t, alerts, 1, nil))

	s.expectFit("title 3 | title 3 | +4 more")
	got := s.eval(`[...document.querySelectorAll("body, body *")].filter(e => {
		const style = getComputedStyle(e);
		return style.animationName !== "none" || style.transitionDuration.split(",").some(d => parseFloat(d) > 0);
	}).map(e => e.outerHTML).join(" ") + document.getAnimations().length`)
	if got != "0" {
		t.Fatalf("animated: %s", got)
	}
}

func TestTheTakeoverFollowsEveryState(t *testing.T) {
	s := open(t)
	s.show(dashboard(t, nil))
	s.expectText(validText)

	s.show(takeoverOf(t, []alert{wheaAlert, testAlert}, 0, fields{}))
	s.expectText("⚠ CRITICAL ALERT · 2 " + wheaText + " " + testAlertText + " " + live)
	many, _ := repeated(40, longest, "")
	s.show(takeoverOf(t, many, 0, fields{}))
	s.expectFit("title 3 | title 3 | title 3 | +37 more")
	s.show(takeoverOf(t, []alert{longest}, 0, fields{"cpu_temp_c": 70}))
	s.expectText("⚠ CRITICAL ALERT " + longestText + " CPU 70° GPU 66° Liquid 35° live from the PC")
	s.expectFit("title 3, detail 4, since 1")

	s.show(dashboard(t, nil))
	s.expectText(validText)
	s.show(`{"screen": "blank"}`)
	s.expectText("")
}

func TestNothingIsDrawnWhileBlankAfterATakeover(t *testing.T) {
	s := open(t)
	s.show(takeoverOf(t, []alert{testAlert}, 1, nil))
	s.expectText("⚠ CRITICAL ALERT " + testAlertText + " + 1 dismissed alert not shown " + notReporting)

	s.show(`{"screen": "blank"}`)

	s.expectText("")
	if drawn := s.eval(`[...document.querySelectorAll("body *")]
		.filter(e => e.getBoundingClientRect().width).map(e => e.outerHTML).join(" ")`); drawn != "" {
		t.Fatalf("drawn while Blank: %s", drawn)
	}
}

// dismissedSign is a Dashboard with the Dismissed sign for n alerts.
func dismissedSign(t *testing.T, n int, change fields) string {
	t.Helper()
	return strings.Replace(dashboard(t, change), "{", fmt.Sprintf(`{"dismissed_alerts": %d, `, n), 1)
}

func TestTheDashboardStartsItsFooterWithTheDismissedSign(t *testing.T) {
	s := open(t)

	for _, c := range []struct {
		n    int
		want string
	}{{1, "⚠ 1 dismissed alert"}, {2, "⚠ 2 dismissed alerts"}} {
		s.show(dismissedSign(t, c.n, nil))
		s.expectText(validDials + c.want + " " + validExtras + validDrives)
		s.expectColoured(c.want + " amber")
	}
	s.expectNothingOverflows()
	if got := s.eval(`(() => {
		const sign = document.getElementById("dismissed").getBoundingClientRect();
		const footer = document.querySelector("footer div").getBoundingClientRect();
		const ram = document.querySelector("footer div span:nth-child(2)").getBoundingClientRect();
		return Math.abs(sign.top - footer.top) < 1 && sign.left - footer.left < 1 && sign.right < ram.left ? "" : JSON.stringify([sign, footer, ram]);
	})()`); got != "" {
		t.Fatalf("the sign isn't first on the footer's first line: %s", got)
	}

	s.show(dashboard(t, nil))
	s.expectText(validText)
}

func TestTheDismissedSignFitsWithTheWidestValues(t *testing.T) {
	s := open(t)

	s.show(dismissedSign(t, 88, fields{"ram_used_gb": 1888, "ram_temp_c": 188, "vrm_temp_c": 188, "gpu_hotspot_temp_c": 188, "gpu_fan_rpm": 18888}))

	s.expectText(validDials + "⚠ 88 dismissed alerts RAM 1888 GB · 188 °C VRM 188 °C GPU hot spot 188 °C GPU fan 18888 RPM " +
		"Case fans rear 1090 · top 1050 · bottom 1140 RPM " + validDrives)
	s.expectNothingOverflows()
}

func TestTheTakeoverUsesOnlyThePagesOwnFont(t *testing.T) {
	s := open(t)

	s.show(takeoverOf(t, []alert{wheaAlert, testAlert}, 1, nil))

	s.expectText("⚠ CRITICAL ALERT · 2 " + wheaText + " " + testAlertText + " + 1 dismissed alert not shown " + notReporting)
	s.expectNothingOverflows() // waits for the font
	if got := s.installedFonts(); len(got) > 0 {
		t.Fatalf("text is drawn with fonts the page doesn't ship: %q", got)
	}
}

// expectFit waits until the alerts are drawn as want: for each alert shown, the
// lines its title, detail and since take ("title 2, detail 1, since 1"),
// separated by " | ", then any "+N more".
func (s *openPage) expectFit(want string) {
	s.t.Helper()
	fit := `(async () => {
		document.body.offsetWidth; // starts the font loading, if it hasn't
		await document.fonts.ready;
		const lines = e => new Set((` + textRects + `)(e).map(([, r]) => Math.round(r.top))).size;
		return [...document.querySelectorAll("#alerts > li")].filter(li => li.getBoundingClientRect().height).map(li =>
			li.classList.contains("more") ? li.innerText.trim() :
				[["title", "h3"], ["detail", ".detail"], ["since", ".since"]]
					.map(([name, sel]) => [name, li.querySelector(sel)])
					.filter(([, e]) => e && lines(e))
					.map(([name, e]) => name + " " + lines(e)).join(", ")
		).join(" | ");
	})()`
	quoted, err := json.Marshal(want)
	if err != nil {
		s.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	err = chromedp.Do(ctx, chromedp.Poll[chromedp.Void](fit+".then(got => got === "+string(quoted)+")", chromedp.WithPollingInterval(50*time.Millisecond)))
	if err != nil {
		s.t.Fatalf("alerts drawn as %q; want %q (%v)", s.eval(fit), want, err)
	}
}

// nameColour is a JS function: "red" for a strong red, else the colour.
const nameColour = `(colour => {
	const [r, g, b] = colour.match(/[\d.]+/g).map(Number);
	return r > 180 && g < 80 && b < 80 ? "red" : colour;
})`

// colourOf is a JS expression: the named colour of a property of an element.
func colourOf(id, property string) string {
	return fmt.Sprintf(`%s(getComputedStyle(document.getElementById(%q)).%s)`, nameColour, id, property)
}
