package main

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// serviceDown means a site stayed unavailable after three tries. Commands exit
// with status 3 so that a caller can skip the source instead of waiting.
type serviceDown struct {
	host   string
	status int
}

func (e *serviceDown) Error() string {
	return fmt.Sprintf("%s is down (HTTP %d %s, tried 3 times); skip this source and continue with others", e.host, e.status, http.StatusText(e.status))
}

// retryTransport applies one retry rule to every service. A site that is down
// gets two more tries, then later requests to it in this command fail at once.
// A rate limit means the site is up, so those requests wait their turn.
type retryTransport struct {
	next  http.RoundTripper
	delay time.Duration // first wait
	mu    sync.Mutex
	down  map[string]*serviceDown
}

func withRetries(client *http.Client, delay time.Duration) *http.Client {
	if client == nil {
		return nil
	}
	wrapped := *client
	next := client.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	wrapped.Transport = &retryTransport{next: next, delay: delay, down: map[string]*serviceDown{}}
	return &wrapped
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	down := t.down[req.URL.Host]
	t.mu.Unlock()
	if down != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, down
	}
	delay := t.delay
	for try := 1; ; try++ {
		attempt := req
		if try > 1 {
			attempt = req.Clone(req.Context())
			if req.GetBody != nil {
				body, err := req.GetBody()
				if err != nil {
					return nil, err
				}
				attempt.Body = body
			}
		}
		res, err := t.next.RoundTrip(attempt)
		if err != nil {
			return nil, err
		}
		// A 429 or 503 turned the request away, so any request is safe to
		// resend. After other server errors, resend only a GET.
		tries, longest := 1, 5*time.Second
		switch {
		case res.StatusCode == http.StatusTooManyRequests:
			tries, longest = 8, 30*time.Second
		case res.StatusCode == http.StatusServiceUnavailable || res.StatusCode >= 500 && req.Method == http.MethodGet:
			tries = 3
		}
		if req.Body != nil && req.Body != http.NoBody && req.GetBody == nil {
			tries = 1
		}
		if try >= tries {
			// Only a 503 speaks for the whole site. Other faults can belong to
			// one page, so their callers report them.
			if tries != 3 || res.StatusCode != http.StatusServiceUnavailable {
				return res, nil
			}
			res.Body.Close()
			down := &serviceDown{req.URL.Host, res.StatusCode}
			t.mu.Lock()
			t.down[req.URL.Host] = down
			t.mu.Unlock()
			return nil, down
		}
		// The random part spreads out parallel commands that share one limit.
		wait := max(delay, min(retryAfter(res), longest)) + rand.N(delay+1)
		if deadline, ok := req.Context().Deadline(); ok && time.Until(deadline) <= wait {
			return res, nil
		}
		res.Body.Close()
		timer := time.NewTimer(wait)
		select {
		case <-req.Context().Done():
			timer.Stop()
			return nil, req.Context().Err()
		case <-timer.C:
		}
		delay = min(delay*2, 8*time.Second)
	}
}

func retryAfter(res *http.Response) time.Duration {
	header := res.Header.Get("Retry-After")
	if seconds, err := strconv.Atoi(header); err == nil {
		return time.Duration(max(0, min(seconds, 3600))) * time.Second
	}
	if until, err := http.ParseTime(header); err == nil {
		return max(0, time.Until(until))
	}
	return 0
}
