package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const flybaseTestTools = `{"tools":[
{"name":"get_report","description":"Read a report.","inputSchema":{"type":"object","required":["id"],"properties":{
"id":{"type":"string"},"sections":{"type":["array","null"],"items":{"type":"string"}},
"limit":{"type":["integer","null"]},"list_options":{"type":["boolean","null"]},
"kind":{"anyOf":[{"type":"string","enum":["a"]},{"type":"null"}]},
"indices":{"type":["array","null"],"items":{"type":"integer"}},
"conditions":{"type":["array","null"],"items":{"type":"object"}}}}},
{"name":"get_help","inputSchema":{"type":"object"}}]}`

// flybaseServer answers tools/list and passes tools/call arguments to reply.
func flybaseServer(t *testing.T, reply func(arguments string) string) func(...string) (int, string, string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string
			Params struct {
				Name      string
				Arguments json.RawMessage
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || r.Method != http.MethodPost ||
			r.Header.Get("Accept") != "application/json, text/event-stream" {
			t.Errorf("unexpected request: %s %v", r.Method, err)
		}
		w.Header().Set("Content-Type", "application/json")
		if req.Method == "tools/list" {
			io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":`+flybaseTestTools+`}`)
			return
		}
		body := reply(string(req.Params.Arguments))
		if strings.HasPrefix(body, "event:") {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		}
		io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return func(args ...string) (int, string, string) {
		var out, stderr bytes.Buffer
		client := geoClient{http: server.Client(), flybase: server.URL}
		code := runCLI(context.Background(), append([]string{"flybase"}, args...), &out, &stderr, client)
		return code, out.String(), stderr.String()
	}
}

func flybaseText(text string, isError bool) string {
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{
		"content": []any{map[string]string{"type": "text", "text": text}}, "isError": isError}})
	return string(data)
}

func TestFlyBaseTools(t *testing.T) {
	run := flybaseServer(t, nil)
	code, out, stderr := run("tools")
	if code != 0 || !strings.Contains(out, `"total":2`) || !strings.Contains(out, `"required":["id"]`) || strings.Contains(out, "inputSchema") {
		t.Fatal(code, out, stderr)
	}
	code, out, stderr = run("tools", "get_report")
	if code != 0 || !strings.Contains(out, `"inputSchema"`) || strings.Contains(out, "get_help") {
		t.Fatal(code, out, stderr)
	}
	if code, out, stderr = run("tools", "nope"); code != 2 || out != "" || !strings.Contains(stderr, "nope") {
		t.Fatal(code, out, stderr)
	}
}

func TestFlyBaseCallTypesArgumentsAndSplitsData(t *testing.T) {
	var sent string
	run := flybaseServer(t, func(arguments string) string {
		sent = arguments
		return flybaseText("Found.\n\n{\"release\":\"FB2026_04\",\"value\":1.2300}", false)
	})
	code, out, stderr := run("call", "get_report", "--arg", "id=12=3", "--arg", "sections=a", "--arg", "sections=b",
		"--arg", "limit=2", "--arg", "list_options=true", "--arg", "kind=a", "--arg", "indices=4", "--arg", `conditions=[{"x":1}]`)
	want := `{"conditions":[{"x":1}],"id":"12=3","indices":[4],"kind":"a","limit":2,"list_options":true,"sections":["a","b"]}`
	if code != 0 || sent != want {
		t.Fatalf("%d %s\nsent %s", code, stderr, sent)
	}
	if !strings.Contains(out, `"summary":"Found."`) || !strings.Contains(out, `"data":{"release":"FB2026_04","value":1.2300}`) {
		t.Fatal(out)
	}

	path := filepath.Join(t.TempDir(), "args.json")
	if err := os.WriteFile(path, []byte("\xef\xbb\xbf{\"id\":\"esg\",\"limit\":1}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr = run("call", "get_report", "--args-file", path, "--arg", "limit=9"); code != 0 || sent != `{"id":"esg","limit":9}` {
		t.Fatal(code, stderr, sent)
	}
}

func TestFlyBaseCallReadsEventStream(t *testing.T) {
	run := flybaseServer(t, func(string) string {
		return "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\n" +
			"event: message\r\ndata: " + flybaseText("plain text only", false) + "\r\n\r\n"
	})
	code, out, stderr := run("call", "get_help")
	if code != 0 || !strings.Contains(out, `"summary":"plain text only"`) || strings.Contains(out, `"data"`) {
		t.Fatal(code, out, stderr)
	}
}

func TestFlyBaseCallReportsFailures(t *testing.T) {
	for _, test := range []struct{ body, want string }{
		{flybaseText(`{"error":"invalid_input","message":"'Dl' is ambiguous"}`, true), "'Dl' is ambiguous"},
		{flybaseText("missing field `id`", true), "missing field `id`"},
		{`{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"tool not found"}}`, "tool not found"},
		{`{"jsonrpc":"2.0","id":1,"result":{"content":[]}}`, "no content"},
		{`{"jsonrpc":"2.0","id":1}`, "no result"},
		{`<html>`, "invalid FlyBase response"},
		{"event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"x\"}\n\n", "stream ended"},
	} {
		run := flybaseServer(t, func(string) string { return test.body })
		if code, out, stderr := run("call", "get_help"); code != 1 || out != "" || !strings.Contains(stderr, test.want) {
			t.Errorf("%s: %d %q %q", test.body, code, out, stderr)
		}
	}
}

func TestFlyBaseInvalidArguments(t *testing.T) {
	run := flybaseServer(t, func(string) string {
		t.Error("invalid arguments reached FlyBase")
		return ""
	})
	for _, args := range [][]string{{"other"}, {"call"}, {"call", "nope"}, {"tools", "--x"}, {"call", "get_report", "esg"},
		{"call", "get_report", "--arg", "id"}, {"call", "get_report", "--arg", "bogus=1"}, {"call", "get_report", "--arg", "limit=two"},
		{"call", "get_report", "--arg", "id=a", "--arg", "id=b"}, {"call", "get_report", "--arg", "sections=[a"},
		{"call", "get_report", "--args-file", "does-not-exist.json"}} {
		if code, out, stderr := run(args...); code != 2 || out != "" || stderr == "" {
			t.Errorf("%v: %d %q %q", args, code, out, stderr)
		}
	}
}
