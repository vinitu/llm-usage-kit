package kit

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGetJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			if r.Header.Get("Authorization") != "Bearer t" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"a":1}`))
		case "/limited":
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/redirect":
			http.Redirect(w, r, "/ok", http.StatusFound)
		default:
			_, _ = w.Write([]byte(`not json`))
		}
	}))
	defer srv.Close()
	h := newHTTP(srv.Client(), "ua")
	auth := http.Header{"Authorization": {"Bearer t"}}
	var v struct{ A int }
	if err := h.GetJSON(context.Background(), srv.URL+"/ok", auth, &v); err != nil || v.A != 1 {
		t.Fatalf("ok: %v %v", err, v)
	}
	err := h.GetJSON(context.Background(), srv.URL+"/limited?key=secret", auth, &v)
	var se *StatusError
	if !errors.As(err, &se) || se.Status != 429 || !strings.Contains(err.Error(), "retry after 30") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("limited: %v", err)
	}
	if err := h.GetJSON(context.Background(), srv.URL+"/redirect", auth, &v); !errors.As(err, &se) || se.Status != 302 {
		t.Fatalf("redirect followed: %v", err)
	}
	if err := h.GetJSON(context.Background(), srv.URL+"/bad", auth, &v); err == nil || strings.Contains(err.Error(), "not json") {
		t.Fatalf("bad json: %v", err)
	}
}

func TestGetJSONFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/huge":
			_, _ = w.Write(bytes.Repeat([]byte("a"), maxBody+2))
		case "/cut":
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte(`{"a":`))
		case "/slow":
			<-r.Context().Done()
		case "/limited":
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	defer srv.Close()
	h := newHTTP(srv.Client(), "test-agent")
	var out map[string]any

	err := h.GetJSON(context.Background(), srv.URL+"/huge?token=q-secret", nil, &out)
	if err == nil || !strings.Contains(err.Error(), "larger than") || strings.Contains(err.Error(), "q-secret") {
		t.Errorf("huge answer: %v", err)
	}
	if err := h.GetJSON(context.Background(), srv.URL+"/cut", nil, &out); err == nil || !strings.Contains(err.Error(), "reading the answer failed") {
		t.Errorf("cut answer: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := h.GetJSON(ctx, srv.URL+"/slow", nil, &out); err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Errorf("slow answer: %v", err)
	}

	err = h.GetJSON(context.Background(), srv.URL+"/limited", nil, &out)
	var status *StatusError
	if !errors.As(err, &status) || status.Status != http.StatusTooManyRequests || status.RetryAfter != "30" {
		t.Fatalf("status error: %v", err)
	}
	if got := err.Error(); got != "GET /limited: HTTP 429 (retry after 30)" {
		t.Errorf("message: %s", got)
	}

}

func TestGetJSONTransportFailures(t *testing.T) {
	h := newHTTP(&http.Client{}, "test-agent")
	var out map[string]any
	if err := h.GetJSON(context.Background(), "http://[::1", nil, &out); err == nil || err.Error() != "bad request URL" {
		t.Errorf("bad URL: %v", err)
	}
	var noContext context.Context
	if err := h.GetJSON(noContext, "http://127.0.0.1:1/x", nil, &out); err == nil || !strings.Contains(err.Error(), "cannot build the request") {
		t.Errorf("nil context: %v", err)
	}

	gone := httptest.NewServer(http.NotFoundHandler())
	url := gone.URL
	gone.Close()
	if err := h.GetJSON(context.Background(), url+"/x?key=q-secret", nil, &out); err == nil || err.Error() != "GET /x: request failed" {
		t.Errorf("closed server: %v", err)
	}
}

func TestNewHTTPKeepsTheCallersTimeoutAndClient(t *testing.T) {
	base := &http.Client{Timeout: 3 * time.Second}
	h := newHTTP(base, "ua")
	if h.client == base || h.client.Timeout != 3*time.Second || base.CheckRedirect != nil {
		t.Fatal("the caller's client was changed, or its timeout dropped")
	}
	if newHTTP(&http.Client{}, "ua").client.Timeout == 0 {
		t.Fatal("no default timeout")
	}
}
