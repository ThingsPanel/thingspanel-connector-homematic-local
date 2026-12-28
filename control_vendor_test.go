package main

import (
	"context"
	"crypto/x509"
	"encoding/xml"
	"errors"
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

const psmFixture = "00000000000001"

func outputVal(s string) string {
	return "<methodResponse><params><param><value>" + s + "</value></param></params></methodResponse>"
}
func TestPSMControlLocalTLS(t *testing.T) {
	for _, mode := range []string{"success", "off", "wrong_channel", "wrong_state_channel", "missing_state_channel", "wrong_model", "wrong_parent", "write_denied", "wrong_type", "bad_range", "bad_ack", "fault", "mismatch", "timeout", "bad_readback", "bad_creds", "wrong_serial", "http", "bad_allow", "untrusted", "revoked_preflight"} {
		t.Run(mode, func(t *testing.T) {
			var writes, reads atomic.Int32
			var physical atomic.Bool
			if mode == "off" {
				physical.Store(true)
			}
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if u, p, ok := r.BasicAuth(); !ok || u != "fixture-user" || p != fixturePass {
					w.WriteHeader(401)
					return
				}
				if r.Method != "POST" || r.URL.Path != "/" {
					t.Error("unexpected route")
					w.WriteHeader(400)
					return
				}
				var req struct {
					Method string `xml:"methodName"`
					Params []struct {
						Str  string `xml:"value>string"`
						Bool string `xml:"value>boolean"`
					} `xml:"params>param"`
				}
				b, e := io.ReadAll(r.Body)
				if e != nil || xml.Unmarshal(b, &req) != nil || len(req.Params) < 1 {
					t.Error("bad request")
					w.WriteHeader(400)
					return
				}
				addr := req.Params[0].Str
				switch req.Method {
				case "getDeviceDescription":
					if len(req.Params) != 1 {
						t.Error("wrong parameter count")
						w.WriteHeader(400)
						return
					}
					if addr == psmFixture {
						model := "HmIP-PSM"
						if mode == "wrong_model" {
							model = "HmIP-DLD"
						}
						io.WriteString(w, response(member("TYPE", "string", model)+member("ADDRESS", "string", addr)))
						return
					}
					if addr == psmFixture+":2" || addr == psmFixture+":3" {
						parent := psmFixture
						if mode == "wrong_parent" {
							parent = "00000000000002"
						}
						io.WriteString(w, response(member("PARENT", "string", parent)+member("ADDRESS", "string", addr)+member("PARENT_TYPE", "string", "HmIP-PSM")+member("INDEX", "i4", addr[len(addr)-1:])))
						return
					}
				case "getParamsetDescription":
					if len(req.Params) == 2 && req.Params[1].Str == "VALUES" && (addr == psmFixture+":2" || addr == psmFixture+":3") {
						ops := "5"
						if addr == psmFixture+":3" {
							ops = "7"
							if mode == "write_denied" {
								ops = "5"
							}
						}
						typ := "BOOL"
						if mode == "wrong_type" {
							typ = "ACTION"
						}
						max := "1"
						if mode == "bad_range" {
							max = "0"
						}
						io.WriteString(w, response(member("STATE", "struct", member("TYPE", "string", typ)+member("OPERATIONS", "i4", ops)+member("MIN", "boolean", "0")+member("MAX", "boolean", max))))
						return
					}
				case "setValue":
					if len(req.Params) == 3 && addr == psmFixture+":3" && req.Params[1].Str == "STATE" && (req.Params[2].Bool == "0" || req.Params[2].Bool == "1") {
						writes.Add(1)
						if mode == "timeout" {
							<-r.Context().Done()
							return
						}
						if mode == "bad_ack" {
							io.WriteString(w, outputVal("<boolean>0</boolean>"))
							return
						}
						if mode == "fault" {
							io.WriteString(w, "<methodResponse><fault><value><struct/></value></fault></methodResponse>")
							return
						}
						if mode != "mismatch" {
							physical.Store(req.Params[2].Bool == "1")
						}
						io.WriteString(w, outputVal("<string></string>"))
						return
					}
				case "getParamset":
					if len(req.Params) == 2 && req.Params[1].Str == "VALUES" {
						switch addr {
						case psmFixture + ":6":
							io.WriteString(w, plugResponse())
							return
						case psmFixture + ":2":
							n := "0"
							if physical.Load() {
								n = "1"
							}
							io.WriteString(w, response(member("STATE", "boolean", n)))
							return
						}
					}
				case "getValue":
					if len(req.Params) == 2 && req.Params[1].Str == "STATE" && addr == psmFixture+":2" {
						reads.Add(1)
						s := "0"
						if physical.Load() {
							s = "1"
						}
						if mode == "bad_readback" {
							io.WriteString(w, outputVal("<int>"+s+"</int>"))
							return
						}
						io.WriteString(w, outputVal("<boolean>"+s+"</boolean>"))
						return
					}
				}
				t.Error("unexpected XML operation")
				w.WriteHeader(400)
			}))
			defer srv.Close()
			u, _ := url.Parse(srv.URL)
			p, _ := strconv.Atoi(u.Port())
			cfg := credentials(u.Hostname(), p, "plug")
			cfg["scheme"] = "https"
			cfg["device"] = psmFixture
			cfg["statechannel"] = 2
			if mode == "wrong_channel" {
				cfg["switchchannel"] = 4
			}
			if mode == "wrong_state_channel" {
				cfg["statechannel"] = 3
			}
			if mode == "missing_state_channel" {
				delete(cfg, "statechannel")
			}
			if mode == "wrong_serial" {
				cfg["device"] = "ALL_SMOKE_DETECTORS"
			}
			if mode == "http" {
				cfg["scheme"] = "http"
			}
			if mode == "bad_creds" {
				cfg["password"] = "incorrect"
			}
			c, e := parseConfig(cfg)
			if e != nil {
				t.Fatal(e)
			}
			c.timeout = time.Second
			roots := x509.NewCertPool()
			if mode != "untrusted" {
				roots.AddCert(srv.Certificate())
			}
			_, cidr, _ := net.ParseCIDR("127.0.0.1/32")
			if mode == "bad_allow" {
				_, cidr, _ = net.ParseCIDR("127.0.0.0/8")
			}
			want := mode != "off"
			if mode == "revoked_preflight" {
				e = setPSMRelay(context.Background(), c, []*net.IPNet{cidr}, want, roots, func(context.Context) error { return errors.New("revoked before write") })
			} else {
				e = setPSMRelay(context.Background(), c, []*net.IPNet{cidr}, want, roots)
			}
			success := mode == "success" || mode == "off"
			if success != (e == nil) {
				t.Fatalf("unexpected success: %v", e)
			}
			if success && (physical.Load() != want || reads.Load() != 1 || writes.Load() != 1) {
				t.Fatal("no independent physical state simulation")
			}
			if success {
				c.control = true
				sample, e := collect(context.Background(), c, []*net.IPNet{cidr}, roots)
				if e != nil || sample.values["relay_on"] != want {
					t.Fatalf("controlled monitor did not read independent output: %v", e)
				}
			}
			if strings.Contains(" wrong_channel wrong_state_channel missing_state_channel wrong_model wrong_parent write_denied wrong_type bad_range wrong_serial http bad_allow untrusted bad_creds revoked_preflight ", " "+mode+" ") && writes.Load() != 0 {
				t.Fatal("write despite rejected capability")
			}
			if strings.Contains(" bad_ack fault mismatch timeout bad_readback ", " "+mode+" ") && writes.Load() != 1 {
				t.Fatal("write retried or missing")
			}
		})
	}
}
