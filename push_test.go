package kit

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vinitu/llm-usage-kit/internal/reftest"
)

func TestRunPush(t *testing.T) {
	var got []reftest.Series
	var hdr http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr = r.Header.Clone()
		body, _ := io.ReadAll(r.Body)
		got = reftest.Decode(t, body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	code, _, errs := runFake(t, fakeExporter(false), map[string]string{
		"FAKE_API_KEY": "k", "METRICS_URL": srv.URL + "/api/v1/write", "METRICS_USER": "u", "METRICS_PASSWORD": "pw-secret",
	}, srv.Client())
	if code != ExitOK {
		t.Fatalf("code %d: %s", code, errs)
	}
	if hdr.Get("Content-Encoding") != "snappy" || hdr.Get("Content-Type") != "application/x-protobuf" || hdr.Get("X-Prometheus-Remote-Write-Version") != "0.1.0" {
		t.Fatalf("headers: %v", hdr)
	}
	if hdr.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("u:pw-secret")) {
		t.Fatal("basic auth missing")
	}
	if !strings.HasPrefix(hdr.Get("User-Agent"), "fake-usage-exporter/v0.0.0-test") {
		t.Fatal(hdr.Get("User-Agent"))
	}
	if len(got) == 0 {
		t.Fatal("no series")
	}
	for _, s := range got {
		if s.TimestampMs != fixedNow.UnixMilli() {
			t.Fatalf("timestamp %d", s.TimestampMs)
		}
		for _, l := range BaseLabels {
			if s.Labels[l] == "" {
				t.Fatalf("base label %s missing: %v", l, s.Labels)
			}
		}
		if _, ok := specFor(s.Labels["__name__"]); !ok {
			t.Fatalf("metric outside the schema: %v", s.Labels)
		}
	}
	if strings.Contains(errs, "pw-secret") {
		t.Fatal("password printed")
	}
}

func TestRunPushRefusedOrRedirected(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusFound} {
		var calls int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if r.URL.Path == "/elsewhere" {
				t.Error("redirect followed")
			}
			if status == http.StatusFound {
				http.Redirect(w, r, "/elsewhere", status)
				return
			}
			w.WriteHeader(status)
		}))
		code, _, errs := runFake(t, fakeExporter(false), map[string]string{"FAKE_API_KEY": "k", "METRICS_URL": srv.URL + "/w"}, srv.Client())
		srv.Close()
		if code != ExitFailed || calls != 1 || !strings.Contains(errs, "HTTP") {
			t.Fatalf("status %d: code %d calls %d: %s", status, code, calls, errs)
		}
	}
}

func TestPushFailuresNameNoURL(t *testing.T) {
	cfg := Config{MetricsURL: "http://[::1"}
	if err := push(context.Background(), &http.Client{}, cfg, "ua", nil); err == nil || err.Error() != "cannot build the request" {
		t.Errorf("bad URL: %v", err)
	}
	gone := httptest.NewServer(http.NotFoundHandler())
	cfg.MetricsURL = gone.URL + "/write?token=q-secret"
	gone.Close()
	if err := push(context.Background(), &http.Client{}, cfg, "ua", nil); err == nil || err.Error() != "request failed" {
		t.Errorf("closed receiver: %v", err)
	}
}

func TestPushSendsNoAuthWithoutAUser(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { auth = r.Header.Get("Authorization") }))
	defer srv.Close()
	base := &http.Client{Timeout: 2 * time.Second}
	if err := push(context.Background(), base, Config{MetricsURL: srv.URL}, "ua", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if auth != "" || base.CheckRedirect != nil {
		t.Fatalf("auth %q sent, or the caller's client changed", auth)
	}
}
