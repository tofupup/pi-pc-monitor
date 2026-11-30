package examples_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

type report struct {
	Stats    map[string]any   `json:"stats"`
	Alerts   []map[string]any `json:"alerts"`
	Stopping bool             `json:"stopping"`
}

func eachExample(t *testing.T, check func(t *testing.T, name string, raw []byte, r report)) {
	t.Helper()
	paths, err := fs.Glob(os.DirFS("."), "reports/*.json")
	if err != nil || len(paths) < 7 {
		t.Fatalf("found %d example Reports: %v", len(paths), err)
	}
	for _, path := range paths {
		name := strings.TrimSuffix(strings.TrimPrefix(path, "reports/"), ".json")
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var r report
			if err := json.Unmarshal(raw, &r); err != nil {
				t.Fatal(err)
			}
			check(t, name, raw, r)
		})
	}
}

// The v1 Report's fields, fixed for good: the format only grows (ADR 0001).
// README.md says how to add one.
var (
	reportFields = []string{"alerts", "reporter_version", "run_id", "schema", "sent_at", "seq", "stats", "token"}
	statFields   = []string{
		"case_fan_bottom_rpm", "case_fan_rear_rpm", "case_fan_top_rpm",
		"cpu_load_pct", "cpu_power_w", "cpu_temp_c", "drives",
		"gpu_fan_rpm", "gpu_hotspot_temp_c", "gpu_load_pct", "gpu_power_w", "gpu_temp_c",
		"liquid_temp_c", "pump_rpm", "radiator_fan_rpm", "ram_temp_c", "ram_used_gb", "vrm_temp_c",
	}
	driveFields = []string{"label", "temp_c"}
	alertFields = []string{"detail", "dismissed", "id", "since", "title"}
)

func TestExamplesHaveTheFixedFields(t *testing.T) {
	eachExample(t, func(t *testing.T, name string, raw []byte, r report) {
		mayAdd := name == "unknown-fields"
		var top map[string]any
		if err := json.Unmarshal(raw, &top); err != nil {
			t.Fatal(err)
		}
		if stopping, ok := top["stopping"]; ok != (name == "stopping") || ok && stopping != true {
			t.Errorf("stopping is %v; it's present, and true, only in the final Report", stopping)
		}
		delete(top, "stopping")
		expectFields(t, "Report", top, reportFields, mayAdd)
		expectFields(t, "stats", r.Stats, statFields, mayAdd)
		for _, d := range drives(t, r) {
			expectFields(t, "Drive", d, driveFields, mayAdd)
		}
		for _, a := range r.Alerts {
			expectFields(t, "alert", a, alertFields, mayAdd)
		}
	})
}

func expectFields(t *testing.T, what string, got map[string]any, want []string, mayAdd bool) {
	t.Helper()
	for _, f := range want {
		if _, ok := got[f]; !ok {
			t.Errorf("%s has no %s", what, f)
		}
	}
	if extra := slices.DeleteFunc(slices.Sorted(maps.Keys(got)), func(f string) bool {
		return slices.Contains(want, f)
	}); len(extra) > 0 && !mayAdd {
		t.Errorf("%s has unknown fields %v", what, extra)
	}
}

var lettered = regexp.MustCompile(`^[A-Z]:( |$)`)

func TestExampleDriveLabelsFollowTheSpec(t *testing.T) {
	eachExample(t, func(t *testing.T, _ string, _ []byte, r report) {
		var withLetter, rest []string
		for _, d := range drives(t, r) {
			label := d["label"].(string)
			if lettered.MatchString(label) {
				withLetter = append(withLetter, label[:1])
				if len(rest) > 0 {
					t.Errorf("%q comes after a Drive without a letter", label)
				}
			} else {
				rest = append(rest, label)
			}
			name := lettered.ReplaceAllString(label, "")
			if utf8.RuneCountInString(name) > 12 {
				t.Errorf("%q: the name is longer than 12 characters", label)
			}
		}
		if !slices.IsSorted(withLetter) {
			t.Errorf("Drives are not in letter order: %v", withLetter)
		}
		if !slices.IsSorted(rest) {
			t.Errorf("Drives without a letter are not in label order: %q", rest)
		}
	})
}

func TestExampleAlertIDsAreOccurrences(t *testing.T) {
	occurrence := regexp.MustCompile(`^[^@]+@\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{7}Z$`)
	eachExample(t, func(t *testing.T, _ string, _ []byte, r report) {
		for _, a := range r.Alerts {
			if id, _ := a["id"].(string); !occurrence.MatchString(id) {
				t.Errorf("alert id %q is not <key>@<creation time in UTC>", a["id"])
			}
		}
	})
}

func TestExamplesFitOneEthernetFrame(t *testing.T) {
	eachExample(t, func(t *testing.T, _ string, raw []byte, _ report) {
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			t.Fatal(err)
		}
		if compact.Len() >= 1400 {
			t.Errorf("%d bytes when compact; aim for under 1400", compact.Len())
		}
	})
}

func drives(t *testing.T, r report) []map[string]any {
	t.Helper()
	list, ok := r.Stats["drives"].([]any)
	if !ok {
		t.Fatalf("drives is %v; want a list", r.Stats["drives"])
	}
	var out []map[string]any
	for _, d := range list {
		out = append(out, d.(map[string]any))
	}
	return out
}
