package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"bytes"
	"io"
	"net/http"
)

type endpointConfig struct {
	host, addr, user, password, scheme, profile, device string
	meter, switchch, statech                            int
	port                                                int
	control                                             bool
	timeout, interval                                   time.Duration
}

func numeric(m map[string]any, k string, def, min, max int) (int, error) {
	raw, ok := m[k]
	if !ok || raw == nil || raw == "" {
		return def, nil
	}
	var n int
	switch x := raw.(type) {
	case float64:
		n = int(x)
		if float64(n) != x {
			return 0, fmt.Errorf("%s must be integer", k)
		}
	case int:
		n = x
	case string:
		var err error
		n, err = strconv.Atoi(x)
		if err != nil {
			return 0, fmt.Errorf("%s must be integer", k)
		}
	default:
		return 0, fmt.Errorf("%s must be integer", k)
	}
	if n < min || n > max {
		return 0, fmt.Errorf("%s outside range", k)
	}
	return n, nil
}
func parseConfig(v map[string]any) (endpointConfig, error) {
	c := endpointConfig{host: strings.ToLower(strings.Trim(value(v, "host"), "[]")), scheme: value(v, "scheme"), profile: value(v, "profile"), device: value(v, "device"), user: value(v, "user"), switchch: -1, statech: -1}
	c.password, _ = v["password"].(string)
	if c.scheme == "" {
		c.scheme = "http"
	}
	if c.scheme != "http" && c.scheme != "https" {
		return c, errors.New("invalid scheme")
	}
	if c.host == "" || strings.ContainsAny(c.host, "/\\@?#% \r\n\t") || (strings.Contains(c.host, ":") && net.ParseIP(c.host) == nil) {
		return c, errors.New("host must be hostname or IP")
	}
	if c.profile != "grid" && c.profile != "plug" {
		return c, errors.New("profile must be grid or plug")
	}
	if !devicePattern.MatchString(c.device) || (c.user == "") != (c.password == "") || len(c.user) > 128 || len(c.password) > 512 || strings.ContainsAny(c.user+c.password, "\r\n\x00") || strings.Contains(c.user, ":") {
		return c, errors.New("invalid device address or credentials")
	}
	def := 2010
	if c.profile == "grid" {
		def = 2001
	}
	var e error
	c.port, e = numeric(v, "port", def, 1, 65535)
	if e != nil {
		return c, e
	}
	c.meter, e = numeric(v, "meterchannel", -1, 0, 255)
	if e != nil || c.meter < 0 {
		return c, errors.New("meterchannel required")
	}
	c.switchch, e = numeric(v, "switchchannel", -1, 0, 255)
	if e != nil {
		return c, e
	}
	// Optional independent feedback channel; absent retains the exact legacy
	// non-control read via switchchannel. Never infer a channel from opt-in.
	c.statech, e = numeric(v, "statechannel", -1, 0, 255)
	if e != nil {
		return c, e
	}
	t, e := numeric(v, "timeout_seconds", 10, 1, 60)
	if e != nil {
		return c, e
	}
	i, e := numeric(v, "interval_seconds", 30, 1, 3600)
	if e != nil {
		return c, e
	}
	c.timeout = time.Duration(t) * time.Second
	c.interval = time.Duration(i) * time.Second
	if raw, exists := v["control_enabled"]; exists {
		b, ok := raw.(bool)
		if !ok {
			return c, errors.New("control_enabled must be boolean")
		}
		c.control = b
		if b && (c.profile != "plug" || c.meter != 6 || c.switchch != 3 || c.statech != 2 || c.scheme != "https" || !psmSerial.MatchString(c.device) || c.user == "" || c.password == "" || c.timeout > 10*time.Second) {
			return c, errors.New("control requires exact HmIP-PSM configuration")
		}
	}
	c.addr = net.JoinHostPort(c.host, strconv.Itoa(c.port))
	return c, nil
}
func parseCIDRs(raw string, managed bool) ([]*net.IPNet, error) {
	if strings.TrimSpace(raw) == "" {
		if managed {
			return nil, errors.New("HOMEMATIC_ALLOWED_CIDRS required in managed mode")
		}
		raw = "127.0.0.0/8,::1/128"
	}
	var out []*net.IPNet
	for _, item := range strings.Split(raw, ",") {
		_, n, e := net.ParseCIDR(strings.TrimSpace(item))
		if e != nil {
			return nil, errors.New("invalid HOMEMATIC_ALLOWED_CIDRS")
		}
		ones, _ := n.Mask.Size()
		if ones == 0 {
			return nil, errors.New("allowlist /0 forbidden")
		}
		out = append(out, n)
	}
	return out, nil
}
func permitted(ip net.IP, allow []*net.IPNet) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, n := range allow {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
func dialAllowed(ctx context.Context, network, address string, allow []*net.IPNet) (net.Conn, error) {
	host, port, e := net.SplitHostPort(address)
	if e != nil {
		return nil, errors.New("invalid upstream address")
	}
	ips, e := net.DefaultResolver.LookupIPAddr(ctx, host)
	if e != nil || len(ips) == 0 {
		return nil, errors.New("upstream DNS failed")
	}
	// Reject mixed DNS response rather than choosing a possibly unsafe endpoint.
	for _, ip := range ips {
		if !permitted(ip.IP, allow) {
			return nil, errors.New("upstream address outside operator allowlist")
		}
	}
	d := net.Dialer{}
	var last error
	for _, ip := range ips {
		conn, e := d.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
		if e == nil {
			return conn, nil
		}
		last = e
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	_ = last
	return nil, errors.New("upstream connection failed")
}

func collect(ctx context.Context, c endpointConfig, allow []*net.IPNet, testRoots ...*x509.CertPool) (sample, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, n, a string) (net.Conn, error) { return dialAllowed(ctx, n, a, allow) }}
	if len(testRoots) > 0 {
		tr.TLSClientConfig = &tls.Config{RootCAs: testRoots[0], MinVersion: tls.VersionTLS12}
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: c.timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	u := url.URL{Scheme: c.scheme, Host: c.addr, Path: "/"}
	request := func(ch int) (map[string]rpcValue, error) {
		body, e := readRequest(c.device, ch)
		if e != nil {
			return nil, e
		}
		req, e := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
		if e != nil {
			return nil, errors.New("invalid fixed request")
		}
		req.Header.Set("Content-Type", "text/xml")
		if c.user != "" {
			req.SetBasicAuth(c.user, c.password)
		}
		resp, e := client.Do(req)
		if e != nil {
			return nil, errors.New("CCU read failed")
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, errors.New("CCU refused read")
		}
		b, e := io.ReadAll(io.LimitReader(resp.Body, maxFrame+1))
		if e != nil || len(b) > maxFrame {
			return nil, errors.New("response incomplete or oversized")
		}
		return parseFrame(b)
	}
	raw, e := request(c.meter)
	if e != nil {
		return sample{}, e
	}
	values, e := mapMeter(raw, c.profile)
	if e != nil {
		return sample{}, e
	}
	readChannel := c.statech
	if readChannel < 0 {
		readChannel = c.switchch
	}
	if readChannel >= 0 {
		sw, e := request(readChannel)
		if e != nil {
			return sample{}, e
		}
		v, ok := sw["STATE"]
		if !ok || v.kind != "boolean" {
			return sample{}, errors.New("missing or invalid switch read")
		}
		values["relay_on"] = v.b
	}
	return sample{remoteID: endpointID(c), observed: time.Now().UTC(), values: values}, nil
}
