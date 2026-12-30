package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyReadFixture(t *testing.T) {
	p := filepath.Join(t.TempDir(), "phase.json")
	if err := os.WriteFile(p, []byte(`{"phase":"baseline"}`), 0600); err != nil {
		t.Fatal(err)
	}
	h := serve("bidcos-pmsw1", p)
	send := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		r.SetBasicAuth("fixture-user", "fixture-password")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	// independently authored vendor request shape, only read operations.
	for _, x := range []struct{ ch, field string }{{"2", "<name>POWER</name>"}, {"1", "<name>STATE</name>"}} {
		body := `<?xml version="1.0"?><methodCall><methodName>getParamset</methodName><params><param><value><string>LEQ1234567:` + x.ch + `</string></value></param><param><value><string>VALUES</string></value></param></params></methodCall>`
		w := send(body)
		if w.Code != 200 || !strings.Contains(w.Body.String(), x.field) {
			t.Fatal(w.Code)
		}
		wrong := send(strings.ReplaceAll(body, "getParamset", "setValue"))
		if wrong.Code != 400 {
			t.Fatal("unexpected mutation accepted")
		}
	}
}
