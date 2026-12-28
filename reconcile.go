package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"time"

	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func startReconciliation(ctx context.Context, platform *sdk.PlatformClient, h *handler) {
	if h.info.BackendURL == "" {
		slog.Warn("binding reconciliation disabled: THINGSPANEL_BACKEND_URL is empty")
		return
	}
	interval := 60 * time.Second
	if raw := strings.TrimSpace(getenv("SERVICE_SYNC_INTERVAL")); raw != "" {
		if d, e := time.ParseDuration(raw); e == nil && d >= 5*time.Second {
			interval = d
		}
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := reconcileOnce(ctx, platform, h); err != nil {
			if sdk.IsAuthFailure(err) {
				slog.Error("reconciliation stopped: managed runtime identity rejected")
				h.clearBindings()
				return
			}
			slog.Warn("binding reconciliation failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-h.reconcile:
		}
	}
}

func reconcileOnce(ctx context.Context, platform *sdk.PlatformClient, h *handler) error {
	raw, err := platform.ServiceAccessList(ctx)
	if err != nil {
		return err
	}
	var accesses []map[string]any
	if len(raw) > 0 && string(raw) != "null" {
		if err = json.Unmarshal(raw, &accesses); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	current, tokens := h.snapshot()
	for _, access := range accesses {
		voucher := parseMap(access["voucher"])
		devices, _ := access["devices"].([]any)
		for _, item := range devices {
			dev, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id, _ := dev["id"].(string)
			if id == "" {
				continue
			}
			cfg, token := platformConfig(voucher, dev)
			if old, ok := current[id]; !ok || tokens[id] != token {
				err = h.replace(id, token, cfg)
			} else if !sameConfig(old, cfg) {
				err = h.replace(id, token, cfg)
			} else {
				err = nil
			}
			if err != nil {
				slog.Warn("could not apply binding")
				continue
			}
			seen[id] = true
		}
	}
	for id := range current {
		if !seen[id] {
			_ = h.OnDeviceDelete(ctx, sdk.DeviceDeleteRequest{DeviceID: id})
		}
	}
	return nil
}

func parseMap(v any) map[string]any {
	out := map[string]any{}
	switch x := v.(type) {
	case string:
		_ = json.Unmarshal([]byte(x), &out)
	case map[string]any:
		for k, v := range x {
			out[k] = v
		}
	}
	return out
}
func sameConfig(a, b map[string]any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
func getenv(k string) string { return strings.TrimSpace(os.Getenv(k)) }

// Trust only identity and state returned by authenticated service/access/list;
// voucher/protocol payloads cannot forge command target or enable status.
func platformConfig(voucher map[string]any, dev map[string]any) (map[string]any, string) {
	cfg := clone(voucher)
	if cfg == nil {
		cfg = map[string]any{}
	}
	for _, key := range []string{"_platform_device_number", "_platform_enabled", "_platform_active", "_platform_tenant_id", "device_number", "control_enabled"} {
		delete(cfg, key)
	}
	protocol := parseMap(dev["protocol_config"])
	cfg["remote_id"] = protocol["remote_id"]
	// Only exact per-device protocol opt-in from authenticated managed list.
	if protocol["control_enabled"] == true {
		cfg["control_enabled"] = true
	}
	if n := value(protocol, "device_number"); n != "" {
		cfg["device_number"] = n
	}
	cfg["_platform_device_number"] = value(dev, "device_number")
	cfg["_platform_enabled"] = value(dev, "is_enabled")
	cfg["_platform_active"] = value(dev, "activate_flag")
	cfg["_platform_tenant_id"] = value(dev, "tenant_id")
	token, _ := parseMap(dev["voucher"])["username"].(string)
	return cfg, token
}
