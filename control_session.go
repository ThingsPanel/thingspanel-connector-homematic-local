package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

const cmdPrefix = "plugin/homematic-local/devices/command/"

var topicAtom = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

const maxCommandPayload = 1024
const maxCommandIDs = 4096

// Never expose the SDK's unauthenticated HTTP CommandHandler. Command ingress
// is only the broker-granted exact per-device topic on its existing voucher
// connection. Every write re-reads the authenticated platform binding.
type psmControlSession struct {
	ctx               context.Context
	stop              context.CancelFunc
	mu                sync.Mutex
	seenMu            sync.Mutex
	subMu             sync.Mutex
	subClient         mqtt.Client
	subGranted        bool
	seen              map[string]bool
	h                 *handler
	id, token, number string
	cfg               map[string]any
	c                 endpointConfig
	// test-only injection; production always uses setPSMRelay with system roots.
	vendor func(context.Context, bool, func(context.Context) error) error
}

func controlOptIn(cfg map[string]any) bool { on, ok := cfg["control_enabled"].(bool); return ok && on }
func controlBinding(cfg map[string]any) bool {
	return value(cfg, "_platform_enabled") == "enabled" && value(cfg, "_platform_active") == "active" && value(cfg, "_platform_tenant_id") != "" && topicAtom.MatchString(value(cfg, "_platform_device_number"))
}

// A fixed-category eligibility result is useful for a failed platform
// acceptance without exposing identities, configuration values or credentials.
func controlEligibility(h *handler, token string, c endpointConfig, cfg map[string]any) string {
	if !controlOptIn(cfg) {
		return "opt_in"
	}
	if value(cfg, "_platform_enabled") != "enabled" {
		return "disabled"
	}
	if value(cfg, "_platform_active") != "active" {
		return "inactive"
	}
	if value(cfg, "_platform_tenant_id") == "" {
		return "tenant"
	}
	if !topicAtom.MatchString(value(cfg, "_platform_device_number")) {
		return "number"
	}
	if h.info.BackendURL == "" || h.info.RuntimeToken == "" || h.info.ServiceIdentifier != "homematic-local" {
		return "managed_identity"
	}
	if token == "" {
		return "voucher"
	}
	if c.timeout > 10*time.Second || validateControlEndpoint(c, h.allow) != nil {
		return "upstream"
	}
	return ""
}
func newPSMControlSession(ctx context.Context, h *handler, id, token string, c endpointConfig, cfg map[string]any) *psmControlSession {
	if reason := controlEligibility(h, token, c, cfg); reason != "" {
		// Fixed rejection category only for explicitly requested controls.
		if controlOptIn(cfg) || c.control {
			slog.Warn("P019 control entitlement rejected " + reason)
		}
		return nil
	}
	slog.Info("P019 control entitlement ready")
	ctx, stop := context.WithCancel(ctx)
	s := &psmControlSession{ctx: ctx, stop: stop, h: h, id: id, token: token, number: value(cfg, "_platform_device_number"), cfg: clone(cfg), c: c, seen: map[string]bool{}}
	s.vendor = func(ctx context.Context, want bool, auth func(context.Context) error) error {
		return setPSMRelay(ctx, c, h.allow, want, nil, auth)
	}
	return s
}
func (s *psmControlSession) Close() {
	if s == nil {
		return
	}
	s.stop()
	s.mu.Lock()
	s.mu.Unlock()
}
func (s *psmControlSession) Topic() string { return cmdPrefix + s.number + "/+" }
func (s *psmControlSession) fresh(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, e := sdk.NewPlatformClient(s.h.info, nil).ServiceAccessList(ctx)
	if e != nil {
		if sdk.IsAuthFailure(e) {
			s.stop()
		}
		return errors.New("managed authorization unavailable")
	}
	var accesses []map[string]any
	if json.Unmarshal(raw, &accesses) != nil {
		return errors.New("invalid managed authorization")
	}
	count := 0
	for _, a := range accesses {
		voucher := parseMap(a["voucher"])
		devices, _ := a["devices"].([]any)
		for _, item := range devices {
			d, _ := item.(map[string]any)
			if value(d, "id") != s.id {
				continue
			}
			count++
			if count != 1 {
				return errors.New("duplicate device binding")
			}
			cfg, tok := platformConfig(voucher, d)
			// Exact original access voucher and independently authenticated identity,
			// state, platform number and per-device voucher, not a command-supplied ID.
			if tok != s.token || !sameConfig(s.cfg, cfg) || !controlOptIn(cfg) || !controlBinding(cfg) {
				return errors.New("binding revoked or changed")
			}
		}
	}
	if count != 1 {
		return errors.New("binding revoked")
	}
	return nil
}
func parsePowerCommand(payload []byte) (bool, error) {
	bad := errors.New("unsupported power command")
	if len(payload) > maxCommandPayload {
		return false, bad
	}
	d := json.NewDecoder(bytes.NewReader(payload))
	// Exactly method, params.value. Reject duplicates, unknown fields and
	// trailing data (json.Unmarshal alone would accept duplicate keys).
	toks := func(want json.Delim) bool { t, e := d.Token(); return e == nil && t == want }
	if !toks('{') {
		return false, bad
	}
	keys := map[string]bool{}
	var got bool
	for d.More() {
		t, e := d.Token()
		k, ok := t.(string)
		if e != nil || !ok || keys[k] {
			return false, bad
		}
		keys[k] = true
		switch k {
		case "method":
			t, e = d.Token()
			if e != nil || t != "set_power" {
				return false, bad
			}
		case "params":
			if !toks('{') {
				return false, bad
			}
			t, e = d.Token()
			if e != nil || t != "value" {
				return false, bad
			}
			t, e = d.Token()
			b, ok := t.(bool)
			if e != nil || !ok || d.More() || !toks('}') {
				return false, bad
			}
			got = b
		default:
			return false, bad
		}
	}
	if !keys["method"] || !keys["params"] || !toks('}') {
		return false, bad
	}
	if _, e := d.Token(); e != io.EOF {
		return false, bad
	}
	return got, nil
}
func (s *psmControlSession) process(topic string, payload []byte, retained bool, ack func(string, bool)) {
	if retained || s.ctx.Err() != nil {
		return
	}
	base := cmdPrefix + s.number + "/"
	if !strings.HasPrefix(topic, base) {
		return
	}
	id := strings.TrimPrefix(topic, base)
	if !topicAtom.MatchString(id) {
		return
	}
	// Deduplicate before lock acquisition so retransmission of the active
	// command cannot publish a premature failure. Busy distinct IDs fail once.
	s.seenMu.Lock()
	if s.seen[id] {
		s.seenMu.Unlock()
		return
	}
	if len(s.seen) >= maxCommandIDs {
		s.seenMu.Unlock()
		ack(id, false)
		return
	}
	s.seen[id] = true
	s.seenMu.Unlock()
	// No command queue and no automatic retries.
	if !s.mu.TryLock() {
		ack(id, false)
		return
	}
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return
	}

	want, e := parsePowerCommand(payload)
	if e != nil {
		slog.Info("P019 control command invalid")
		ack(id, false)
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
	defer cancel()
	if s.fresh(ctx) != nil {
		slog.Warn("P019 control managed authorization rejected")
		ack(id, false)
		return
	}
	e = s.vendor(ctx, want, s.fresh)
	if e != nil {
		slog.Warn("P019 control vendor operation unconfirmed")
	} else {
		slog.Info("P019 control vendor output independently confirmed")
	}
	if s.ctx.Err() != nil {
		return
	}
	ack(id, e == nil)
}

// A broken publish invalidates only that connection's grant. The session
// remains available for a fresh broker-authorized subscription next poll.
func (s *psmControlSession) invalidate(client mqtt.Client) {
	if s == nil {
		return
	}
	s.subMu.Lock()
	defer s.subMu.Unlock()
	if s.subClient == client {
		s.subGranted = false
		s.subClient = nil
	}
}
func (s *psmControlSession) Handle(client mqtt.Client, msg mqtt.Message) {
	s.subMu.Lock()
	ready := s.subGranted && s.subClient == client
	s.subMu.Unlock()
	if !ready || !client.IsConnectionOpen() || s.ctx.Err() != nil {
		return
	}
	slog.Info("P019 control scoped message received")
	s.process(msg.Topic(), msg.Payload(), msg.Retained(), func(id string, ok bool) {
		payload := `{"result":1,"errcode":"not_confirmed"}`
		if ok {
			payload = `{"result":0}`
		}
		if s.ctx.Err() != nil {
			return
		}
		t := client.Publish("devices/command/response/"+id, 1, false, payload)
		if !t.WaitTimeout(3*time.Second) || t.Error() != nil {
			slog.Warn("P019 control receipt publish unavailable")
			return
		}
		if ok {
			slog.Info("P019 control receipt success published")
		} else {
			slog.Info("P019 control receipt failure published")
		}
	})
}
func (s *psmControlSession) Subscribe(client mqtt.Client) bool {
	if s == nil || s.ctx.Err() != nil || client == nil || !client.IsConnected() {
		return false
	}
	s.subMu.Lock()
	defer s.subMu.Unlock()
	if s.subGranted && s.subClient == client {
		return true
	}
	s.subClient = client
	s.subGranted = false
	t := client.Subscribe(s.Topic(), 1, s.Handle)
	if !t.WaitTimeout(4*time.Second) || t.Error() != nil {
		slog.Warn("P019 control scoped subscription unavailable")
		return false
	}
	// Paho may report nil Token.Error even if SUBACK denies this filter.
	// Retry the exact filter next telemetry cycle rather than cancel the
	// binding before the official broker scope refresh has caught up.
	sub, ok := t.(*mqtt.SubscribeToken)
	if !ok || !controlSubscriptionGranted(s.Topic(), sub.Result()) {
		slog.Warn("P019 control scoped subscription denied")
		return false
	}
	if s.ctx.Err() != nil {
		return false
	}
	s.subGranted = true
	slog.Info("P019 control scoped subscription granted")
	return true
}
func controlSubscriptionGranted(filter string, result map[string]byte) bool {
	qos, ok := result[filter]
	return ok && len(result) == 1 && qos == 1
}
