package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type statusTransport struct {
	statuses []int // the last one repeats
	bodies   []string
	calls    int
}

func (s *statusTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body := ""
	if r.Body != nil {
		data, _ := io.ReadAll(r.Body)
		body = string(data)
	}
	s.bodies = append(s.bodies, body)
	status := s.statuses[min(s.calls, len(s.statuses)-1)]
	s.calls++
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
}

func TestServiceDownExitsAfterThreeTries(t *testing.T) {
	for _, args := range [][]string{
		{"flyrnai", "markers", "8"},
		{"flyrnai", "markers", "--species", "Drosophila", "--tissue", "midgut"},
		{"drscdb", "gene", "34903"},
		{"drscdb", "enrich", "--species", "Drosophila", "--gene", "esg"},
		{"flybase", "genes", "esg"},
		{"flybase", "tools"},
		{"geo", "view", "GSE1"},
	} {
		s := &statusTransport{statuses: []int{503}}
		var out, stderr bytes.Buffer
		code := runCLI(context.Background(), args, &out, &stderr, geoClient{http: &http.Client{Transport: s}, eutils: "https://ncbi.test", flybase: "https://flybase.test"})
		if code != 3 || s.calls != 3 || out.Len() != 0 || !strings.Contains(stderr.String(), "skip this source") {
			t.Errorf("%v: exit %d after %d calls: %s", args, code, s.calls, stderr.String())
		}
	}
}

func TestRetryTransport(t *testing.T) {
	post := func(s *statusTransport) (*http.Client, func() (int, error)) {
		client := withRetries(&http.Client{Transport: s}, 0)
		return client, func() (int, error) {
			res, err := client.Post("https://a.test/", "text/plain", strings.NewReader("form"))
			if err != nil {
				return 0, err
			}
			res.Body.Close()
			return res.StatusCode, nil
		}
	}
	s := &statusTransport{statuses: []int{503, 429, 200}}
	if _, send := post(s); true {
		if code, err := send(); err != nil || code != 200 || strings.Join(s.bodies, ",") != "form,form,form" {
			t.Fatalf("resent body: %d %v %q", code, err, s.bodies)
		}
	}
	// A gateway error may come after the server acted, so a POST is not resent.
	s = &statusTransport{statuses: []int{502}}
	if _, send := post(s); true {
		if code, err := send(); err != nil || code != 502 || s.calls != 1 {
			t.Fatalf("POST after 502: %d %v, %d calls", code, err, s.calls)
		}
	}
	s = &statusTransport{statuses: []int{503}}
	client, send := post(s)
	for range 2 {
		if _, err := send(); err == nil || s.calls != 3 {
			t.Fatalf("down host asked again: %v, %d calls", err, s.calls)
		}
	}
	s.statuses = []int{200}
	if res, err := client.Get("https://b.test/"); err != nil || res.StatusCode != 200 {
		t.Fatalf("another host was skipped: %v", err)
	}
}
