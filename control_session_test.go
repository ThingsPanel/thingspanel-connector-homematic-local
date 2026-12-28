package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

const validPower = `{"method":"set_power","params":{"value":true}}`

func TestPowerCommandStrict(t *testing.T) {
	for _, s := range []string{validPower, `{"params":{"value":false},"method":"set_power"}`} {
		if _, e := parsePowerCommand([]byte(s)); e != nil {
			t.Fatal(e)
		}
	}
	for _, s := range []string{`{}`, `{"method":"set_power","params":{"value":1}}`, `{"method":"set_power","params":{"value":"true"}}`, `{"method":"set_power","params":{"value":true,"value":false}}`, `{"method":"set_power","method":"set_power","params":{"value":true}}`, `{"method":"set_power","params":{"value":true,"channel":3}}`, `{"method":"set_power","params":{"value":true},"device_id":"other"}`, `{"method":"set_power","params":{"value":true}}{}`, `{"method":"toggle","params":{"value":true}}`, `{"method":"set_power","params":null}`, strings.Repeat(" ", 1025)} {
		if _, e := parsePowerCommand([]byte(s)); e == nil {
			t.Fatalf("accepted malformed command %s", s)
		}
	}
}

func mockControlSession(t *testing.T) (*psmControlSession, *atomic.Int32, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	cfg := credentials("127.0.0.1", 42010, "plug")
	cfg["scheme"] = "https"
	cfg["device"] = psmFixture
	cfg["control_enabled"] = true
	c, e := parseConfig(cfg)
	if e != nil {
		t.Fatal(e)
	}
	var mode, calls, writes atomic.Int32 // 0 active,1 disabled,2 wrong number,3 revoked,4 reject auth,5 rotate,6 revoke during preflight
	active := func() map[string]any {
		st, number, token := "enabled", "platform-number", "test-voucher"
		activation := "active"
		switch mode.Load() {
		case 1:
			st = "disabled"
		case 2:
			number = "other-number"
		case 5:
			token = "other-token"
		case 7:
			activation = "inactive"
		}
		return map[string]any{"id": "platform-id", "device_number": number, "is_enabled": st, "activate_flag": activation, "voucher": map[string]any{"username": token}, "protocol_config": map[string]any{"remote_id": endpointID(c), "device_number": endpointID(c)}}
	}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/api/v1/plugin/service/access/list" || r.Header.Get("Authorization") != "Bearer synthetic-runtime" || mode.Load() == 4 {
			w.WriteHeader(403)
			return
		}
		devs := []map[string]any{active()}
		if mode.Load() == 3 {
			devs = nil
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"voucher": cfg, "devices": devs}}})
	}))
	t.Cleanup(mock.Close)
	_, exact, _ := net.ParseCIDR("127.0.0.1/32")
	h := newHandler(sdk.ConnectorInfo{ServiceIdentifier: "homematic-local", InstanceID: "synthetic", BackendURL: mock.URL, RuntimeToken: "synthetic-runtime"}, []*net.IPNet{exact})
	trusted, token := platformConfig(cfg, active())
	s := newPSMControlSession(context.Background(), h, "platform-id", token, c, trusted)
	if s == nil {
		t.Fatal("missing control session")
	}
	t.Cleanup(s.Close)
	s.vendor = func(ctx context.Context, want bool, auth func(context.Context) error) error {
		if mode.Load() == 6 {
			mode.Store(3)
		}
		if e := auth(ctx); e != nil {
			return e
		}
		writes.Add(1)
		return nil
	}
	return s, &mode, &calls, &writes
}
func TestControlBindingAndFreshAuth(t *testing.T) {
	s, mode, calls, writes := mockControlSession(t)
	var events []string
	ack := func(id string, ok bool) { events = append(events, fmt.Sprintf("%s:%t", id, ok)) }
	send := func(id string) { s.process(cmdPrefix+s.number+"/"+id, []byte(validPower), false, ack) }
	send("first")
	send("first")
	if writes.Load() != 1 || calls.Load() != 2 || len(events) != 1 || events[0] != "first:true" {
		t.Fatal(writes.Load(), calls.Load(), events)
	}
	s.process(cmdPrefix+"other/invalid", []byte(validPower), false, ack)
	s.process(cmdPrefix+s.number+"/retained", []byte(validPower), true, ack)
	s.process(cmdPrefix+s.number+"/slash/id", []byte(validPower), false, ack)
	if len(events) != 1 || writes.Load() != 1 {
		t.Fatal("bad topic, retained delivered")
	}
	for _, i := range []int32{1, 2, 3, 5, 6, 7, 4} {
		mode.Store(i)
		send(fmt.Sprintf("negative%d", i))
	}
	if writes.Load() != 1 || len(events) != 8 {
		t.Fatal(writes.Load(), events)
	}
	for _, e := range events[1:] {
		if !strings.HasSuffix(e, ":false") {
			t.Fatal(e)
		}
	}
	mode.Store(0)
	s.Close()
	send("after-delete")
	if writes.Load() != 1 || len(events) != 8 {
		t.Fatal("closed binding command")
	}
}
func TestLocalScopedMQTTControlIngress(t *testing.T) {
	s, _, _, writes := mockControlSession(t)
	mos, e := exec.LookPath("mosquitto")
	if e != nil {
		t.Skip("mosquitto unavailable")
	}
	pass, e := exec.LookPath("mosquitto_passwd")
	if e != nil {
		t.Skip("mosquitto_passwd unavailable")
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	addr := l.Addr().String()
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	tmp := t.TempDir()
	pw := filepath.Join(tmp, "pw")
	acl := filepath.Join(tmp, "acl")
	conf := filepath.Join(tmp, "mosquitto.conf")
	for i, user := range []string{"platform", "test-voucher", "other-voucher"} {
		args := []string{"-b", pw, user, "fixture-password"}
		if i == 0 {
			args = append([]string{"-c"}, args...)
		}
		if out, e := exec.Command(pass, args...).CombinedOutput(); e != nil {
			t.Fatalf("synthetic broker setup: %s %v", out, e)
		}
	}
	aclData := "user platform\ntopic write " + s.Topic() + "\ntopic read devices/command/response/+\nuser test-voucher\ntopic read " + s.Topic() + "\ntopic write devices/command/response/+\nuser other-voucher\ntopic read " + cmdPrefix + "other-number/+\n"
	if e = os.WriteFile(acl, []byte(aclData), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(conf, []byte(fmt.Sprintf("listener %d 127.0.0.1\nallow_anonymous false\npersistence false\npassword_file %s\nacl_file %s\n", port, pw, acl)), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	proc := exec.CommandContext(ctx, mos, "-c", conf)
	if e = proc.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { cancel(); _ = proc.Wait() }()
	until := time.Now().Add(5 * time.Second)
	for {
		conn, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if e == nil {
			conn.Close()
			break
		}
		if time.Now().After(until) {
			t.Fatal("broker failed")
		}
		time.Sleep(25 * time.Millisecond)
	}
	conn := func(user string) mqtt.Client {
		t.Helper()
		cl := mqtt.NewClient(mqtt.NewClientOptions().AddBroker("tcp://" + addr).SetClientID(user).SetUsername(user).SetPassword("fixture-password").SetCleanSession(true).SetAutoReconnect(false).SetOrderMatters(false))
		tok := cl.Connect()
		if !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
			t.Fatal("broker connection failed")
		}
		return cl
	}
	target, platform, other := conn("test-voucher"), conn("platform"), conn("other-voucher")
	defer target.Disconnect(100)
	defer platform.Disconnect(100)
	defer other.Disconnect(100)
	responses := make(chan string, 8)
	ack := platform.Subscribe("devices/command/response/+", 1, func(_ mqtt.Client, m mqtt.Message) { responses <- m.Topic() + " " + string(m.Payload()) })
	if !ack.WaitTimeout(3*time.Second) || ack.Error() != nil {
		t.Fatal("ack subscribe")
	}
	s.Subscribe(target)
	send := func(client mqtt.Client, topic string, retained bool) {
		t.Helper()
		tok := client.Publish(topic, 1, retained, validPower)
		if !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
			t.Fatal("publish")
		}
	}
	send(other, cmdPrefix+s.number+"/unauthorized", false)
	send(platform, cmdPrefix+s.number+"/allowed", false)
	select {
	case got := <-responses:
		if got != `devices/command/response/allowed {"result":0}` {
			t.Fatal(got)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("missing ACK")
	}
	send(platform, cmdPrefix+s.number+"/allowed", false)
	select {
	case got := <-responses:
		t.Fatalf("unexpected ACK %s", got)
	case <-time.After(300 * time.Millisecond):
	}
	if writes.Load() != 1 {
		t.Fatal("unauthorized or duplicate write")
	}
}

func TestControlDefaultOffAndNoVoucherAuthority(t *testing.T) {
	s, _, _, _ := mockControlSession(t)
	cfg := clone(s.cfg)
	delete(cfg, "control_enabled")
	if newPSMControlSession(context.Background(), s.h, s.id, s.token, s.c, cfg) != nil {
		t.Fatal("default enabled")
	}
	voucher := clone(s.cfg)
	voucher["_platform_device_number"] = "spoofed"
	voucher["_platform_enabled"] = "enabled"
	voucher["_platform_active"] = "active"
	got, _ := platformConfig(voucher, map[string]any{"id": s.id})
	if controlBinding(got) {
		t.Fatal("voucher forged platform control authorization")
	}
}

// The actual Paho wire result may be a denied SUBACK with nil Error(). This
// small loopback packet fixture denies once, grants the same exact filter on
// the next cycle and checks one genuine command/result over the same connection.
func TestSubscriptionDeniedThenGranted(t *testing.T) {
	s, _, _, writes := mockControlSession(t)
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	sendGranted := make(chan struct{})
	got := make(chan error, 1)
	go func() {
		conn, e := l.Accept()
		if e != nil {
			got <- e
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		packet, e := packets.ReadPacket(conn)
		if e != nil {
			got <- e
			return
		}
		if _, ok := packet.(*packets.ConnectPacket); !ok {
			got <- fmt.Errorf("expected CONNECT")
			return
		}
		ca := packets.NewControlPacket(packets.Connack).(*packets.ConnackPacket)
		if e = ca.Write(conn); e != nil {
			got <- e
			return
		}
		for _, qos := range []byte{0x80, 1} {
			packet, e = packets.ReadPacket(conn)
			if e != nil {
				got <- e
				return
			}
			sub, ok := packet.(*packets.SubscribePacket)
			if !ok || len(sub.Topics) != 1 || sub.Topics[0] != s.Topic() || len(sub.Qoss) != 1 || sub.Qoss[0] != 1 {
				got <- fmt.Errorf("unexpected scoped subscribe")
				return
			}
			ack := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
			ack.MessageID = sub.MessageID
			ack.ReturnCodes = []byte{qos}
			if e = ack.Write(conn); e != nil {
				got <- e
				return
			}
			if qos == 0x80 {
				// A denied subscription is not a capability even if a transport packet appears.
				cmd := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
				cmd.TopicName = cmdPrefix + s.number + "/denied"
				cmd.Payload = []byte(validPower)
				if e = cmd.Write(conn); e != nil {
					got <- e
					return
				}
			}
		}
		<-sendGranted
		cmd := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
		cmd.TopicName = cmdPrefix + s.number + "/allowed"
		cmd.Payload = []byte(validPower)
		if e = cmd.Write(conn); e != nil {
			got <- e
			return
		}
		packet, e = packets.ReadPacket(conn)
		if e != nil {
			got <- e
			return
		}
		result, ok := packet.(*packets.PublishPacket)
		if !ok || result.TopicName != "devices/command/response/allowed" || string(result.Payload) != "{\"result\":0}" {
			got <- fmt.Errorf("unexpected command receipt")
			return
		}
		ack := packets.NewControlPacket(packets.Puback).(*packets.PubackPacket)
		ack.MessageID = result.MessageID
		got <- ack.Write(conn)
	}()
	client := mqtt.NewClient(mqtt.NewClientOptions().AddBroker("tcp://" + l.Addr().String()).SetClientID("p019-denied-suback").SetCleanSession(true).SetAutoReconnect(false).SetOrderMatters(false))
	con := client.Connect()
	if !con.WaitTimeout(4*time.Second) || con.Error() != nil {
		t.Fatal("mock broker connect")
	}
	defer client.Disconnect(100)
	if s.Subscribe(client) || s.ctx.Err() != nil {
		t.Fatal("denial was treated as granted or permanently cancelled")
	}
	time.Sleep(100 * time.Millisecond)
	if writes.Load() != 0 {
		t.Fatal("command executed without granted subscription")
	}
	if !s.Subscribe(client) {
		t.Fatal("next-cycle retry not granted")
	}
	if !s.Subscribe(client) {
		t.Fatal("stable grant lost")
	} // no extra network SUBSCRIBE
	close(sendGranted)
	select {
	case e := <-got:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no genuine receipt")
	}
	if writes.Load() != 1 {
		t.Fatal("expected one authorized command")
	}
}

func TestControlEligibilityFixedCategories(t *testing.T) {
	s, _, _, _ := mockControlSession(t)
	if reason := controlEligibility(s.h, s.token, s.c, s.cfg); reason != "" {
		t.Fatal(reason)
	}
	for _, tc := range []struct {
		key    string
		value  any
		reason string
	}{
		{"control_enabled", false, "opt_in"},
		{"_platform_enabled", "disabled", "disabled"},
		{"_platform_active", "inactive", "inactive"},
		{"_platform_device_number", "bad/number", "number"},
	} {
		cfg := clone(s.cfg)
		cfg[tc.key] = tc.value
		if got := controlEligibility(s.h, s.token, s.c, cfg); got != tc.reason {
			t.Fatal(got)
		}
	}
	if controlEligibility(s.h, "", s.c, s.cfg) != "voucher" {
		t.Fatal("voucher")
	}
	c := s.c
	c.timeout = 11 * time.Second
	if controlEligibility(s.h, s.token, c, s.cfg) != "upstream" {
		t.Fatal("timeout")
	}
	h := newHandler(s.h.info, s.h.allow)
	h.info.RuntimeToken = ""
	if controlEligibility(h, s.token, s.c, s.cfg) != "managed_identity" {
		t.Fatal("identity")
	}
}
