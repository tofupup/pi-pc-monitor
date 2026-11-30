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
	Stats  struct {
		CPUTempC    *float64 `json:"cpu_temp_c"`
		GPUTempC    *float64 `json:"gpu_temp_c"`
		LiquidTempC *float64 `json:"liquid_temp_c"`
	} `json:"stats"`
}

// parseReport reads a datagram, and says whether it's a valid Report.
func parseReport(datagram []byte, token string) (report, bool) {
	var r report
	if err := json.Unmarshal(datagram, &r); err != nil {
		return report{}, false
	}
	return r, r.Token == token && r.Schema == schema
}

func (r report) dashboard() *dashboard {
	return &dashboard{
		CPUTempC:    whole(r.Stats.CPUTempC),
		GPUTempC:    whole(r.Stats.GPUTempC),
		LiquidTempC: whole(r.Stats.LiquidTempC),
	}
}

// whole rounds a Stat to the whole number the Screen shows.
func whole(v *float64) *int {
	if v == nil {
		return nil
	}
	n := int(math.Round(*v))
	return &n
}
