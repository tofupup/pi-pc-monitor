package web_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// coloured is a JS expression: every text, filled arc and track that's drawn in
// amber or red, from the top. Anything else that isn't grey or a dial's usual blue is
// given by its colour.
const coloured = `(() => {
	const name = colour => {
		const [r, g, b] = colour.match(/[\d.]+/g).map(Number);
		const max = Math.max(r, g, b), min = Math.min(r, g, b);
		if (max - min < 0.3 * max) return "";
		if (max === b) return "blue";
		const hue = max === r ? 60 * (g - b) / (max - min) : 120;
		return max < 200 ? colour : hue >= 30 && hue <= 50 ? "amber" : hue >= -15 && hue <= 15 ? "red" : colour;
	};
	const out = [], walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
	while (walk.nextNode()) {
		const e = walk.currentNode.parentElement, text = walk.currentNode.data.trim();
		if (!text || !e.getClientRects().length) continue;
		const style = getComputedStyle(e);
		out.push([text, name(e instanceof SVGElement ? style.fill : style.color)]);
	}
	document.querySelectorAll(".fill").forEach((arc, i) => {
		const style = getComputedStyle(arc);
		if (style.visibility === "hidden") return;
		const colour = name(style.stroke);
		out.push([["CPU", "GPU", "Liquid"][i] + " arc", colour === "blue" ? "" : colour]);
	});
	document.querySelectorAll(".track").forEach((track, i) => {
		out.push([["CPU", "GPU", "Liquid"][i] + " track", name(getComputedStyle(track).stroke)]);
	});
	return out.filter(([, colour]) => colour).map(([what, colour]) => what + " " + colour).join(", ");
})()`

// expectColoured waits until exactly want is drawn in a cue's colour.
func (s *openPage) expectColoured(want string) {
	s.t.Helper()
	quoted, err := json.Marshal(want)
	if err != nil {
		s.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	if err := chromedp.Do(ctx, chromedp.Poll[chromedp.Void](coloured+" === "+string(quoted))); err != nil {
		s.t.Fatalf("coloured: %q; want %q (%v)", s.eval(coloured), want, err)
	}
}

func TestATemperatureWithACueIsDrawnInItsColour(t *testing.T) {
	s := open(t)

	for _, c := range []struct{ stat, warm, hot string }{
		{"cpu_temp_c", "72 amber, CPU arc amber", "72 red, CPU arc red"},
		{"gpu_temp_c", "66 amber, GPU arc amber", "66 red, GPU arc red"},
		{"liquid_temp_c", "35 amber, Liquid arc amber", "35 red, Liquid arc red"},
		{"gpu_hotspot_temp_c", "78 amber", "78 red"},
		{"vrm_temp_c", "59 amber", "59 red"},
		{"ram_temp_c", "45 amber", "45 red"},
	} {
		s.show(dashboard(t, fields{"cues": fields{c.stat: "warm"}}))
		s.expectColoured(c.warm)
		s.show(dashboard(t, fields{"cues": fields{c.stat: "hot"}}))
		s.expectColoured(c.hot)
		s.expectText(validText)
		s.show(dashboard(t, nil))
		s.expectColoured("")
	}
}

func TestADriveWithACueIsDrawnInItsColour(t *testing.T) {
	s := open(t)
	drives := func(c, d, e string) string {
		return dashboard(t, fields{"drives": []fields{
			{"label": "C: Smsng 9100", "temp_c": 48, "cue": c},
			{"label": "D: Smsng 980", "temp_c": 40, "cue": d},
			{"label": "E: TEAM", "temp_c": 36, "cue": e},
		}})
	}

	s.show(drives("warm", "", "hot"))
	s.expectColoured("48 amber, 36 red")
	s.show(drives("", "hot", "warm"))
	s.expectColoured("40 red, 36 amber")
	s.expectText(validText)

	s.show(dashboard(t, nil))
	s.expectColoured("")
}

func TestThePageDrawsOnlyTheCuesItIsGiven(t *testing.T) {
	s := open(t)

	// Extremes with no cues, then mild values with them.
	s.show(dashboard(t, fields{"cpu_temp_c": 150, "cpu_dial_pct": 100, "vrm_temp_c": 150, "drives": []drive{{"C:", 150}}}))
	s.expectText("CPU 150 °C 41 % · 86 W GPU 66 °C 97 % · 413 W Liquid 35 °C pump 2688 · rad 970 RPM " +
		"RAM 23 GB · 45 °C VRM 150 °C GPU hot spot 78 °C GPU fan 1460 RPM Case fans rear 1090 · top 1050 · bottom 1140 RPM Drives C: 150 °C")
	s.expectColoured("")

	s.show(dashboard(t, fields{"cpu_temp_c": 1, "cpu_dial_pct": 50, "cues": fields{"cpu_temp_c": "hot"}}))
	s.expectColoured("1 red, CPU arc red")
}
