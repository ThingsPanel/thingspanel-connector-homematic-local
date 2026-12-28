package main

// Offline candidate of the manufacturer transport. No command callback is
// enabled here. Scope: explicitly authorized HmIP-PSM only, fixed output.
import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var psmSerial = regexp.MustCompile(`^[0-9A-Fa-f]{14}$`)
var invalidControl = errors.New("CCU control response invalid or unconfirmed")

// Controls require an IP literal with specifically authorized host CIDR,
// verified TLS and an operator-provided pair of upstream credentials.
func validateControlEndpoint(c endpointConfig, allow []*net.IPNet) error {
	if c.scheme != "https" || c.profile != "plug" || c.meter != 6 || c.switchch != 3 || c.statech != 2 ||
		c.user == "" || c.password == "" || !psmSerial.MatchString(c.device) {
		return errors.New("control requires authorized HmIP-PSM HTTPS meter/actuator/feedback 6/3/2 channels and credentials")
	}
	ip := net.ParseIP(c.host)
	if !permitted(ip, allow) {
		return errors.New("control IP outside operator allowlist")
	}
	for _, n := range allow {
		ones, bits := n.Mask.Size()
		if ones == bits && n.Contains(ip) {
			return nil
		}
	}
	return errors.New("control requires exact IP operator allowlist")
}

type rpcNode struct {
	name, text string
	children   []*rpcNode
}

// Decode strict bounded XML, rejecting duplicate top-level structures, faults,
// namespaces, DTD, directives, mixed content, excess depth or trailing XML.
func rpcTree(b []byte) (*rpcNode, error) {
	if len(b) > maxFrame || bytes.Contains(bytes.ToUpper(b), []byte("<!DOCTYPE")) {
		return nil, invalidControl
	}
	d := xml.NewDecoder(bytes.NewReader(b))
	d.CharsetReader = func(enc string, input io.Reader) (io.Reader, error) {
		if strings.EqualFold(enc, "UTF-8") {
			return input, nil
		}
		if !strings.EqualFold(enc, "ISO-8859-1") {
			return nil, invalidControl
		}
		raw, e := io.ReadAll(io.LimitReader(input, maxFrame+1))
		if e != nil || len(raw) > maxFrame {
			return nil, invalidControl
		}
		var s strings.Builder
		for _, x := range raw {
			s.WriteRune(rune(x))
		}
		return strings.NewReader(s.String()), nil
	}
	var root *rpcNode
	var stack []*rpcNode
	nodes := 0
	for {
		tok, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, invalidControl
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Space != "" || len(t.Attr) != 0 || len(stack) >= 24 || nodes >= 8192 {
				return nil, invalidControl
			}
			nodes++
			n := &rpcNode{name: t.Name.Local}
			if len(stack) == 0 {
				if root != nil {
					return nil, invalidControl
				}
				root = n
			} else {
				p := stack[len(stack)-1]
				p.children = append(p.children, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, invalidControl
			}
			n := stack[len(stack)-1]
			if n.name != t.Name.Local || (len(n.children) > 0 && strings.TrimSpace(n.text) != "") {
				return nil, invalidControl
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 0 {
				if strings.TrimSpace(string(t)) != "" {
					return nil, invalidControl
				}
			} else {
				n := stack[len(stack)-1]
				n.text += string(t)
			}
		case xml.ProcInst:
			if root != nil || t.Target != "xml" {
				return nil, invalidControl
			}
		default:
			return nil, invalidControl
		}
	}
	if len(stack) != 0 || root == nil || root.name != "methodResponse" {
		return nil, invalidControl
	}
	n := root
	for _, key := range []string{"params", "param", "value"} {
		if len(n.children) != 1 || n.children[0].name != key {
			return nil, invalidControl
		}
		n = n.children[0]
	}
	return n, nil
}
func rpcStruct(n *rpcNode) (map[string]*rpcNode, error) {
	if n == nil || n.name != "value" || len(n.children) != 1 || n.children[0].name != "struct" {
		return nil, invalidControl
	}
	out := map[string]*rpcNode{}
	for _, m := range n.children[0].children {
		if m.name != "member" || len(m.children) != 2 || m.children[0].name != "name" || m.children[1].name != "value" || len(m.children[0].children) != 0 {
			return nil, invalidControl
		}
		key := m.children[0].text
		if key == "" || out[key] != nil {
			return nil, invalidControl
		}
		out[key] = m.children[1]
	}
	return out, nil
}
func scalar(n *rpcNode, kind string) (string, bool) {
	if n == nil || n.name != "value" || len(n.children) != 1 || n.children[0].name != kind || len(n.children[0].children) != 0 {
		return "", false
	}
	return n.children[0].text, true
}
func strEq(n *rpcNode, v string) bool {
	s, ok := scalar(n, "string")
	return ok && strings.EqualFold(s, v)
}
func intValue(n *rpcNode) (int, bool) {
	s, ok := scalar(n, "int")
	if !ok {
		s, ok = scalar(n, "i4")
	}
	if !ok {
		return 0, false
	}
	i, e := strconv.Atoi(s)
	return i, e == nil
}
func boolValue(n *rpcNode) (bool, bool) {
	s, ok := scalar(n, "boolean")
	return s == "1", ok && (s == "1" || s == "0")
}
func xmlString(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return "<param><value><string>" + b.String() + "</string></value></param>"
}
func xmlBool(b bool) string {
	n := "0"
	if b {
		n = "1"
	}
	return "<param><value><boolean>" + n + "</boolean></value></param>"
}

// Only compiled internal operations can reach this call. No arbitrary XML,
// target or parameter supplied by a platform command is accepted.
func vendorCall(ctx context.Context, client *http.Client, c endpointConfig, method string, params ...string) (*rpcNode, error) {
	switch method {
	case "getDeviceDescription", "getParamsetDescription", "getValue", "setValue":
	default:
		return nil, invalidControl
	}
	body := `<?xml version="1.0"?><methodCall><methodName>` + method + `</methodName><params>` + strings.Join(params, "") + `</params></methodCall>`
	u := url.URL{Scheme: c.scheme, Host: c.addr, Path: "/"}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(body))
	if e != nil {
		return nil, invalidControl
	}
	req.Header.Set("Content-Type", "text/xml")
	req.SetBasicAuth(c.user, c.password)
	resp, e := client.Do(req)
	if e != nil {
		return nil, invalidControl
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, invalidControl
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, maxFrame+1))
	if e != nil {
		return nil, invalidControl
	}
	return rpcTree(b)
}

func verifyPSM(ctx context.Context, client *http.Client, c endpointConfig) error {
	n, e := vendorCall(ctx, client, c, "getDeviceDescription", xmlString(c.device))
	if e != nil {
		return e
	}
	root, e := rpcStruct(n)
	if e != nil || !strEq(root["TYPE"], "HmIP-PSM") || !strEq(root["ADDRESS"], c.device) {
		return invalidControl
	}
	for _, ch := range []int{2, 3} {
		addr := fmt.Sprintf("%s:%d", c.device, ch)
		n, e := vendorCall(ctx, client, c, "getDeviceDescription", xmlString(addr))
		if e != nil {
			return e
		}
		desc, e := rpcStruct(n)
		index, ok := intValue(desc["INDEX"])
		if e != nil || !ok || index != ch || !strEq(desc["ADDRESS"], addr) || !strEq(desc["PARENT"], c.device) || !strEq(desc["PARENT_TYPE"], "HmIP-PSM") {
			return invalidControl
		}
		n, e = vendorCall(ctx, client, c, "getParamsetDescription", xmlString(addr), xmlString("VALUES"))
		if e != nil {
			return e
		}
		params, e := rpcStruct(n)
		if e != nil {
			return invalidControl
		}
		state, e := rpcStruct(params["STATE"])
		if e != nil || !strEq(state["TYPE"], "BOOL") {
			return invalidControl
		}
		ops, ok := intValue(state["OPERATIONS"])
		if !ok || ops < 0 || ops > 7 || ops&1 == 0 || (ch == 3 && ops&2 == 0) || (ch == 2 && ops&2 != 0) {
			return invalidControl
		}
		min, mok := boolValue(state["MIN"])
		max, xok := boolValue(state["MAX"])
		if !mok || !xok || min || !max {
			return invalidControl
		}
	}
	return nil
}

// setPSMRelay performs exactly one setValue and verifies a separately read output
// status channel (2), not the desired state channel (3). Missing/mismatching
// readback, unexpected ACK, HTTP errors and timeouts are unconfirmed; no retries.
// roots is nil in production, injectable only for local TLS simulator tests.
func setPSMRelay(ctx context.Context, c endpointConfig, allow []*net.IPNet, want bool, roots *x509.CertPool, authorize ...func(context.Context) error) error {
	if e := validateControlEndpoint(c, allow); e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, DialContext: func(ctx context.Context, n, a string) (net.Conn, error) { return dialAllowed(ctx, n, a, allow) }}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: c.timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if e := verifyPSM(ctx, client, c); e != nil {
		return e
	}
	if len(authorize) > 0 {
		if authorize[0] == nil || authorize[0](ctx) != nil {
			return errors.New("authorization no longer valid")
		}
	}
	if ctx.Err() != nil {
		return invalidControl
	}
	addr := c.device + ":3"
	n, e := vendorCall(ctx, client, c, "setValue", xmlString(addr), xmlString("STATE"), xmlBool(want))
	if e != nil {
		return e
	}
	// Official API returns void: accept only empty XML-RPC value or explicitly
	// empty string. Other firmware representations remain unconfirmed.
	if !(len(n.children) == 0 && strings.TrimSpace(n.text) == "") && !strEq(n, "") {
		return invalidControl
	}
	n, e = vendorCall(ctx, client, c, "getValue", xmlString(c.device+":2"), xmlString("STATE"))
	if e != nil {
		return e
	}
	got, ok := boolValue(n)
	if !ok || got != want {
		return invalidControl
	}
	return nil
}
