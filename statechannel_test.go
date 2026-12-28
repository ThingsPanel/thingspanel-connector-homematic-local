package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// Exact PSM read-channel fixture contract, synthetic loopback only. This
// deliberately rejects all operations on actuator ch3 and all writes.
func TestExplicitFeedbackDiscoveryAndDefaultMonitor(t *testing.T) {
	var meter, feedback, unexpected atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, e := io.ReadAll(r.Body)
		u, p, ok := r.BasicAuth()
		if e != nil || !ok || u != "fixture-user" || p != fixturePass || r.Method != "POST" || r.URL.Path != "/" {
			unexpected.Add(1)
			w.WriteHeader(400)
			return
		}
		for _, ch := range []int{6, 2} {
			q, _ := readRequest(psmFixture, ch)
			if string(q) != string(b) {
				continue
			}
			switch ch {
			case 6:
				meter.Add(1)
				io.WriteString(w, response(member("POWER", "double", "0")+member("ENERGY_COUNTER", "double", "3500")+member("CURRENT", "i4", "0")))
			case 2:
				feedback.Add(1)
				io.WriteString(w, response(member("STATE", "boolean", "0")))
			}
			return
		}
		unexpected.Add(1)
		w.WriteHeader(400)
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	voucher := credentials(u.Hostname(), port, "plug")
	voucher["device"] = psmFixture
	voucher["statechannel"] = 2
	h := newHandler(sdk.ConnectorInfo{}, allowLoop(t))
	defer h.clearBindings()
	d, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: marshal(voucher), Page: 1, PageSize: 10})
	if e != nil || d.Total != 1 || len(d.List) != 1 {
		t.Fatalf("default read-only discovery failed: %v", e)
	}
	if meter.Load() != 1 || feedback.Load() != 1 || unexpected.Load() != 0 {
		t.Fatal("discovery used incorrect channel or attempted write")
	}
	cfg := clone(voucher)
	var protocol map[string]any
	if e = json.Unmarshal([]byte(d.List[0].ProtocolConfig), &protocol); e != nil {
		t.Fatal(e)
	}
	for k, v := range protocol {
		cfg[k] = v
	}
	// An untrusted callback may not opt in even with apparent platform fields.
	cfg["control_enabled"] = true
	cfg["_platform_device_number"] = "svc-synthetic"
	cfg["_platform_tenant_id"] = "synthetic"
	cfg["_platform_enabled"] = "enabled"
	cfg["_platform_active"] = "active"
	observed := make(chan *sample, 2)
	h.sink = func(_, _ string, s *sample) error {
		select {
		case observed <- s:
		default:
		}
		return nil
	}
	if e = h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "synthetic", DeviceConfig: cfg, AccessToken: "synthetic"}); e != nil {
		t.Fatal(e)
	}
	select {
	case s := <-observed:
		if s == nil || s.values["relay_on"] != false || s.values["power_w"] != float64(0) {
			t.Fatal("default monitor did not read feedback", s)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("monitor absent")
	}
	stored, _ := h.snapshot()
	if controlOptIn(stored["synthetic"]) || controlBinding(stored["synthetic"]) {
		t.Fatal("monitor callback authorized write")
	}
	if feedback.Load() < 2 || meter.Load() < 2 || unexpected.Load() != 0 {
		t.Fatal("wrong read or writes after binding")
	}
}

func TestFeedbackChannelConfigValidationAndLegacy(t *testing.T) {
	v := credentials("127.0.0.1", 42010, "plug")
	c, e := parseConfig(v)
	if e != nil || c.switchch != 3 || c.statech != -1 {
		t.Fatal("legacy configuration changed", e)
	}
	// New field is an optional explicit read-only channel.
	for _, bad := range []any{-1, 256, 2.5, "bad", true, map[string]any{"channel": 2}} {
		x := clone(v)
		x["statechannel"] = bad
		if _, e = parseConfig(x); e == nil {
			t.Fatal("invalid read channel accepted", bad)
		}
	}
	v["scheme"] = "https"
	v["device"] = psmFixture
	v["control_enabled"] = true
	for _, bad := range []any{nil, 0, 3, 6} {
		x := clone(v)
		if bad != nil {
			x["statechannel"] = bad
		}
		if _, e = parseConfig(x); e == nil {
			t.Fatal("control without exact feedback accepted", bad)
		}
	}
	v["statechannel"] = 2
	c, e = parseConfig(v)
	if e != nil || !c.control || c.statech != 2 || c.switchch != 3 {
		t.Fatal("exact managed control config invalid", e)
	}
	// Feedback field alone never authorizes anything.
	delete(v, "control_enabled")
	c, e = parseConfig(v)
	if e != nil || c.control || c.statech != 2 {
		t.Fatal("feedback implies control", e)
	}
}

// Same TLS getParamset contract as the exact pre-bind regression: monitor
// output channel remains ch2 regardless of authorization; no setValue calls.
func TestExplicitFeedbackTLSReadIndependentOfOptIn(t *testing.T) {
	var unexpected, feedback atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "fixture-user" || p != fixturePass {
			w.WriteHeader(401)
			return
		}
		raw, e := io.ReadAll(r.Body)
		if e != nil || r.Method != "POST" || r.URL.Path != "/" {
			unexpected.Add(1)
			w.WriteHeader(400)
			return
		}
		for _, ch := range []int{6, 2} {
			q, _ := readRequest(psmFixture, ch)
			if string(raw) != string(q) {
				continue
			}
			if ch == 6 {
				io.WriteString(w, response(member("POWER", "double", "0")+member("ENERGY_COUNTER", "double", "3500")+member("CURRENT", "i4", "0")))
			} else {
				feedback.Add(1)
				io.WriteString(w, response(member("STATE", "boolean", "0")))
			}
			return
		}
		unexpected.Add(1)
		w.WriteHeader(400)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	cfg := credentials(u.Hostname(), port, "plug")
	cfg["scheme"] = "https"
	cfg["device"] = psmFixture
	cfg["statechannel"] = 2
	for _, enabled := range []bool{false, true} {
		cfg["control_enabled"] = enabled
		c, e := parseConfig(cfg)
		if e != nil || c.control != enabled {
			t.Fatal(e)
		}
		sample, e := collect(context.Background(), c, allowLoop(t), roots)
		if e != nil || sample.values["relay_on"] != false {
			t.Fatal("independent TLS monitor", e)
		}
	}
	if feedback.Load() != 2 || unexpected.Load() != 0 {
		t.Fatal("unexpected operation or feedback missing")
	}
}
