package discordgo

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// newAcceptedTestSession returns a session pointed at a test server, with the
// short retry budget these tests rely on. The caller closes the server.
func newAcceptedTestSession(t *testing.T, maxRetries int, handler http.HandlerFunc) (*Session, *httptest.Server) {
	t.Helper()

	server := httptest.NewServer(handler)

	s, err := New("")
	if err != nil {
		server.Close()
		t.Fatalf("New returned error: %+v", err)
	}
	s.MaxRestRetries = maxRetries

	return s, server
}

// TestRequestRetriesAcceptedWithRetryAfter verifies that an HTTP 202 carrying a
// retry_after hint is retried instead of being reported as an error.
func TestRequestRetriesAcceptedWithRetryAfter(t *testing.T) {
	var calls int64
	s, server := newAcceptedTestSession(t, 3, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if atomic.AddInt64(&calls, 1) == 1 {
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"code":110000,"message":"Index not yet available. Try again later.","retry_after":0.01}`))
			return
		}
		_, _ = w.Write([]byte(`{"threads":[]}`))
	})
	defer server.Close()

	response, err := s.Request("GET", server.URL, nil)
	if err != nil {
		t.Fatalf("Request returned error: %+v", err)
	}

	if got := string(response); got != `{"threads":[]}` {
		t.Errorf("Request returned body %q, want the body of the retried request", got)
	}

	if got := atomic.LoadInt64(&calls); got != 2 {
		t.Errorf("handler was called %d times, want 2", got)
	}
}

// TestRequestAcceptedWithoutRetryAfterIsError verifies that a 202 with no usable
// retry hint keeps the pre-existing behaviour of a single call and a REST error.
func TestRequestAcceptedWithoutRetryAfterIsError(t *testing.T) {
	var calls int64
	s, server := newAcceptedTestSession(t, 3, func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt64(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"code":110000,"message":"Index not yet available. Try again later."}`))
	})
	defer server.Close()

	_, err := s.Request("GET", server.URL, nil)
	if err == nil {
		t.Fatal("Request returned no error, want a REST error")
	}

	if _, ok := err.(*RESTError); !ok {
		t.Errorf("Request returned %T (%v), want *RESTError", err, err)
	}

	if got := atomic.LoadInt64(&calls); got != 1 {
		t.Errorf("handler was called %d times, want 1", got)
	}
}

// TestRequestAcceptedStopsAtMaxRetries verifies that an endpoint stuck on 202
// exhausts the retry budget rather than retrying forever.
func TestRequestAcceptedStopsAtMaxRetries(t *testing.T) {
	var calls int64
	s, server := newAcceptedTestSession(t, 2, func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt64(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"code":110000,"message":"Index not yet available. Try again later.","retry_after":0.01}`))
	})
	defer server.Close()

	_, err := s.Request("GET", server.URL, nil)
	if err == nil {
		t.Fatal("Request returned no error, want the max retries error")
	}

	if !strings.Contains(err.Error(), "Exceeded Max retries") {
		t.Errorf("Request returned error %q, want it to report exhausted retries", err.Error())
	}

	// One initial attempt plus MaxRestRetries retries.
	if got := atomic.LoadInt64(&calls); got != 3 {
		t.Errorf("handler was called %d times, want 3", got)
	}
}
