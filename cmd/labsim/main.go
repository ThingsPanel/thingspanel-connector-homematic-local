// Synthetic isolated Homematic CCU XML-RPC fixtures.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"
)

const device = "TESTCCU123"
const legacyDevice = "LEQ1234567"

func member(name, typ, val string) string {
	return "<member><name>" + name + "</name><value><" + typ + ">" + val + "</" + typ + "></value></member>"
}
func body(port string, ch int) string {
	return fmt.Sprintf(`<?xml version="1.0"?><methodCall><methodName>getParamset</methodName><params><param><value><string>%s:%d</string></value></param><param><value><string>VALUES</string></value></param></params></methodCall>`, device, ch)
}
func legacyBody(ch int) string {
	return fmt.Sprintf(`<?xml version="1.0"?><methodCall><methodName>getParamset</methodName><params><param><value><string>%s:%d</string></value></param><param><value><string>VALUES</string></value></param></params></methodCall>`, legacyDevice, ch)
}
func serve(profile, path string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "fixture-user" || p != "fixture-password" {
			w.WriteHeader(401)
			return
		}
		b, e := io.ReadAll(io.LimitReader(r.Body, 4096))
		if e != nil || r.Method != "POST" || r.URL.Path != "/" {
			w.WriteHeader(400)
			return
		}
		raw, e := os.ReadFile(path)
		var f map[string]string
		if e != nil || json.Unmarshal(raw, &f) != nil {
			w.WriteHeader(503)
			return
		}
		phase := f["phase"]
		if phase != "baseline" && phase != "recovery" && !(profile == "bidcos-pmsw1" && phase == "missing") {
			w.WriteHeader(503)
			return
		}
		var fields string
		if profile == "bidcos-pmsw1" && string(b) == legacyBody(2) {
			power, energy, current, voltage, freq := "123.75", "4567.8", "537.9", "230.5", "49.97"
			if phase == "recovery" {
				power, energy, current, voltage, freq = "0", "4568.5", "0", "229.9", "50.02"
			}
			fields = member("ENERGY_COUNTER", "double", energy) + member("CURRENT", "double", current) + member("VOLTAGE", "double", voltage) + member("FREQUENCY", "double", freq)
			if phase != "missing" {
				fields += member("POWER", "double", power)
			}
		} else if profile == "bidcos-pmsw1" && string(b) == legacyBody(1) {
			state := "1"
			if phase == "recovery" {
				state = "0"
			}
			fields = member("STATE", "boolean", state)
		} else if profile == "grid" && string(b) == body(profile, 1) {
			power, energy := "-125", "123.5"
			if phase == "recovery" {
				power = "0"
				energy = "124.25"
			}
			fields = member("IEC_POWER", "double", power) + member("IEC_ENERGY_COUNTER", "double", energy)
		} else if profile == "plug" && string(b) == body(profile, 6) {
			power, energy, current := "250", "3500", "2250"
			if phase == "recovery" {
				power = "0"
				energy = "3750"
				current = "0"
			}
			fields = member("POWER", "double", power) + member("ENERGY_COUNTER", "double", energy) + member("CURRENT", "i4", current)
		} else if profile == "plug" && string(b) == body(profile, 3) {
			state := "1"
			if phase == "recovery" {
				state = "0"
			}
			fields = member("STATE", "boolean", state)
		} else {
			w.WriteHeader(400)
			return
		}
		fmt.Fprintf(w, `<?xml version="1.0" encoding="ISO-8859-1"?><methodResponse><params><param><value><struct>%s</struct></value></param></params></methodResponse>`, fields)
	})
}
func main() {
	path := os.Getenv("P019_LAB_STATE")
	if path == "" {
		log.Fatal("state path required")
	}
	mode := os.Getenv("TP819_P019_MONITOR_MODEL")
	switch mode {
	case "hm-es-pmsw1-pl":
		s := http.Server{Addr: ":2001", Handler: serve("bidcos-pmsw1", path), ReadHeaderTimeout: 3 * time.Second}
		log.Fatal(s.ListenAndServe())
		return
	case "", "baseline":
		go runControlFixture()
	default:
		log.Fatal("unsupported test monitor model")
	}
	go func() {
		s := http.Server{Addr: ":2001", Handler: serve("grid", path), ReadHeaderTimeout: 3 * time.Second}
		log.Fatal(s.ListenAndServe())
	}()
	s := http.Server{Addr: ":2010", Handler: serve("plug", path), ReadHeaderTimeout: 3 * time.Second}
	log.Fatal(s.ListenAndServe())
}
