package web_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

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

func open(t *testing.T) *openPage {
	t.Helper()
	s := &openPage{t: t, states: make(chan string)}

	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(web.Files))
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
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

	ctx, cancel := context.WithTimeout(context.Background(), browserTimeout)
	t.Cleanup(cancel)
	// Only this repo's own page is loaded, and the sandbox is unavailable in
	// many containers and CI runners.
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.NoSandbox)
	ctx, cancelAlloc := chromedp.NewExecAllocator(ctx, opts...)
	t.Cleanup(cancelAlloc)
	ctx, cancelTab := chromedp.NewContext(ctx)
	t.Cleanup(cancelTab)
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

func (s *openPage) expectNothingOverflows() {
	s.t.Helper()
	got := s.eval(`[...document.querySelectorAll("body, body *")]
		.filter(e => {
			const r = e.getBoundingClientRect();
			return r.width && (r.left < 0 || r.top < 0 || r.right > 1024 || r.bottom > 600
				|| e.scrollWidth > e.clientWidth + 1 && getComputedStyle(e).display !== "inline");
		})
		.map(e => e.tagName + "." + e.className).join(" ")`)
	if got != "" {
		s.t.Fatalf("outside 1024x600 or wider than their box: %s", got)
	}
}

func (s *openPage) eval(js string) string {
	s.t.Helper()
	out, err := chromedp.Run(s.ctx, chromedp.Evaluate[string](js))
	if err != nil {
		s.t.Fatal(err)
	}
	return out
}

func dashboard(cpu, gpu, liquid string) string {
	return fmt.Sprintf(`{"screen": "dashboard", "dashboard": {"cpu_temp_c": %s, "gpu_temp_c": %s, "liquid_temp_c": %s}}`, cpu, gpu, liquid)
}

func TestDashboardShowsTheTemperatures(t *testing.T) {
	s := open(t)

	s.show(dashboard("72", "66", "35"))

	s.expectText("CPU 72 °C GPU 66 °C Liquid 35 °C")
	s.expectNothingOverflows()
}

func TestDashboardFollowsEveryState(t *testing.T) {
	s := open(t)

	for _, cpu := range []string{"70", "71", "69"} {
		s.show(dashboard(cpu, "66", "35"))
		s.expectText("CPU " + cpu + " °C GPU 66 °C Liquid 35 °C")
	}
}

func TestUnreadableTemperaturesShowADash(t *testing.T) {
	s := open(t)

	s.show(dashboard("null", "66", "null"))

	s.expectText("CPU — °C GPU 66 °C Liquid — °C")
}

func TestWideTemperaturesFit(t *testing.T) {
	s := open(t)

	s.show(dashboard("188", "-18", "100"))

	s.expectText("CPU 188 °C GPU -18 °C Liquid 100 °C")
	s.expectNothingOverflows()
}

func TestNothingIsShownWhileBlank(t *testing.T) {
	s := open(t)
	s.show(dashboard("72", "66", "35"))
	s.expectText("CPU 72 °C GPU 66 °C Liquid 35 °C")

	s.show(`{"screen": "blank"}`)

	s.expectText("")
	if bg := s.eval(`getComputedStyle(document.body).backgroundColor`); bg != "rgb(0, 0, 0)" {
		t.Fatalf("background while Blank is %s; want black", bg)
	}
}

func TestPageIsSizedForTheScreen(t *testing.T) {
	s := open(t)

	got := s.eval(`document.body.offsetWidth + "x" + document.body.offsetHeight`)
	if got != "1024x600" {
		t.Fatalf("page is %s; want 1024x600", got)
	}
}
