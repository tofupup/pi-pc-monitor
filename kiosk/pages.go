package kiosk

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
)

// screenState is what the Screen is showing.
type screenState string

const (
	screenBlank     screenState = "blank"
	screenDashboard screenState = "dashboard"
	screenTakeover  screenState = "takeover"
)

func (s screenState) lit() bool { return s != screenBlank }

// pageState is everything the page draws. It's always sent whole.
type pageState struct {
	Screen screenState `json:"screen"`
	// NoReportS is how many seconds ago the last valid Report came, once that's
	// long enough to show.
	NoReportS int `json:"no_report_s,omitempty"`
	// Dashboard is the last Report's values, while Reports are arriving.
	Dashboard *dashboard `json:"dashboard,omitempty"`

	// Alerts are those that take over the Screen, oldest first.
	Alerts []shownAlert `json:"alerts,omitempty"`
	// DismissedAlerts is how many more there are, Dismissed and not shown.
	DismissedAlerts int `json:"dismissed_alerts,omitempty"`
	// PCNotReporting is set on a takeover once Reports have stopped.
	PCNotReporting bool `json:"pc_not_reporting,omitempty"`
}

// shownAlert is a Critical Alert as the takeover shows it.
type shownAlert struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Since  string `json:"since"`
}

// dashboard holds the numbers as shown. A null is drawn as "—".
type dashboard struct {
	CPUTempC         *int `json:"cpu_temp_c"`
	CPULoadPct       *int `json:"cpu_load_pct"`
	CPUPowerW        *int `json:"cpu_power_w"`
	GPUTempC         *int `json:"gpu_temp_c"`
	GPUHotspotTempC  *int `json:"gpu_hotspot_temp_c"`
	GPULoadPct       *int `json:"gpu_load_pct"`
	GPUPowerW        *int `json:"gpu_power_w"`
	GPUFanRPM        *int `json:"gpu_fan_rpm"`
	LiquidTempC      *int `json:"liquid_temp_c"`
	PumpRPM          *int `json:"pump_rpm"`
	RadiatorFanRPM   *int `json:"radiator_fan_rpm"`
	CaseFanRearRPM   *int `json:"case_fan_rear_rpm"`
	CaseFanTopRPM    *int `json:"case_fan_top_rpm"`
	CaseFanBottomRPM *int `json:"case_fan_bottom_rpm"`
	RAMUsedGB        *int `json:"ram_used_gb"`
	RAMTempC         *int `json:"ram_temp_c"`
	VRMTempC         *int `json:"vrm_temp_c"`

	Drives []drive `json:"drives"`

	// How much of each dial's arc is filled, 0 to 100.
	CPUDialPct    *int `json:"cpu_dial_pct"`
	GPUDialPct    *int `json:"gpu_dial_pct"`
	LiquidDialPct *int `json:"liquid_dial_pct"`

	Cues cues `json:"cues,omitzero"`
}

// cues are the Colour Cues of the Stats they're named after. A Drive has its own.
type cues struct {
	CPUTempC        cue `json:"cpu_temp_c,omitempty"`
	GPUTempC        cue `json:"gpu_temp_c,omitempty"`
	GPUHotspotTempC cue `json:"gpu_hotspot_temp_c,omitempty"`
	LiquidTempC     cue `json:"liquid_temp_c,omitempty"`
	VRMTempC        cue `json:"vrm_temp_c,omitempty"`
	RAMTempC        cue `json:"ram_temp_c,omitempty"`
}

// drive is a Drive as shown.
type drive struct {
	Label string `json:"label"`
	TempC *int   `json:"temp_c"`
	Cue   cue    `json:"cue,omitempty"`
}

// pages pushes page state to every open page over Server-Sent Events.
type pages struct {
	mu   sync.Mutex
	last []byte
	open map[chan []byte]struct{}
}

func (p *pages) publish(state pageState) {
	b, err := json.Marshal(state)
	if err != nil {
		panic(err) // pageState always encodes
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = b
	for c := range p.open {
		push(c, p.last)
	}
}

// push never waits for a slow page: it loses its oldest unread state instead.
func push(c chan []byte, b []byte) {
	for {
		select {
		case c <- b:
			return
		default:
		}
		select {
		case <-c:
		default:
		}
	}
}

func (p *pages) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")

	c := make(chan []byte, 16)
	p.mu.Lock()
	if p.open == nil {
		p.open = map[chan []byte]struct{}{}
	}
	p.open[c] = struct{}{}
	push(c, p.last)
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.open, c)
		p.mu.Unlock()
	}()

	flush := http.NewResponseController(w)
	for {
		select {
		case b := <-c:
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return
			}
			if flush.Flush() != nil {
				return
			}
		case <-r.Context().Done():
			return
		}
	}
}
