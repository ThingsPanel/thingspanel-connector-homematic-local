package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const maxFrame = 128 * 1024

type sample struct {
	remoteID string
	observed time.Time
	values   map[string]any
}

var devicePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func endpointID(c endpointConfig) string {
	h := sha256.Sum256([]byte(c.addr + "\x00" + strings.ToUpper(c.device) + ":" + strconv.Itoa(c.meter)))
	return "hm-" + hex.EncodeToString(h[:16])
}
func readRequest(device string, ch int) ([]byte, error) {
	if !devicePattern.MatchString(device) || ch < 0 || ch > 255 {
		return nil, errors.New("invalid channel")
	}
	// Fixed native CCU getParamset(address, VALUES); no caller-supplied method or XML.
	return []byte(fmt.Sprintf(`<?xml version="1.0"?><methodCall><methodName>getParamset</methodName><params><param><value><string>%s:%d</string></value></param><param><value><string>VALUES</string></value></param></params></methodCall>`, device, ch)), nil
}

type rpcValue struct {
	kind string
	n    float64
	b    bool
}

func parseFrame(b []byte) (map[string]rpcValue, error) {
	invalid := errors.New("invalid CCU XML-RPC response")
	if len(b) > maxFrame || bytes.Contains(bytes.ToUpper(b), []byte("<!DOCTYPE")) {
		return nil, invalid
	}
	var r struct {
		XMLName xml.Name   `xml:"methodResponse"`
		Fault   []struct{} `xml:"fault"`
		Params  []struct {
			Members []struct {
				Name  string `xml:"name"`
				Value struct {
					Double []string `xml:"double"`
					I4     []string `xml:"i4"`
					Int    []string `xml:"int"`
					Bool   []string `xml:"boolean"`
				} `xml:"value"`
			} `xml:"value>struct>member"`
		} `xml:"params>param"`
	}
	d := xml.NewDecoder(bytes.NewReader(b))
	d.CharsetReader = func(enc string, input io.Reader) (io.Reader, error) {
		if strings.EqualFold(enc, "UTF-8") {
			return input, nil
		}
		if strings.EqualFold(enc, "ISO-8859-1") {
			raw, e := io.ReadAll(io.LimitReader(input, maxFrame+1))
			if e != nil || len(raw) > maxFrame {
				return nil, invalid
			}
			var s strings.Builder
			for _, c := range raw {
				s.WriteRune(rune(c))
			}
			return strings.NewReader(s.String()), nil
		}
		return nil, invalid
	}
	if d.Decode(&r) != nil || len(r.Fault) > 0 || len(r.Params) != 1 || len(r.Params[0].Members) > 1024 {
		return nil, invalid
	}
	for {
		tok, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, invalid
		}
		if ch, ok := tok.(xml.CharData); !ok || strings.TrimSpace(string(ch)) != "" {
			return nil, invalid
		}
	}
	out := map[string]rpcValue{}
	seen := map[string]bool{}
	for _, m := range r.Params[0].Members {
		if m.Name == "" || seen[m.Name] {
			return nil, invalid
		}
		seen[m.Name] = true
		v := m.Value
		n := len(v.Double) + len(v.I4) + len(v.Int) + len(v.Bool)
		if n == 0 {
			continue
		}
		if n != 1 {
			return nil, invalid
		}
		if len(v.Bool) == 1 {
			if v.Bool[0] != "0" && v.Bool[0] != "1" {
				return nil, invalid
			}
			out[m.Name] = rpcValue{kind: "boolean", b: v.Bool[0] == "1"}
			continue
		}
		var f float64
		var e error
		if len(v.Double) == 1 {
			f, e = strconv.ParseFloat(strings.TrimSpace(v.Double[0]), 64)
		} else {
			a := v.I4
			if len(a) == 0 {
				a = v.Int
			}
			var i int64
			i, e = strconv.ParseInt(strings.TrimSpace(a[0]), 10, 32)
			f = float64(i)
		}
		if e != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, invalid
		}
		out[m.Name] = rpcValue{kind: "number", n: f}
	}
	return out, nil
}
func mapMeter(raw map[string]rpcValue, profile string) (map[string]any, error) {
	out := map[string]any{}
	p, e := "POWER", "ENERGY_COUNTER"
	escale := 0.001
	if profile == "grid" {
		p, e = "IEC_POWER", "IEC_ENERGY_COUNTER"
		escale = 1
	}
	for _, f := range []struct {
		in, out  string
		scale    float64
		required bool
	}{{p, "power_w", 1, true}, {e, "energy_kwh", escale, true}} {
		v, ok := raw[f.in]
		if !ok || v.kind != "number" {
			return nil, errors.New("required meter field absent or invalid")
		}
		out[f.out] = v.n * f.scale
	}
	if profile == "plug" {
		for _, f := range []struct {
			in, out string
			scale   float64
		}{{"CURRENT", "current_a", 0.001}, {"VOLTAGE", "voltage_v", 1}, {"FREQUENCY", "frequency_hz", 1}} {
			if v, ok := raw[f.in]; ok {
				if v.kind != "number" {
					return nil, errors.New("invalid optional meter field")
				}
				out[f.out] = v.n * f.scale
			}
		}
	}
	return out, nil
}
