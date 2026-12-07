package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/itsjeremyjohnson/alexa-cli/internal/cli"
)

// TestMutatingCommandUnderTheSmokeEnvironmentExits2 runs a destructive
// command with exactly the environment smokecheck adds: it must be refused
// before any request.
func TestMutatingCommandUnderTheSmokeEnvironmentExits2(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	env := map[string]string{}
	for _, kv := range Env {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	for _, args := range [][]string{
		{"groups", "delete", "Kitchen", "--yes"},
		{"devices", "rename", "Lamp", "Desk Lamp"},
		{"devices", "discover"},
	} {
		var out, errb bytes.Buffer
		argv := append([]string{"--base-url", srv.URL, "--cookie", "csrf=tok"}, args...)
		code := cli.Run(argv, strings.NewReader(""), &out, &errb, func(k string) string { return env[k] })
		if code != 2 || !strings.HasPrefix(errb.String(), "alexa: read-only mode") {
			t.Errorf("%v: code=%d stderr=%q", args, code, errb.String())
		}
	}
	if hits.Load() != 0 {
		t.Errorf("sent %d requests", hits.Load())
	}
}

func TestValidateRejectsRecordsWithoutIDOrName(t *testing.T) {
	c := check{name: "groups list", list: "groups"}
	for _, tc := range []struct {
		body string
		n    int
		err  string
	}{
		{`{"schema":1,"groups":[{"id":"g1","name":"Kitchen"},{"id":"g2","name":"Den"}]}`, 2, ""},
		{`{"schema":1,"groups":[{"id":"g1","name":""}]}`, 0, "record 0 has an empty id or name"},
		{`{"schema":2,"groups":[]}`, 0, `"schema" is not 1`},
		{`[]`, 0, "output is not a JSON object: json: cannot unmarshal array into Go value of type map[string]interface {}"},
	} {
		n, err := validate([]byte(tc.body), c)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if n != tc.n || got != tc.err {
			t.Errorf("%s: n=%d err=%q", tc.body, n, got)
		}
	}
}
