package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestControlFixtureIndependentReadback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.json")
	c := newControlFixture(path)
	call := func(method string, params string) (int, string) {
		t.Helper()
		req := httptest.NewRequest("POST", "/", strings.NewReader("<methodCall><methodName>"+method+"</methodName><params>"+params+"</params></methodCall>"))
		req.SetBasicAuth("fixture-user", "fixture-password")
		r := httptest.NewRecorder()
		c.ServeHTTP(r, req)
		return r.Code, r.Body.String()
	}
	p := func(s string) string { return "<param><value><string>" + s + "</string></value></param>" }
	b := "<param><value><boolean>1</boolean></value></param>"
	if code, _ := call("setValue", p(fixtureSerial+":2")+p("STATE")+b); code != 400 {
		t.Fatal("wrong channel accepted")
	}
	if code, _ := call("setValue", p(fixtureSerial+":3")+p("STATE")+b); code != 200 {
		t.Fatal("valid fixture rejected")
	}
	// A normal monitor read does not count as an independent command readback.
	if code, body := call("getParamset", p(fixtureSerial+":2")+p("VALUES")); code != 200 || !strings.Contains(body, "<boolean>1</boolean>") {
		t.Fatal("monitor")
	}
	if c.Readbacks != 0 {
		t.Fatal("false readback count")
	}
	if code, body := call("getValue", p(fixtureSerial+":2")+p("STATE")); code != 200 || !strings.Contains(body, "<boolean>1</boolean>") {
		t.Fatal("independent output readback")
	}
	got, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var result struct {
		State       bool   `json:"state"`
		Writes      int    `json:"writes"`
		Readbacks   int    `json:"readbacks"`
		LastAddress string `json:"last_address"`
	}
	if json.Unmarshal(got, &result) != nil || !result.State || result.Writes != 1 || result.Readbacks != 1 || result.LastAddress != fixtureSerial+":3" {
		t.Fatal("fixture evidence incorrect")
	}
}
