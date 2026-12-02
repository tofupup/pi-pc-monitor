package web_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/css"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/chromedp"

	"github.com/tofupup/pi-pc-monitor/internal/chromium"
	"github.com/tofupup/pi-pc-monitor/kiosk/web"
)

// browserTimeout bounds each page test. Passing tests never reach it.
const browserTimeout = 60 * time.Second

// openPage is the real page, open in headless Chromium at the Screen's size and
// fed canned page states in place of the Kiosk's service.
type openPage struct {
	t      *testing.T
	ctx    context.Context
	states chan string
}

func TestMain(m *testing.M) {
	chromium.UseSharedTemp()
	code := m.Run()
	closeBrowser()
	os.Exit(code)
}

// browser is the one all the pages are opened in, each in a context of its own.
// Starting several at once sometimes crashes a snap's Chromium.
var (
	closeBrowser = func() {}
	browserTab   = sync.OnceValue(func() context.Context {
		ctx, cancel := chromium.New(context.Background())
		closeBrowser = cancel
		chromedp.Do(ctx) // starts it; a failure comes back when a page is opened
		return ctx
	})
)

// open opens the page alongside other tests' pages, as most of the time goes on
// waiting for them.
func open(t *testing.T) *openPage {
	t.Helper()
	t.Parallel()
	ctx, cancel := chromedp.NewContext(browserTab(), chromedp.WithNewBrowserContext())
	t.Cleanup(cancel)
	return openIn(t, ctx, "")
}

// openBeforeTheFont opens the page as open does, but draws state on it first,
// while the page is still waiting for its font, as it may on the Pi.
func openBeforeTheFont(t *testing.T, state string) *openPage {
	t.Helper()
	t.Parallel()
	ctx, cancel := chromedp.NewContext(browserTab(), chromedp.WithNewBrowserContext())
	t.Cleanup(cancel)
	return openIn(t, ctx, state)
}

// openIn opens the page in a browser. With a first state, the page is sent it
// as soon as it asks for states, and its font only half a second later.
func openIn(t *testing.T, ctx context.Context, first string) *openPage {
	t.Helper()
	s := &openPage{t: t, states: make(chan string)}

	fontHeld := make(chan struct{})
	if first == "" {
		close(fontHeld)
	}
	files := http.FileServerFS(web.Files)
	mux := http.NewServeMux()
	mux.Handle("GET /", files)
	mux.HandleFunc("GET /fonts/", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-fontHeld:
			files.ServeHTTP(w, r)
		case <-r.Context().Done():
		}
	})
	var once sync.Once
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		if first != "" {
			once.Do(func() {
				fmt.Fprintf(w, "data: %s\n\n", first)
				w.(http.Flusher).Flush()
				time.AfterFunc(500*time.Millisecond, func() { close(fontHeld) })
			})
		}
		for {
			select {
			case state := <-s.states:
				fmt.Fprintf(w, "data: %s\n\n", state)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(func() {
		server.CloseClientConnections()
		server.Close()
	})

	ctx, cancel := context.WithTimeout(ctx, browserTimeout)
	t.Cleanup(cancel)
	s.ctx = ctx

	err := chromedp.Do(ctx,
		chromedp.EmulateViewport(1024, 600),
		chromedp.Navigate(server.URL),
	)
	if err != nil {
		t.Fatalf("opening the page in headless Chromium (is Chromium or Chrome on the PATH?): %v", err)
	}
	return s
}

// show pushes one canned state, as the service would.
func (s *openPage) show(state string) {
	s.t.Helper()
	select {
	case s.states <- state:
	case <-s.ctx.Done():
		s.t.Fatal("the page never opened its event stream")
	}
}

// expectText waits until exactly want is visible, ignoring how it's spaced.
func (s *openPage) expectText(want string) {
	s.t.Helper()
	const visible = `document.body.innerText.split(/\s+/).filter(Boolean).join(" ")`
	// Quoted into the expression: chromedp 0.24 never matched an empty string
	// passed with WithPollingArgs.
	quoted, err := json.Marshal(want)
	if err != nil {
		s.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	err = chromedp.Do(ctx, chromedp.Poll[chromedp.Void](visible+" === "+string(quoted)))
	if err != nil {
		s.t.Fatalf("visible text: %q; want %q (%v)", s.eval(visible), want, err)
	}
}

// textRects is a JS function: each line of each text inside an element, with
// where it's drawn. Only what elements don't clip away is drawn.
const textRects = `root => {
	const out = [], walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
	while (walk.nextNode()) {
		if (!walk.currentNode.data.trim()) continue;
		const clips = [];
		for (let e = walk.currentNode.parentElement; e; e = e.parentElement) {
			if (getComputedStyle(e).overflow !== "visible") clips.push(e.getBoundingClientRect());
		}
		const range = document.createRange();
		range.selectNodeContents(walk.currentNode);
		for (const r of range.getClientRects()) {
			const left = Math.max(r.left, ...clips.map(c => c.left)), right = Math.min(r.right, ...clips.map(c => c.right));
			const top = Math.max(r.top, ...clips.map(c => c.top)), bottom = Math.min(r.bottom, ...clips.map(c => c.bottom));
			if (right - left > 1 && bottom - top > 1) out.push([walk.currentNode.data, new DOMRect(left, top, right - left, bottom - top)]);
		}
	}
	return out;
}`

// expectNothingOverflows checks that everything is on the Screen, inside its own
// box, and clear of all other text. Text clipped to some lines on purpose, with
// line-clamp, is inside its box.
func (s *openPage) expectNothingOverflows() {
	s.t.Helper()
	got := s.eval(`(async () => {
		document.body.offsetWidth; // starts the font loading, if it hasn't
		await document.fonts.ready;
		const problems = [];
		for (const e of document.querySelectorAll("body, body *")) {
			const r = e.getBoundingClientRect();
			if (!r.width) continue;
			if (r.left < 0 || r.top < 0 || r.right > 1024 || r.bottom > 600) problems.push("off the Screen: " + e.tagName + " " + e.textContent.trim().replace(/\s+/g, " "));
			if (e instanceof SVGElement || getComputedStyle(e).display === "inline" || getComputedStyle(e).webkitLineClamp !== "none") continue;
			if (e.scrollWidth > e.clientWidth + 1 || e.scrollHeight > e.clientHeight + 1) problems.push("bigger than its box: " + e.tagName + " " + e.textContent.trim().replace(/\s+/g, " "));
		}
		const texts = (` + textRects + `)(document.body);
		texts.forEach(([a, p], i) => texts.slice(i + 1).forEach(([b, q]) => {
			const across = Math.min(p.right, q.right) - Math.max(p.left, q.left);
			const down = Math.min(p.bottom, q.bottom) - Math.max(p.top, q.top);
			// Line boxes have empty space above and below the letters.
			if (a !== b && across > 1 && down > 0.25 * Math.min(p.height, q.height)) problems.push("overlapping: " + a + " and " + b);
		}));
		return problems.join("\n");
	})()`)
	if got != "" {
		s.t.Fatalf("at 1024x600:\n%s", got)
	}
}

func (s *openPage) eval(js string) string {
	s.t.Helper()
	out, err := chromedp.Run(s.ctx, chromedp.Evaluate[string](js, chromedp.EvalAwaitPromise))
	if err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *openPage) evalFloat(js string) float64 {
	s.t.Helper()
	out, err := chromedp.Run(s.ctx, chromedp.Evaluate[float64](js))
	if err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *openPage) dialHeight() float64 {
	s.t.Helper()
	return s.evalFloat(`document.querySelector("svg path").getBoundingClientRect().height`)
}

// footerLines counts the lines of text below the dials.
func (s *openPage) footerLines() int {
	s.t.Helper()
	return int(s.evalFloat(`new Set((` + textRects + `)(document.querySelector("footer")).map(([, r]) => Math.round(r.top))).size`))
}

// expectArcs checks how much of each dial's arc is filled, in percent.
func (s *openPage) expectArcs(want string) {
	s.t.Helper()
	// Walks each filled arc for the points its dash covers, if it stands out from
	// its track at all. A round end reaches a little further than the value, so
	// this is good to 3 %.
	const filled = `[...document.querySelectorAll("svg")].map(svg => {
		const arc = svg.querySelector(".fill");
		const paint = getComputedStyle(arc);
		if (paint.visibility === "hidden") return "none";
		if (paint.stroke === "none" || paint.opacity !== "1" || paint.strokeOpacity !== "1"
			|| paint.stroke === getComputedStyle(svg.querySelector(".track")).stroke) return "unseen";
		let painted = 0;
		for (let i = 0; i <= 100; i++) {
			if (arc.isPointInStroke(arc.getPointAtLength(arc.getTotalLength() * i / 100))) painted = i;
		}
		return painted;
	})`
	wants := strings.Fields(want)
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	quoted, err := json.Marshal(wants)
	if err != nil {
		s.t.Fatal(err)
	}
	err = chromedp.Do(ctx, chromedp.Poll[chromedp.Void](fmt.Sprintf(
		`(%s).every((got, i, all) => all.length === 3 && (got === "none" || %[2]s[i] === "none" ? got === %[2]s[i] : Math.abs(got - %[2]s[i]) <= 3))`,
		filled, quoted)))
	if err != nil {
		s.t.Fatalf("arcs are filled to %s %%; want %s (%v)", s.eval(filled+`.join(" ")`), want, err)
	}
}

// installedFonts are the fonts any visible text takes from this machine rather
// than from the page.
func (s *openPage) installedFonts() []string {
	s.t.Helper()
	var out []string
	err := chromedp.Do(s.ctx, chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		if _, err := cdp.Call(ctx, t, dom.Enable, dom.EnableParams{}); err != nil {
			return err
		}
		if _, err := cdp.Call(ctx, t, css.Enable, cdp.Empty{}); err != nil {
			return err
		}
		doc, err := cdp.Call(ctx, t, dom.GetDocument, dom.GetDocumentParams{})
		if err != nil {
			return err
		}
		all, err := cdp.Call(ctx, t, dom.QuerySelectorAll, dom.QuerySelectorAllParams{NodeID: doc.Root.NodeID, Selector: "body *"})
		if err != nil {
			return err
		}
		used := 0
		for _, id := range all.NodeIDs {
			res, err := cdp.Call(ctx, t, css.GetPlatformFontsForNode, css.GetPlatformFontsForNodeParams{NodeID: id})
			if err != nil {
				return err
			}
			for _, f := range res.Fonts {
				used++
				if !f.IsCustomFont {
					out = append(out, f.FamilyName)
				}
			}
		}
		if used == 0 {
			return errors.New("found no fonts at all")
		}
		return nil
	}))
	if err != nil {
		s.t.Fatal(err)
	}
	return out
}

// fields are a Dashboard's values as the service pushes them.
type fields map[string]any

type drive struct {
	Label string `json:"label"`
	TempC any    `json:"temp_c"`
}

// dashboard is a Dashboard with every Stat readable, then changed as given.
func dashboard(t *testing.T, change fields) string {
	t.Helper()
	d := fields{
		"cpu_temp_c": 72, "cpu_load_pct": 41, "cpu_power_w": 86,
		"gpu_temp_c": 66, "gpu_hotspot_temp_c": 78, "gpu_load_pct": 97, "gpu_power_w": 413, "gpu_fan_rpm": 1460,
		"liquid_temp_c": 35, "pump_rpm": 2688, "radiator_fan_rpm": 970,
		"case_fan_rear_rpm": 1090, "case_fan_top_rpm": 1050, "case_fan_bottom_rpm": 1140,
		"ram_used_gb": 23, "ram_temp_c": 45, "vrm_temp_c": 59,
		"drives":       []drive{{"C: Smsng 9100", 48}, {"D: Smsng 980", 40}, {"E: TEAM", 36}},
		"cpu_dial_pct": 69, "gpu_dial_pct": 66, "liquid_dial_pct": 60,
	}
	maps.Copy(d, change)
	b, err := json.Marshal(map[string]any{"screen": "dashboard", "dashboard": d})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// allNull is every Stat unreadable.
func allNull() fields {
	d := fields{"drives": []drive{{"C: Smsng 9100", nil}}}
	for _, f := range strings.Fields(`cpu_temp_c cpu_load_pct cpu_power_w
		gpu_temp_c gpu_hotspot_temp_c gpu_load_pct gpu_power_w gpu_fan_rpm
		liquid_temp_c pump_rpm radiator_fan_rpm
		case_fan_rear_rpm case_fan_top_rpm case_fan_bottom_rpm
		ram_used_gb ram_temp_c vrm_temp_c
		cpu_dial_pct gpu_dial_pct liquid_dial_pct`) {
		d[f] = nil
	}
	return d
}

const (
	validDials  = "CPU 72 °C 41 % · 86 W GPU 66 °C 97 % · 413 W Liquid 35 °C pump 2688 · rad 970 RPM "
	validExtras = "RAM 23 GB · 45 °C VRM 59 °C GPU hot spot 78 °C GPU fan 1460 RPM Case fans rear 1090 · top 1050 · bottom 1140 RPM "
	validDrives = "Drives C: Smsng 9100 48 °C D: Smsng 980 40 °C E: TEAM 36 °C"
	dashes      = "CPU — °C — % · — W GPU — °C — % · — W Liquid — °C pump — · rad — RPM " +
		"RAM — GB · — °C VRM — °C GPU hot spot — °C GPU fan — RPM Case fans rear — · top — · bottom — RPM "
	validText = validDials + validExtras + validDrives
)

func TestDashboardShowsEveryStat(t *testing.T) {
	s := open(t)

	s.show(dashboard(t, nil))

	s.expectText(validText)
	s.expectNothingOverflows()
}

func TestDashboardFollowsEveryState(t *testing.T) {
	s := open(t)

	for _, cpu := range []int{70, 71, 69} {
		s.show(dashboard(t, fields{"cpu_temp_c": cpu}))
		s.expectText(strings.Replace(validText, "CPU 72", fmt.Sprint("CPU ", cpu), 1))
	}
}

func TestUnreadableStatsShowADash(t *testing.T) {
	s := open(t)

	s.show(dashboard(t, allNull()))

	s.expectText(dashes + "Drives C: Smsng 9100 — °C")
	s.expectNothingOverflows()
}

func TestMissingStatsShowADash(t *testing.T) {
	s := open(t)

	s.show(`{"screen": "dashboard", "dashboard": {"drives": []}}`)

	s.expectText(dashes + "Drives —")
	s.expectNothingOverflows()
}

func TestAZeroIsShownAsANumber(t *testing.T) {
	s := open(t)

	s.show(dashboard(t, fields{"gpu_fan_rpm": 0}))

	s.expectText(strings.Replace(validText, "GPU fan 1460", "GPU fan 0", 1))
}

func TestDriveLabelsAreShownAsGiven(t *testing.T) {
	s := open(t)

	s.show(dashboard(t, fields{"drives": []drive{{"C: <b>&amp;", 48}, {"Two  spaces…", 40}}}))

	s.expectText(validDials + validExtras + "Drives C: <b>&amp; 48 °C Two spaces… 40 °C")
	// expectText ignores spacing, and the label's own must survive.
	if got := s.eval(`document.body.innerText`); !strings.Contains(got, "Two  spaces…") {
		t.Fatalf("visible text: %q; want the label's two spaces kept", got)
	}
}

func TestDrivesFollowEveryState(t *testing.T) {
	s := open(t)
	s.show(dashboard(t, nil))
	s.expectText(validText)

	s.show(dashboard(t, fields{"drives": []drive{{"F:", 33}}}))

	s.expectText(validDials + validExtras + "Drives F: 33 °C")
}

func TestDrivesHaveALineOfTheirOwn(t *testing.T) {
	s := open(t)

	// Short enough to fit beside the case fans.
	s.show(dashboard(t, fields{"drives": []drive{{"C:", 48}}}))

	s.expectText(validDials + validExtras + "Drives C: 48 °C")
	if lines := s.footerLines(); lines != 3 {
		t.Fatalf("the footer has %d lines; want 3", lines)
	}
}

func TestManyDrivesWrapAndTheDialsGiveUpTheHeight(t *testing.T) {
	s := open(t)
	s.show(dashboard(t, nil))
	s.expectText(validText)
	s.expectNothingOverflows()
	before := s.dialHeight()

	for _, n := range []int{10, 30} {
		var drives []drive
		want := "Drives"
		for i := range n {
			// The widest labels the Reporter can send: a letter and 12 characters.
			d := drive{string(rune('A'+i%26)) + ": WWWWWWWWWWW…", 100 + i}
			drives = append(drives, d)
			want += fmt.Sprintf(" %s %d °C", d.Label, d.TempC)
		}
		s.show(dashboard(t, fields{"drives": drives}))

		s.expectText(validDials + validExtras + want)
		s.expectNothingOverflows()
		if lines := s.footerLines(); lines <= 3 {
			t.Fatalf("%d Drives: the footer has %d lines; want them to wrap", n, lines)
		}
	}
	if got := s.eval(`(() => {
		const [label, ...rest] = [...document.querySelector("#drives").parentElement.querySelectorAll("span")];
		const boxes = rest.filter(e => e.id !== "drives").map(e => e.getBoundingClientRect());
		const firsts = boxes.filter((b, i) => !i || b.top > boxes[i - 1].top).map(b => Math.round(b.left));
		return firsts[0] > label.getBoundingClientRect().right && new Set(firsts).size === 1 ? "" : firsts.join(" ");
	})()`); got != "" {
		t.Fatalf("lines of Drives start at %s; want all of them level, right of their label", got)
	}
	// The few spare pixels go first, so it takes 30 Drives to be sure.
	if after := s.dialHeight(); after >= before || after < 100 {
		t.Fatalf("the dials went from %.0f to %.0f px high; want them smaller but still readable", before, after)
	}
}

func TestALabelWiderThanTheScreenWraps(t *testing.T) {
	s := open(t)
	label := strings.Repeat("W", 120)

	s.show(dashboard(t, fields{"drives": []drive{{label, 48}}}))

	s.expectText(validDials + validExtras + "Drives " + label + " 48 °C")
	s.expectNothingOverflows()
}

func TestWideValuesFit(t *testing.T) {
	s := open(t)
	s.show(dashboard(t, fields{
		"cpu_temp_c": 188, "cpu_load_pct": 100, "cpu_power_w": 1888,
		"gpu_temp_c": -18, "gpu_hotspot_temp_c": 188, "gpu_load_pct": 100, "gpu_power_w": 1888, "gpu_fan_rpm": 18888,
		"liquid_temp_c": 100, "pump_rpm": 18888, "radiator_fan_rpm": 18888,
		"case_fan_rear_rpm": 18888, "case_fan_top_rpm": 18888, "case_fan_bottom_rpm": 18888,
		"ram_used_gb": 1888, "ram_temp_c": 188, "vrm_temp_c": 188,
	}))

	s.expectText("CPU 188 °C 100 % · 1888 W GPU -18 °C 100 % · 1888 W Liquid 100 °C pump 18888 · rad 18888 RPM " +
		"RAM 1888 GB · 188 °C VRM 188 °C GPU hot spot 188 °C GPU fan 18888 RPM " +
		"Case fans rear 18888 · top 18888 · bottom 18888 RPM " + validDrives)
	s.expectNothingOverflows()
}

func TestTemperaturesAreTheBiggestThingOnTheDashboard(t *testing.T) {
	s := open(t)

	s.show(dashboard(t, nil))

	s.expectText(validText)
	// 116 px in the prototype, to be readable through the case window.
	got := s.eval(`(() => {
		const size = e => parseFloat(getComputedStyle(e).fontSize) * (e.getScreenCTM?.().a ?? 1);
		const all = [...document.querySelectorAll("body *")].filter(e => e.textContent.trim() && e.getClientRects().length);
		const temps = all.filter(e => !e.children.length && ["72", "66", "35"].includes(e.textContent));
		const smallest = Math.min(...temps.map(size));
		const rivals = all.filter(e => !temps.includes(e) && !(e instanceof SVGSVGElement) && size(e) >= smallest);
		return temps.length !== 3 ? "found " + temps.length + " temperatures"
			: smallest < 116 ? "a temperature is only " + smallest + " px"
			: rivals.map(e => e.textContent.trim() + " is as big").join(", ");
	})()`)
	if got != "" {
		t.Fatal(got)
	}
}

func TestDialsAre270DegreesOpenAtTheBottom(t *testing.T) {
	s := open(t)

	s.show(dashboard(t, nil))

	s.expectText(validText)
	// An arc's length over its whole circle's is 270/360, and both its ends are
	// level, below its middle.
	got := s.eval(`(() => {
		const arcs = [...document.querySelectorAll("svg path")];
		if (arcs.length !== 6) return "found " + arcs.length + " arcs";
		return arcs.map(arc => {
			const box = arc.getBBox(), length = arc.getTotalLength();
			const start = arc.getPointAtLength(0), end = arc.getPointAtLength(length);
			const share = length / (Math.PI * box.width);
			const open = Math.abs(start.y - end.y) < 1 && start.x < end.x && start.y > box.y + box.height / 2;
			return Math.abs(share - 0.75) < 0.005 && open ? "" : "an arc is " + share + " of a circle, open at the bottom: " + open;
		}).filter(Boolean).join(", ");
	})()`)
	if got != "" {
		t.Fatal(got)
	}
}

func TestArcsFillByTheGivenShare(t *testing.T) {
	s := open(t)

	s.show(dashboard(t, fields{"cpu_dial_pct": 0, "gpu_dial_pct": 40, "liquid_dial_pct": 100}))
	s.expectText(validText)
	s.expectArcs("0 40 100")

	s.show(dashboard(t, fields{"cpu_dial_pct": 70, "gpu_dial_pct": 10, "liquid_dial_pct": 50}))
	s.expectArcs("70 10 50")
}

func TestAnUnreadableTemperatureHasAnEmptyArc(t *testing.T) {
	s := open(t)
	s.show(dashboard(t, nil))
	s.expectText(validText)

	s.show(dashboard(t, fields{"gpu_temp_c": nil, "gpu_dial_pct": nil}))

	s.expectText(strings.Replace(validText, "GPU 66", "GPU —", 1))
	s.expectArcs("69 none 60")
}

func TestThePageUsesOnlyItsOwnFont(t *testing.T) {
	s := open(t)

	s.show(dashboard(t, fields{"drives": []drive{{"C: Größe Žš…", nil}}}))

	s.expectText(validDials + validExtras + "Drives C: Größe Žš… — °C")
	s.expectNothingOverflows() // waits for the font
	if got := s.installedFonts(); len(got) > 0 {
		t.Fatalf("text is drawn with fonts the page doesn't ship: %q", got)
	}
}

func TestNothingIsShownWhileBlank(t *testing.T) {
	s := open(t)
	s.show(dashboard(t, nil))
	s.expectText(validText)

	s.show(`{"screen": "blank"}`)

	s.expectText("")
	if bg := s.eval(`getComputedStyle(document.body).backgroundColor`); bg != "rgb(0, 0, 0)" {
		t.Fatalf("background while Blank is %s; want black", bg)
	}
}

// aged is a Dashboard with no Report since, for age seconds.
func aged(t *testing.T, age int, change fields) string {
	t.Helper()
	return strings.Replace(dashboard(t, change), "{", fmt.Sprintf(`{"no_report_s": %d, `, age), 1)
}

func TestTheReportsAgeShowsInABadgeAtTheTopRight(t *testing.T) {
	s := open(t)

	for _, age := range []int{3, 4, 9} {
		s.show(aged(t, age, nil))
		s.expectText(validText + fmt.Sprintf(" No Report for %d s", age))
	}
	s.expectNothingOverflows()
	if at := s.eval(`(() => {
		const r = document.getElementById("badge").getBoundingClientRect();
		return r.left > 512 && r.right > 974 && r.bottom < 100 ? "top right" : JSON.stringify(r);
	})()`); at != "top right" {
		t.Fatalf("badge is at %s; want the top right", at)
	}

	s.show(dashboard(t, nil))
	s.expectText(validText)
}

func TestTheBadgeCoversNothing(t *testing.T) {
	s := open(t)
	// The dials move and shrink as the Drives take more lines.
	for count := range 13 {
		drives := make([]drive, count)
		for i := range drives {
			drives[i] = drive{"C: Smsng 9100", 48}
		}
		text := "—"
		if count > 0 {
			text = strings.TrimSpace(strings.Repeat("C: Smsng 9100 48 °C ", count))
		}
		s.show(aged(t, 9, fields{"drives": drives}))
		s.expectText(validDials + validExtras + "Drives " + text + " No Report for 9 s")
		if got := s.eval(`(async () => {
			await document.fonts.ready;
			const badge = document.getElementById("badge"), b = badge.getBoundingClientRect();
			const boxes = (` + textRects + `)(document.body).filter(([text]) => text !== badge.textContent);
			for (const arc of document.querySelectorAll("path")) {
				const m = arc.getScreenCTM(), half = parseFloat(getComputedStyle(arc).strokeWidth) * m.a / 2;
				for (let i = 0; i <= 200; i++) {
					const p = arc.getPointAtLength(arc.getTotalLength() * i / 200).matrixTransform(m);
					boxes.push(["an arc", new DOMRect(p.x - half, p.y - half, 2 * half, 2 * half)]);
				}
			}
			const under = boxes.filter(([, r]) => r.left < b.right && b.left < r.right && r.top < b.bottom && b.top < r.bottom);
			return [...new Set(under.map(([what]) => what))].join(", ");
		})()`); got != "" {
			t.Errorf("with %d Drives the badge covers %s", count, got)
		}
	}
}

func TestNothingIsDrawnWhileBlankAfterABadge(t *testing.T) {
	s := open(t)
	s.show(aged(t, 9, nil))
	s.expectText(validText + " No Report for 9 s")

	s.show(`{"screen": "blank"}`)

	s.expectText("")
	if drawn := s.eval(`[...document.querySelectorAll("body *")]
		.filter(e => e.getBoundingClientRect().width).map(e => e.outerHTML).join(" ")`); drawn != "" {
		t.Fatalf("drawn while Blank: %s", drawn)
	}
}

func TestPageIsSizedForTheScreen(t *testing.T) {
	s := open(t)

	got := s.eval(`document.body.offsetWidth + "x" + document.body.offsetHeight`)
	if got != "1024x600" {
		t.Fatalf("page is %s; want 1024x600", got)
	}
}

func TestTheBrowsersProfileIsRemoved(t *testing.T) {
	var profile string
	t.Run("open", func(t *testing.T) {
		ctx, cancel := chromium.New(t.Context())
		t.Cleanup(cancel)
		s := openIn(t, ctx, "")
		err := chromedp.Do(s.ctx, chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
			line, err := cdp.Call(ctx, tab, browser.GetBrowserCommandLine, cdp.Empty{})
			if err != nil {
				return err
			}
			for _, arg := range line.Arguments {
				if dir, found := strings.CutPrefix(arg, "--user-data-dir="); found {
					profile = dir
				}
			}
			return nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		// Empty if the browser's own view of the path is somewhere else.
		if files, err := os.ReadDir(profile); err != nil || len(files) == 0 {
			t.Errorf("the browser's profile %q can't be seen here to remove: %d files, %v", profile, len(files), err)
		}
	})
	if _, err := os.Stat(profile); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the browser's profile %q is still there: %v", profile, err)
	}
}
