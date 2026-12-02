// Command fake-reporter stands in for the PC: it sends scripted datagrams to a
// Kiosk once a second, for development and hands-on checks.
//
// Its arguments are the script, steps of kind[:seconds] run in order and over
// again. A step without seconds lasts 1 s, and no script at all is "valid". For
// example, a crash, then strays that mustn't wake the Screen, then a clean stop:
//
//	fake-reporter valid:5 silent:15 wrong-token:5 malformed:5 stale:5 valid:5 stopping silent:5
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/tofupup/pi-pc-monitor/examples"
)

// kinds says what each kind of step sends.
var kinds = []struct{ name, sends string }{
	{"valid", "valid Reports"},
	{"all-null", "valid Reports with every Stat unreadable"},
	{"many-drives", "valid Reports with ten Drives"},
	{"hot", "valid Reports with every temperature red, by the default levels"},
	{"stopping", "Reports that say the Reporter is stopping"},
	{"wrong-token", "Reports with a wrong token"},
	{"malformed", "Reports cut short, so they don't parse"},
	{"stale", "the last sequence number again (send a valid Report first)"},
	{"silent", "nothing"},
}

type step struct {
	kind    string
	seconds int
}

func main() {
	to := flag.String("to", "127.0.0.1:47800", "the Kiosk's address and Report port")
	token := flag.String("token", "example-token", "the token in the Kiosk's config")
	flag.Usage = usage
	flag.Parse()
	steps, err := parseScript(flag.Args())
	if err != nil {
		log.Print(err)
		usage()
		os.Exit(2)
	}

	conn, err := net.Dial("udp4", *to)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("sending to %s every second", *to)

	id := make([]byte, 8)
	rand.Read(id)
	f := fakeReporter{conn: conn, token: *token, runID: hex.EncodeToString(id)}
	for {
		for _, s := range steps {
			log.Printf("%s for %d s", s.kind, s.seconds)
			for range s.seconds {
				f.send(s.kind)
				time.Sleep(time.Second)
			}
		}
	}
}

func usage() {
	out := flag.CommandLine.Output()
	fmt.Fprintln(out, "usage: fake-reporter [flags] [kind[:seconds] ...]")
	flag.PrintDefaults()
	fmt.Fprintln(out, "kinds:")
	for _, k := range kinds {
		fmt.Fprintf(out, "  %-12s %s\n", k.name, k.sends)
	}
}

func parseScript(args []string) ([]step, error) {
	if len(args) == 0 {
		args = []string{"valid"}
	}
	var steps []step
	for _, arg := range args {
		kind, count, timed := strings.Cut(arg, ":")
		known := false
		for _, k := range kinds {
			known = known || k.name == kind
		}
		if !known {
			return nil, fmt.Errorf("%q isn't a kind of step", kind)
		}
		seconds := 1
		if timed {
			var err error
			if seconds, err = strconv.Atoi(count); err != nil || seconds < 1 {
				return nil, fmt.Errorf("%q: seconds must be a whole number from 1", arg)
			}
		}
		steps = append(steps, step{kind, seconds})
	}
	return steps, nil
}

type fakeReporter struct {
	conn   net.Conn
	token  string
	runID  string
	second int // of the run, which the Stats follow
	seq    int // of the last Report sent that a Kiosk would accept
}

// send sends what one second of a step sends.
func (f *fakeReporter) send(kind string) {
	f.second++
	if kind == "silent" {
		return
	}
	example := "valid"
	if kind == "all-null" || kind == "many-drives" {
		example = kind
	}
	r, err := report(example, f.second)
	if err != nil {
		log.Fatal(err)
	}
	switch kind {
	case "valid", "all-null", "many-drives", "hot", "stopping":
		f.seq++
	}
	r["token"] = f.token
	r["run_id"] = f.runID
	r["seq"] = f.seq
	r["sent_at"] = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	switch kind {
	case "hot":
		heat(r["stats"].(map[string]any))
	case "stopping":
		r["stopping"] = true
	case "wrong-token":
		r["token"] = f.token + "-wrong"
	}
	if kind == "wrong-token" || kind == "malformed" {
		r["seq"] = f.seq + 1 // so nothing else is wrong with it
	}
	b, err := json.Marshal(r)
	if err != nil {
		log.Fatal(err)
	}
	if kind == "malformed" {
		b = b[:len(b)/2]
	}
	// A Kiosk that isn't running yet refuses the datagram. Keep going.
	if _, err := f.conn.Write(b); err != nil {
		log.Print(err)
	}
}

// report is the named example Report with its dial temperatures moving: a slow
// swing from idle to load and back, a minute long. One that's unreadable stays so.
func report(example string, second int) (map[string]any, error) {
	raw, err := examples.Report(example)
	if err != nil {
		return nil, err
	}
	var r map[string]any
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	load := (1 - math.Cos(2*math.Pi*float64(second)/60)) / 2
	values := r["stats"].(map[string]any)
	for stat, temp := range map[string]float64{
		"cpu_temp_c":    45 + 45*load,
		"gpu_temp_c":    35 + 45*load,
		"liquid_temp_c": 28 + 12*load,
	} {
		if values[stat] != nil {
			values[stat] = tenth(temp)
		}
	}
	return r, nil
}

// heat puts every temperature past its default hot level.
func heat(stats map[string]any) {
	for stat, temp := range map[string]float64{
		"cpu_temp_c": 94, "gpu_temp_c": 89, "gpu_hotspot_temp_c": 107,
		"liquid_temp_c": 44, "vrm_temp_c": 103, "ram_temp_c": 68,
	} {
		stats[stat] = temp
	}
	for _, d := range stats["drives"].([]any) {
		d.(map[string]any)["temp_c"] = 74
	}
}

func tenth(v float64) float64 { return math.Round(v*10) / 10 }
