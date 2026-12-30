package main

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
)

// eQ-3 hm_devices_Endkunden.pdf pp190-193: HM-ES-PMSw1-Pl
// POWERMETER 2 W/Wh/mA/V/Hz, SWITCH 1 Boolean STATE.
// No switch mutation or unsupported channel is allowed by this synthetic server.
func TestLegacyPMSw1ReadOnlyChannels(t *testing.T) {
	const serial = "LEQ1234567"
	var phase atomic.Int32
	var meter, state, refused atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		b, e := io.ReadAll(r.Body)
		if !ok || u != "fixture-user" || p != fixturePass || r.Method != "POST" || r.URL.Path != "/" || e != nil {
			refused.Add(1)
			w.WriteHeader(403)
			return
		}
		req2, _ := readRequest(serial, 2)
		req1, _ := readRequest(serial, 1)
		if string(b) == string(req2) {
			meter.Add(1)
			if phase.Load() == 2 {
				w.WriteHeader(503)
				return
			}
			fields := member("ENERGY_COUNTER", "double", "4567.8") + member("CURRENT", "double", "537.9") + member("VOLTAGE", "double", "230.5") + member("FREQUENCY", "double", "49.97")
			if phase.Load() == 0 {
				fields += member("POWER", "double", "123.75")
			}
			if phase.Load() == 3 {
				fields = member("POWER", "double", "0") + member("ENERGY_COUNTER", "double", "4568.5") + member("CURRENT", "double", "0") + member("VOLTAGE", "double", "229.9") + member("FREQUENCY", "double", "50.02")
			}
			fmt.Fprint(w, response(fields))
			return
		}
		if string(b) == string(req1) {
			state.Add(1)
			v := "1"
			if phase.Load() == 3 {
				v = "0"
			}
			fmt.Fprint(w, response(member("STATE", "boolean", v)))
			return
		}
		refused.Add(1)
		w.WriteHeader(400)
	}))
	defer s.Close()
	u, _ := url.Parse(s.URL)
	port, _ := strconv.Atoi(u.Port())
	m := credentials(u.Hostname(), port, "plug")
	m["device"] = serial
	m["meterchannel"] = 2
	m["switchchannel"] = 1
	c, err := parseConfig(m)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	result, err := collect(ctx, c, allowLoop(t))
	if err != nil {
		t.Fatal(err)
	}
	if result.values["power_w"] != 123.75 || math.Abs(result.values["energy_kwh"].(float64)-4.5678) > 1e-9 || math.Abs(result.values["current_a"].(float64)-0.5379) > 1e-9 || result.values["voltage_v"] != 230.5 || result.values["frequency_hz"] != 49.97 || result.values["relay_on"] != true {
		t.Fatal(result.values)
	}
	for _, p := range []int32{1, 2} {
		phase.Store(p)
		if _, e := collect(ctx, c, allowLoop(t)); e == nil {
			t.Fatal("invalid sample accepted")
		}
	}
	phase.Store(3)
	result, err = collect(ctx, c, allowLoop(t))
	if err != nil || result.values["power_w"] != float64(0) || result.values["current_a"] != float64(0) || result.values["relay_on"] != false {
		t.Fatal(result.values, err)
	}
	m["control_enabled"] = true
	if _, e := parseConfig(m); e == nil {
		t.Fatal("legacy actuator control incorrectly accepted")
	}
	if meter.Load() != 4 || state.Load() != 2 || refused.Load() != 0 {
		t.Fatal(meter.Load(), state.Load(), refused.Load())
	}
}
