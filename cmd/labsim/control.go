package main

// Entirely synthetic TLS HmIP-PSM fixture. Independent channel-2 output
// readback is not the channel-3 desired state. Only exact requests from the
// acceptance candidate can mutate this in-memory fixture.
import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

const fixtureSerial = "00000000000001"

type controlFixture struct {
	mu            sync.Mutex
	State         bool   `json:"state"`
	Writes        int    `json:"writes"`
	Readbacks     int    `json:"readbacks"`
	LastMethod    string `json:"last_method"`
	LastAddress   string `json:"last_address"`
	LastParameter string `json:"last_parameter"`
	path          string
}

func newControlFixture(path string) *controlFixture {
	c := &controlFixture{path: path}
	if e := c.persist(); e != nil {
		panic(e)
	}
	return c
}
func (c *controlFixture) persist() error {
	data, e := json.Marshal(c)
	if e != nil {
		return e
	}
	tmp := c.path + ".tmp"
	if e = os.WriteFile(tmp, data, 0644); e != nil {
		return e
	}
	return os.Rename(tmp, c.path)
}
func responseVal(content string) string {
	return "<methodResponse><params><param><value>" + content + "</value></param></params></methodResponse>"
}
func strResponse(content string) string { return responseVal("<struct>" + content + "</struct>") }
func stateVal(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
func (c *controlFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u, p, ok := r.BasicAuth()
	if !ok || u != "fixture-user" || p != "fixture-password" {
		w.WriteHeader(401)
		return
	}
	if r.Method != "POST" || r.URL.Path != "/" {
		w.WriteHeader(400)
		return
	}
	var req struct {
		XMLName xml.Name `xml:"methodCall"`
		Method  string   `xml:"methodName"`
		Params  []struct {
			Str  string `xml:"value>string"`
			Bool string `xml:"value>boolean"`
		} `xml:"params>param"`
	}
	b, e := io.ReadAll(io.LimitReader(r.Body, 4097))
	if e != nil || len(b) > 4096 || xml.Unmarshal(b, &req) != nil || len(req.Params) == 0 {
		w.WriteHeader(400)
		return
	}
	addr := req.Params[0].Str
	c.mu.Lock()
	defer c.mu.Unlock()
	var out string
	switch req.Method {
	case "getDeviceDescription":
		if len(req.Params) == 1 {
			if addr == fixtureSerial {
				out = strResponse(member("TYPE", "string", "HmIP-PSM") + member("ADDRESS", "string", addr))
			}
			if addr == fixtureSerial+":2" || addr == fixtureSerial+":3" {
				out = strResponse(member("ADDRESS", "string", addr) + member("PARENT", "string", fixtureSerial) + member("PARENT_TYPE", "string", "HmIP-PSM") + member("INDEX", "i4", addr[len(addr)-1:]))
			}
		}
	case "getParamsetDescription":
		if len(req.Params) == 2 && req.Params[1].Str == "VALUES" && (addr == fixtureSerial+":2" || addr == fixtureSerial+":3") {
			ops := "5"
			if addr == fixtureSerial+":3" {
				ops = "7"
			}
			out = strResponse(member("STATE", "struct", member("TYPE", "string", "BOOL")+member("OPERATIONS", "i4", ops)+member("MIN", "boolean", "0")+member("MAX", "boolean", "1")))
		}
	case "getParamset":
		if len(req.Params) == 2 && req.Params[1].Str == "VALUES" {
			if addr == fixtureSerial+":6" {
				power, current := "0", "0"
				if c.State {
					power, current = "250", "2250"
				}
				out = strResponse(member("POWER", "double", power) + member("ENERGY_COUNTER", "double", "3500") + member("CURRENT", "i4", current))
			}
			if addr == fixtureSerial+":2" {
				out = strResponse(member("STATE", "boolean", stateVal(c.State)))
			}
		}
	case "setValue":
		if len(req.Params) == 3 && addr == fixtureSerial+":3" && req.Params[1].Str == "STATE" && (req.Params[2].Bool == "0" || req.Params[2].Bool == "1") {
			c.Writes++
			c.State = req.Params[2].Bool == "1"
			c.LastMethod, c.LastAddress, c.LastParameter = "setValue", addr, "STATE"
			if c.persist() != nil {
				w.WriteHeader(500)
				return
			}
			out = responseVal("<string></string>")
		}
	case "getValue":
		if len(req.Params) == 2 && addr == fixtureSerial+":2" && req.Params[1].Str == "STATE" {
			c.Readbacks++
			if c.persist() != nil {
				w.WriteHeader(500)
				return
			}
			out = responseVal("<boolean>" + stateVal(c.State) + "</boolean>")
		}
	}
	if out == "" {
		w.WriteHeader(400)
		return
	}
	fmt.Fprint(w, `<?xml version="1.0"?>`+out)
}
func runControlFixture() {
	result, cert, key := os.Getenv("P019_CONTROL_STATE"), os.Getenv("P019_CONTROL_CERT"), os.Getenv("P019_CONTROL_KEY")
	if result == "" && cert == "" && key == "" {
		return
	}
	if result == "" || cert == "" || key == "" {
		panic("incomplete control fixture config")
	}
	if filepath.Base(result) != "result.json" {
		panic("invalid fixture result")
	}
	c := newControlFixture(result)
	server := http.Server{Addr: ":42010", Handler: c}
	if e := server.ListenAndServeTLS(cert, key); e != nil {
		panic(e)
	}
}
