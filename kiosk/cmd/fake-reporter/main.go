// Command fake-reporter stands in for the PC: it sends scripted Stats to a
// Kiosk once a second, for development and hands-on checks.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"log"
	"math"
	"net"
	"time"

	"github.com/tofupup/pi-pc-monitor/examples"
)

func main() {
	to := flag.String("to", "127.0.0.1:47800", "the Kiosk's address and Report port")
	token := flag.String("token", "example-token", "the token in the Kiosk's config")
	flag.Parse()

	conn, err := net.Dial("udp4", *to)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("sending a Report every second to %s", *to)

	id := make([]byte, 8)
	rand.Read(id)
	runID := hex.EncodeToString(id)
	for seq := 1; ; seq++ {
		datagram, err := script(seq)
		if err != nil {
			log.Fatal(err)
		}
		datagram["token"] = *token
		datagram["run_id"] = runID
		datagram["seq"] = seq
		datagram["sent_at"] = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		b, err := json.Marshal(datagram)
		if err != nil {
			log.Fatal(err)
		}
		// A Kiosk that isn't running yet refuses the datagram. Keep going.
		if _, err := conn.Write(b); err != nil {
			log.Print(err)
		}
		time.Sleep(time.Second)
	}
}

// script is the example Report with its temperatures moving: a slow swing from
// idle to load and back, a minute long.
func script(second int) (map[string]any, error) {
	raw, err := examples.Report("valid")
	if err != nil {
		return nil, err
	}
	var r map[string]any
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	load := (1 - math.Cos(2*math.Pi*float64(second)/60)) / 2
	stats := r["stats"].(map[string]any)
	stats["cpu_temp_c"] = tenth(45 + 45*load)
	stats["gpu_temp_c"] = tenth(35 + 45*load)
	stats["liquid_temp_c"] = tenth(28 + 12*load)
	return r, nil
}

func tenth(v float64) float64 { return math.Round(v*10) / 10 }
