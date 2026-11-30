package kiosk

import "math"

// look is how temperatures are drawn.
type look struct {
	cues  cueLevels
	dials dialRanges
}

// cueLevels are the levels of every temperature that has a Colour Cue.
type cueLevels struct{ cpu, gpu, gpuHotspot, liquid, vrm, ram, drives levels }

// dialRanges are the ranges of every dial.
type dialRanges struct{ cpu, gpu, liquid dialRange }

func defaultLook() look {
	return look{
		cues: cueLevels{
			cpu:        levels{85, 92},
			gpu:        levels{80, 87},
			gpuHotspot: levels{95, 105},
			liquid:     levels{38, 42},
			vrm:        levels{85, 100},
			ram:        levels{55, 65},
			drives:     levels{60, 70},
		},
		dials: dialRanges{
			cpu:    dialRange{20, 95},
			gpu:    dialRange{20, 90},
			liquid: dialRange{20, 45},
		},
	}
}

// cue is a Colour Cue. "" is none.
type cue string

const (
	cueWarm cue = "warm"
	cueHot  cue = "hot"
)

// levels are where a temperature turns warm and hot, in °C.
type levels struct{ warm, hot float64 }

// cue is the Colour Cue of a shown temperature, so that they always agree.
func (l levels) cue(shown *int) cue {
	switch {
	case shown == nil:
		return ""
	case float64(*shown) >= l.hot:
		return cueHot
	case float64(*shown) >= l.warm:
		return cueWarm
	}
	return ""
}

// dialRange is the temperatures at the two ends of a dial, in °C.
type dialRange struct{ min, max float64 }

// pct is how much of the arc a shown temperature fills. One outside the range
// pins it.
func (r dialRange) pct(shown *int) *int {
	if shown == nil {
		return nil
	}
	share := (float64(*shown) - r.min) / (r.max - r.min)
	n := int(math.Round(100 * min(max(share, 0), 1)))
	return &n
}
