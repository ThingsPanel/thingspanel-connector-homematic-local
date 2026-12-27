package main

import (
	"context"
	"encoding/json"
	"fmt"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const fixtureDevice = "TESTCCU123"
const fixturePass = "fixture-secret"

func response(fields string) string {
	return `<?xml version="1.0" encoding="ISO-8859-1"?><methodResponse><params><param><value><struct>` + fields + `</struct></value></param></params></methodResponse>`
}
func member(name, typ, v string) string {
	return "<member><name>" + name + "</name><value><" + typ + ">" + v + "</" + typ + "></value></member>"
}
func plugResponse() string {
	return response(member("POWER", "double", "0") + member("ENERGY_COUNTER", "double", "3500") + member("CURRENT", "i4", "2250") + member("VOLTAGE", "double", "230.5") + member("FREQUENCY", "double", "49.97"))
}
func gridResponse() string {
	return response(member("IEC_POWER", "double", "-125") + member("IEC_ENERGY_COUNTER", "double", "123.5"))
}
func allowLoop(t *testing.T) []*net.IPNet {
	t.Helper()
	n, e := parseCIDRs("127.0.0.0/8", true)
	if e != nil {
		t.Fatal(e)
	}
	return n
}
func credentials(host string, port int, profile string) map[string]any {
	m := map[string]any{"host": host, "port": port, "profile": profile, "device": fixtureDevice, "meterchannel": 6, "user": "fixture-user", "password": fixturePass, "interval_seconds": 1, "timeout_seconds": 1}
	if profile == "grid" {
		m["meterchannel"] = 1
	} else {
		m["switchchannel"] = 3
	}
	return m
}
func gateway(t *testing.T, profile string, fail *atomic.Bool) (string, int, func()) {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail != nil && fail.Load() {
			w.WriteHeader(503)
			return
		}
		u, p, ok := r.BasicAuth()
		if !ok || u != "fixture-user" || p != fixturePass {
			w.WriteHeader(401)
			return
		}
		b, e := io.ReadAll(r.Body)
		if e != nil || r.URL.Path != "/" || r.Method != "POST" {
			t.Error("unexpected request")
			w.WriteHeader(400)
			return
		}
		for ch, resp := range map[int]string{6: plugResponse(), 1: gridResponse(), 3: response(member("STATE", "boolean", "0"))} {
			req, _ := readRequest(fixtureDevice, ch)
			if string(req) == string(b) {
				if (profile == "grid" && ch != 1) || (profile == "plug" && ch != 6 && ch != 3) {
					w.WriteHeader(400)
					return
				}
				_, _ = io.WriteString(w, resp)
				return
			}
		}
		t.Error("unexpected XML-RPC operation")
		w.WriteHeader(400)
	}))
	u, _ := url.Parse(s.URL)
	p, _ := strconv.Atoi(u.Port())
	return u.Hostname(), p, s.Close
}
func TestXMLMapping(t *testing.T) {
	raw, e := parseFrame([]byte(plugResponse()))
	if e != nil {
		t.Fatal(e)
	}
	v, e := mapMeter(raw, "plug")
	if e != nil || v["power_w"] != float64(0) || v["energy_kwh"] != 3.5 || v["current_a"] != 2.25 {
		t.Fatal(v, e)
	}
	raw, e = parseFrame([]byte(gridResponse()))
	if e != nil {
		t.Fatal(e)
	}
	v, e = mapMeter(raw, "grid")
	if e != nil || v["power_w"] != float64(-125) || v["energy_kwh"] != 123.5 {
		t.Fatal(v, e)
	}
	for _, bad := range []string{"<methodResponse/>", "<methodResponse><fault><value><struct/></value></fault></methodResponse>", response(member("POWER", "double", "NaN")), response(member("POWER", "double", "1") + member("POWER", "double", "2")), plugResponse() + "<x/>", "<!DOCTYPE foo>" + plugResponse(), strings.Repeat("x", maxFrame+1)} {
		if _, e := parseFrame([]byte(bad)); e == nil {
			t.Fatal("invalid RPC accepted")
		}
	}
	if _, e := mapMeter(map[string]rpcValue{"POWER": {kind: "number", n: 0}}, "plug"); e == nil {
		t.Fatal("missing field accepted")
	}
	if _, e := readRequest("bad<xml", 1); e == nil {
		t.Fatal("unsafe channel accepted")
	}
}
func TestActualCCU(t *testing.T) {
	for _, profile := range []string{"plug", "grid"} {
		t.Run(profile, func(t *testing.T) {
			host, p, close := gateway(t, profile, nil)
			defer close()
			c, e := parseConfig(credentials(host, p, profile))
			if e != nil {
				t.Fatal(e)
			}
			s, e := collect(context.Background(), c, allowLoop(t))
			if e != nil || s.remoteID != endpointID(c) {
				t.Fatal("sample", e)
			}
			if profile == "plug" && (s.values["relay_on"] != false || s.values["power_w"] != float64(0)) {
				t.Fatal(s.values)
			}
			if _, e := collect(context.Background(), c, nil); e == nil {
				t.Fatal("unauthorized address")
			}
		})
	}
}
func TestNoRedirect(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer other.Close()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, 307) }))
	defer s.Close()
	u, _ := url.Parse(s.URL)
	p, _ := strconv.Atoi(u.Port())
	c, _ := parseConfig(credentials(u.Hostname(), p, "plug"))
	if _, e := collect(context.Background(), c, allowLoop(t)); e == nil || hits.Load() != 0 {
		t.Fatal("redirect followed")
	}
}
func TestSDKDiscovery(t *testing.T) {
	host, p, close := gateway(t, "plug", nil)
	defer close()
	h := newHandler(sdk.ConnectorInfo{}, allowLoop(t))
	defer h.clearBindings()
	voucher := marshal(credentials(host, p, "plug"))
	d, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: voucher, Page: 1})
	if e != nil || len(d.List) != 1 {
		t.Fatal(e)
	}
	device := d.List[0]
	pc := parseMap(device.ProtocolConfig)
	if value(pc, "remote_id") != device.DeviceNumber || value(pc, "device_number") != device.DeviceNumber || strings.Contains(device.ProtocolConfig, fixturePass) {
		t.Fatal("discovery identity error")
	}
	s := httptest.NewServer(sdk.NewServer(sdk.ConnectorInfo{ServiceIdentifier: "homematic-local", InstanceID: "test"}, h))
	defer s.Close()
	for path, needle := range map[string]string{"/health": "ok", "/api/v1/form/config": "meterchannel", "/api/v1/plugin/device/list?voucher=" + url.QueryEscape(voucher) + "&page=1": device.DeviceNumber} {
		resp, e := http.Get(s.URL + path)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(string(b), needle) || strings.Contains(string(b), fixturePass) {
			t.Fatal("SDK response")
		}
	}
	cmd, e := http.Post(s.URL+"/api/v1/device/command", "application/json", strings.NewReader(`{"device_id":"test","command":{"relay":true}}`))
	if e != nil {
		t.Fatal(e)
	}
	defer cmd.Body.Close()
	if cmd.StatusCode < 300 {
		t.Fatal("control accepted")
	}
}
func TestMockLifecycle(t *testing.T) {
	var fail atomic.Bool
	host, p, close := gateway(t, "plug", &fail)
	defer close()
	cfg := credentials(host, p, "plug")
	c, _ := parseConfig(cfg)
	remote := endpointID(c)
	var present atomic.Bool
	present.Store(true)
	var token atomic.Value
	token.Store("token1")
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer runtime" || r.URL.Path != "/api/v1/plugin/service/access/list" {
			w.WriteHeader(403)
			return
		}
		var devs []map[string]any
		if present.Load() {
			devs = append(devs, map[string]any{"id": "platform-a", "device_number": "svc-namespaced", "voucher": map[string]any{"username": token.Load()}, "protocol_config": map[string]any{"remote_id": remote, "device_number": remote, "host": "169.254.169.254"}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"voucher": cfg, "devices": devs}}})
	}))
	defer mock.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "homematic-local", RuntimeToken: "runtime", BackendURL: mock.URL}
	h := newHandler(info, allowLoop(t))
	defer h.clearBindings()
	events := make(chan string, 30)
	h.sink = func(id, key string, s *sample) error {
		if id != "platform-a" {
			return fmt.Errorf("wrong id")
		}
		events <- fmt.Sprintf("%s:%t", key, s != nil)
		return nil
	}
	client := sdk.NewPlatformClient(info, nil)
	apply := func() {
		t.Helper()
		if e := reconcileOnce(context.Background(), client, h); e != nil {
			t.Fatal(e)
		}
	}
	wait := func(want string) {
		t.Helper()
		deadline := time.After(9 * time.Second)
		for {
			select {
			case got := <-events:
				if got == want {
					return
				}
			case <-deadline:
				t.Fatal("missing", want)
			}
		}
	}
	apply()
	wait("token1:true")
	b, _ := h.snapshot()
	if value(b["platform-a"], "device_number") != remote {
		t.Fatal("external number lost")
	}
	fail.Store(true)
	wait("token1:false")
	fail.Store(false)
	wait("token1:true")
	token.Store("token2")
	apply()
	wait("token2:true")
	present.Store(false)
	apply()
	b, _ = h.snapshot()
	if len(b) != 0 {
		t.Fatal("unbind failed")
	}
}
