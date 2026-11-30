package kiosk

import (
	"encoding/json"
	"math"
)

// schema is the only major version of the Report's format the Kiosk knows.
const schema = 1

// report is the part of a Report (ADR 0001) that the Kiosk uses so far. Its
// shape is fixed by examples/reports.
type report struct {
	Schema int    `json:"schema"`
	Token  string `json:"token"`
	RunID  string `json:"run_id"`
	Seq    int64  `json:"seq"`
	// Stopping marks the last Report before the Reporter stops.
	Stopping bool  `json:"stopping"`
	Stats    stats `json:"stats"`
}

// stats are raw numbers. One that is missing or unreadable is nil.
type stats struct {
	CPUTempC         *float64 `json:"cpu_temp_c"`
	CPULoadPct       *float64 `json:"cpu_load_pct"`
	CPUPowerW        *float64 `json:"cpu_power_w"`
	GPUTempC         *float64 `json:"gpu_temp_c"`
	GPUHotspotTempC  *float64 `json:"gpu_hotspot_temp_c"`
	GPULoadPct       *float64 `json:"gpu_load_pct"`
	GPUPowerW        *float64 `json:"gpu_power_w"`
	GPUFanRPM        *float64 `json:"gpu_fan_rpm"`
	LiquidTempC      *float64 `json:"liquid_temp_c"`
	PumpRPM          *float64 `json:"pump_rpm"`
	RadiatorFanRPM   *float64 `json:"radiator_fan_rpm"`
	CaseFanRearRPM   *float64 `json:"case_fan_rear_rpm"`
	CaseFanTopRPM    *float64 `json:"case_fan_top_rpm"`
	CaseFanBottomRPM *float64 `json:"case_fan_bottom_rpm"`
	RAMUsedGB        *float64 `json:"ram_used_gb"`
	RAMTempC         *float64 `json:"ram_temp_c"`
	VRMTempC         *float64 `json:"vrm_temp_c"`

	Drives []struct {
		Label string   `json:"label"`
		TempC *float64 `json:"temp_c"`
	} `json:"drives"`
}

// dropReason is why a datagram isn't a Report to act on. "" is no reason.
type dropReason string

const (
	dropUnparsed dropReason = "does not parse"
	dropToken    dropReason = "wrong token"
	dropSchema   dropReason = "unknown schema"
	dropStale    dropReason = "stale"
)

// parseReport reads a datagram, or says why it isn't a valid Report.
func parseReport(datagram []byte, token string) (report, dropReason) {
	var r report
	if err := json.Unmarshal(datagram, &r); err != nil {
		return report{}, dropUnparsed
	}
	if r.Token != token {
		return report{}, dropToken
	}
	if r.Schema != schema {
		return report{}, dropSchema
	}
	return r, ""
}

// follows says whether r is newer than last, the Report accepted before it. A
// new run id is always newer.
func (r report) follows(last *report) bool {
	return last == nil || r.RunID != last.RunID || r.Seq > last.Seq
}

func (s stats) dashboard(l look) *dashboard {
	d := &dashboard{
		CPUTempC:         whole(s.CPUTempC),
		CPULoadPct:       whole(s.CPULoadPct),
		CPUPowerW:        whole(s.CPUPowerW),
		GPUTempC:         whole(s.GPUTempC),
		GPUHotspotTempC:  whole(s.GPUHotspotTempC),
		GPULoadPct:       whole(s.GPULoadPct),
		GPUPowerW:        whole(s.GPUPowerW),
		GPUFanRPM:        whole(s.GPUFanRPM),
		LiquidTempC:      whole(s.LiquidTempC),
		PumpRPM:          whole(s.PumpRPM),
		RadiatorFanRPM:   whole(s.RadiatorFanRPM),
		CaseFanRearRPM:   whole(s.CaseFanRearRPM),
		CaseFanTopRPM:    whole(s.CaseFanTopRPM),
		CaseFanBottomRPM: whole(s.CaseFanBottomRPM),
		RAMUsedGB:        whole(s.RAMUsedGB),
		RAMTempC:         whole(s.RAMTempC),
		VRMTempC:         whole(s.VRMTempC),
		Drives:           []drive{},
	}
	for _, v := range s.Drives {
		temp := whole(v.TempC)
		d.Drives = append(d.Drives, drive{Label: v.Label, TempC: temp, Cue: l.cues.drives.cue(temp)})
	}
	d.CPUDialPct = l.dials.cpu.pct(d.CPUTempC)
	d.GPUDialPct = l.dials.gpu.pct(d.GPUTempC)
	d.LiquidDialPct = l.dials.liquid.pct(d.LiquidTempC)
	d.Cues = cues{
		CPUTempC:        l.cues.cpu.cue(d.CPUTempC),
		GPUTempC:        l.cues.gpu.cue(d.GPUTempC),
		GPUHotspotTempC: l.cues.gpuHotspot.cue(d.GPUHotspotTempC),
		LiquidTempC:     l.cues.liquid.cue(d.LiquidTempC),
		VRMTempC:        l.cues.vrm.cue(d.VRMTempC),
		RAMTempC:        l.cues.ram.cue(d.RAMTempC),
	}
	return d
}

// whole rounds a Stat to the whole number the Screen shows.
func whole(v *float64) *int {
	if v == nil {
		return nil
	}
	n := int(math.Round(*v))
	return &n
}
