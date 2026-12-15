package kit

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// --- An independent decoder -------------------------------------------------------------------
// It shares no code with remotewrite.go and handles copy elements too, so a mistake in the encoder
// cannot hide behind the same mistake in the package's own decoder.

func refUvarint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		v |= uint64(b[i]&0x7f) << (7 * uint(i))
		if b[i] < 0x80 {
			return v, i + 1
		}
	}
	return 0, 0
}

func refSnappyDecode(t *testing.T, src []byte) []byte {
	t.Helper()
	n, k := refUvarint(src)
	if k == 0 {
		t.Fatal("ref snappy: bad length")
	}
	src = src[k:]
	var out []byte
	for len(src) > 0 {
		tag := src[0]
		switch tag & 3 {
		case 0:
			l := int(tag>>2) + 1
			src = src[1:]
			if l > 60 {
				extra := l - 60
				l = 0
				for i := 0; i < extra; i++ {
					l |= int(src[i]) << (8 * uint(i))
				}
				l++
				src = src[extra:]
			}
			out = append(out, src[:l]...)
			src = src[l:]
		case 1:
			l := int(tag>>2&7) + 4
			off := int(tag>>5)<<8 | int(src[1])
			src = src[2:]
			for i := 0; i < l; i++ {
				out = append(out, out[len(out)-off])
			}
		case 2:
			l := int(tag>>2) + 1
			off := int(src[1]) | int(src[2])<<8
			src = src[3:]
			for i := 0; i < l; i++ {
				out = append(out, out[len(out)-off])
			}
		default:
			t.Fatal("ref snappy: 4-byte copy not expected")
		}
	}
	if uint64(len(out)) != n {
		t.Fatalf("ref snappy: length %d, header says %d", len(out), n)
	}
	return out
}

type refSeries struct {
	labels map[string]string
	value  float64
	ts     int64
}

func refMessage(t *testing.T, b []byte, each func(num int, wire int, v uint64, payload []byte)) {
	t.Helper()
	for len(b) > 0 {
		key, k := refUvarint(b)
		if k == 0 {
			t.Fatal("ref proto: bad key")
		}
		b = b[k:]
		num, wire := int(key>>3), int(key&7)
		switch wire {
		case 0:
			v, k := refUvarint(b)
			b = b[k:]
			each(num, wire, v, nil)
		case 1:
			var v uint64
			for i := 7; i >= 0; i-- {
				v = v<<8 | uint64(b[i])
			}
			b = b[8:]
			each(num, wire, v, nil)
		case 2:
			l, k := refUvarint(b)
			b = b[k:]
			each(num, wire, 0, b[:l])
			b = b[l:]
		default:
			t.Fatalf("ref proto: wire type %d", wire)
		}
	}
}

func refDecode(t *testing.T, body []byte) []refSeries {
	t.Helper()
	var out []refSeries
	refMessage(t, refSnappyDecode(t, body), func(num, wire int, _ uint64, ts []byte) {
		if num != 1 || wire != 2 {
			t.Fatalf("WriteRequest field %d/%d", num, wire)
		}
		s := refSeries{labels: map[string]string{}}
		refMessage(t, ts, func(num, _ int, _ uint64, p []byte) {
			switch num {
			case 1:
				var name, value string
				refMessage(t, p, func(num, _ int, _ uint64, q []byte) {
					if num == 1 {
						name = string(q)
					} else {
						value = string(q)
					}
				})
				s.labels[name] = value
			case 2:
				refMessage(t, p, func(num, _ int, v uint64, _ []byte) {
					if num == 1 {
						s.value = math.Float64frombits(v)
					} else {
						s.ts = int64(v)
					}
				})
			}
		})
		out = append(out, s)
	})
	return out
}

// --- remote_write encoding --------------------------------------------------------------------

func TestSnappyRoundTrip(t *testing.T) {
	for _, n := range []int{0, 1, 59, 60, 61, 255, 256, 257, 65535, 65536, 65537, 200000} {
		data := bytes.Repeat([]byte("abcdefg"), n/7+1)[:n]
		enc := snappyEncode(data)
		if got := refSnappyDecode(t, enc); !bytes.Equal(got, data) {
			t.Fatalf("n=%d: reference decoder disagrees", n)
		}
		got, err := snappyDecode(enc)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("n=%d: own decoder: %v", n, err)
		}
	}
}

func TestSnappyDecodeRefusesCopies(t *testing.T) {
	if _, err := snappyDecode([]byte{5, 0x01 << 2, 'a', 'b', 0x01, 0x01}); err == nil {
		t.Fatal("a copy element was accepted")
	}
}

func TestWriteRequestMatchesReference(t *testing.T) {
	series := []Series{
		{Labels: []Label{{"__name__", "llm_requests_total"}, {"model", "m-1"}, {"provider", "x"}}, Value: 42},
		{Labels: []Label{{"__name__", "llm_limit_used_ratio"}, {"limit", "weekly"}}, Value: 0.125},
	}
	body := snappyEncode(encodeWriteRequest(series, 1700000000123))
	got := refDecode(t, body)
	if len(got) != 2 {
		t.Fatalf("got %d series", len(got))
	}
	if got[0].labels["model"] != "m-1" || got[0].value != 42 || got[0].ts != 1700000000123 {
		t.Fatalf("series 0: %+v", got[0])
	}
	if got[1].labels["__name__"] != "llm_limit_used_ratio" || got[1].value != 0.125 {
		t.Fatalf("series 1: %+v", got[1])
	}
	raw, _ := snappyDecode(body)
	back, stamps, err := decodeWriteRequest(raw)
	if err != nil || len(back) != 2 || stamps[1] != 1700000000123 || back[1].Value != 0.125 {
		t.Fatalf("own decoder: %v %+v %v", err, back, stamps)
	}
}

// --- Batch -------------------------------------------------------------------------------------

func TestBatchAddsUpCountersAndRefusesDuplicateGauges(t *testing.T) {
	b := newBatch(time.Unix(0, 0))
	b.MonthRequests(Usage{Model: "a"}, 2)
	b.MonthRequests(Usage{Model: "a"}, 3)
	b.MonthTokens(Usage{Model: "a"}, TokenOutput, 7)
	b.Spend(WindowMonth, Usage{Model: "a"}, 0.5)
	b.Spend(WindowMonth, Usage{Model: "a"}, 0.25)
	if b.Err() != nil {
		t.Fatal(b.Err())
	}
	got := map[string]float64{}
	for _, s := range b.list() {
		got[s.Name()] = s.Value
	}
	if got[MetricRequestsTotal] != 5 || got[MetricSpendUSD] != 0.75 || got[MetricTokensTotal] != 7 {
		t.Fatalf("sums: %v", got)
	}
	b.Plan("p", "")
	b.Plan("p", "")
	if b.Err() == nil {
		t.Fatal("a gauge written twice was accepted")
	}
}

func TestBatchRefusesSchemaMistakes(t *testing.T) {
	cases := map[string]func(b *Batch){
		"window":     func(b *Batch) { b.LimitUsed("x", Window("5h"), "", 1) },
		"token type": func(b *Batch) { b.MonthTokens(Usage{}, TokenType("prompt"), 1) },
		"NaN":        func(b *Batch) { b.LimitUsed("x", WindowWeek, "", math.NaN()) },
		"Inf":        func(b *Batch) { b.Balance("purchased", USD, math.Inf(1)) },
		"currency":   func(b *Batch) { b.Balance("purchased", Currency("EUR"), 1) },
		"limit name": func(b *Batch) { b.LimitUsed("", WindowWeek, "", 1) },
		"label":      func(b *Batch) { b.set(MetricPlanInfo, false, 1, LabelModel, "m") },
		"metric":     func(b *Batch) { b.set("llm_unknown", false, 1) },
		"plan":       func(b *Batch) { b.Plan("", "") },
		"surface":    func(b *Batch) { b.UsageShare(WindowWeek, "", 1) },
	}
	for name, f := range cases {
		b := newBatch(time.Unix(0, 0))
		f(b)
		if b.Err() == nil {
			t.Errorf("%s: mistake not caught", name)
		}
	}
}

func TestBatchDropsEmptyLabelsAndCleansValues(t *testing.T) {
	b := newBatch(time.Unix(0, 0))
	b.MonthRequests(Usage{Model: "  big\tmodel\n  v2 ", Project: ""}, 1)
	s := b.list()[0]
	if s.Label(LabelModel) != "big model v2" {
		t.Fatalf("model %q", s.Label(LabelModel))
	}
	if len(s.Labels) != 2 {
		t.Fatalf("empty labels kept: %+v", s.Labels)
	}
	long := strings.Repeat("я", 300)
	if got := []rune(cleanLabel(long)); len(got) != maxLabelRunes {
		t.Fatalf("length %d", len(got))
	}
}

func TestLimitResetSkipsZeroTime(t *testing.T) {
	b := newBatch(time.Unix(0, 0))
	b.LimitReset("weekly", WindowWeek, "", time.Time{})
	if len(b.list()) != 0 {
		t.Fatal("zero time recorded")
	}
}

func TestSeriesString(t *testing.T) {
	s := Series{Labels: []Label{{"__name__", "llm_plan_info"}, {"plan", `a"b\c`}}, Value: 1}
	if got := s.String(); got != `llm_plan_info{plan="a\"b\\c"} 1` {
		t.Fatal(got)
	}
}

// --- Configuration -----------------------------------------------------------------------------

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfig(t *testing.T) {
	ok := []map[string]string{
		{"DRY_RUN": "1"},
		{"METRICS_URL": "http://prometheus:9090/api/v1/write"},
		{"METRICS_URL": "https://p.example/api/v1/write", "METRICS_USER": "u", "METRICS_PASSWORD": "p"},
		{"METRICS_URL": "http://127.0.0.1:9090/w", "METRICS_USER": "u", "METRICS_PASSWORD": "p"},
		{"DRY_RUN": "yes", "BUDGET_USD": "12.5"},
	}
	for _, m := range ok {
		var s []string
		if _, err := loadConfig(envOf(m), "x", &s); err != nil {
			t.Errorf("%v: %v", m, err)
		}
	}
	bad := []map[string]string{
		{},
		{"METRICS_URL": "ftp://x/y"},
		{"METRICS_URL": "http://u:p@x/y"},
		{"METRICS_URL": "http://p.example/w", "METRICS_USER": "u", "METRICS_PASSWORD": "p"},
		{"DRY_RUN": "1", "METRICS_USER": "u"},
		{"DRY_RUN": "maybe"},
		{"DRY_RUN": "1", "BUDGET_USD": "-1"},
		{"DRY_RUN": "1", "BUDGET_USD": "ten"},
	}
	for _, m := range bad {
		var s []string
		if _, err := loadConfig(envOf(m), "x", &s); err == nil {
			t.Errorf("%v: accepted", m)
		}
	}
}

func TestConfigDefaults(t *testing.T) {
	var s []string
	c, err := loadConfig(envOf(map[string]string{"DRY_RUN": "1"}), "ollama", &s)
	if err != nil {
		t.Fatal(err)
	}
	if c.Job != "ollama-usage-exporter" || c.Account != "default" || c.Instance != "default" || c.HasBudget {
		t.Fatalf("%+v", c)
	}
}

// --- Run ---------------------------------------------------------------------------------------

var fixedNow = time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)

func fakeExporter(failSecond bool) Exporter {
	return Exporter{
		Provider: "fake",
		Version:  "v0.0.0-test",
		Setup: func(env Env, _ *HTTP) ([]Source, error) {
			key, err := env.Secret("FAKE_API_KEY")
			if err != nil {
				return nil, err
			}
			return []Source{
				{Name: "limits", Collect: func(_ context.Context, b *Batch) error {
					b.LimitUsed("weekly", WindowWeek, "", 0.25)
					b.LimitReset("weekly", WindowWeek, "", b.Now().Add(time.Hour))
					return nil
				}},
				{Name: "usage", Collect: func(_ context.Context, b *Batch) error {
					b.MonthRequests(Usage{Model: "m"}, 3)
					if failSecond {
						return errors.New("provider said no to key " + key)
					}
					return nil
				}},
			}, nil
		},
	}
}

func runFake(t *testing.T, e Exporter, env map[string]string, client *http.Client) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Run(e, Options{Getenv: envOf(env), Stdout: &out, Stderr: &errb, Now: func() time.Time { return fixedNow }, HTTPClient: client})
	return code, out.String(), errb.String()
}

func TestRunDryRun(t *testing.T) {
	code, out, errs := runFake(t, fakeExporter(false), map[string]string{"FAKE_API_KEY": "k-123", "DRY_RUN": "1", "BUDGET_USD": "20", "ACCOUNT_LABEL": "personal"}, nil)
	if code != ExitOK {
		t.Fatalf("code %d: %s", code, errs)
	}
	for _, want := range []string{
		`llm_limit_used_ratio{account="personal",instance="personal",job="fake-usage-exporter",limit="weekly",provider="fake",window="week"} 0.25`,
		`llm_requests_total{account="personal",instance="personal",job="fake-usage-exporter",model="m",provider="fake"} 3`,
		`llm_budget_usd{account="personal",instance="personal",job="fake-usage-exporter",provider="fake",scope="account",window="month"} 20`,
		`llm_exporter_success{account="personal",instance="personal",job="fake-usage-exporter",provider="fake",source="usage"} 1`,
		`llm_exporter_last_success_timestamp_seconds{account="personal",instance="personal",job="fake-usage-exporter",provider="fake",source="limits"} 1797330600`,
	} {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("missing %s\n--- got\n%s", want, out)
		}
	}
	if !strings.Contains(errs, "nothing sent") {
		t.Fatal(errs)
	}
}

func TestRunFailedSourceKeepsTheOthersAndHidesTheSecret(t *testing.T) {
	code, out, errs := runFake(t, fakeExporter(true), map[string]string{"FAKE_API_KEY": "k-123", "DRY_RUN": "1"}, nil)
	if code != ExitFailed {
		t.Fatalf("code %d", code)
	}
	if strings.Contains(out, "llm_requests_total") {
		t.Fatal("series of the failed source were kept")
	}
	if !strings.Contains(out, `source="usage"} 0`) || !strings.Contains(out, "llm_limit_used_ratio") {
		t.Fatal(out)
	}
	if strings.Contains(out, `llm_exporter_last_success_timestamp_seconds{account="default",instance="default",job="fake-usage-exporter",provider="fake",source="usage"}`) {
		t.Fatal("last success sent for a failed source")
	}
	if strings.Contains(errs+out, "k-123") || !strings.Contains(errs, "[redacted]") {
		t.Fatalf("secret not hidden: %s", errs)
	}
}

func TestRunConfigErrors(t *testing.T) {
	if code, _, _ := runFake(t, fakeExporter(false), map[string]string{"DRY_RUN": "1"}, nil); code != ExitConfig {
		t.Fatalf("missing key: code %d", code)
	}
	if code, _, _ := runFake(t, fakeExporter(false), map[string]string{"FAKE_API_KEY": "k"}, nil); code != ExitConfig {
		t.Fatalf("missing METRICS_URL: code %d", code)
	}
}

func TestRunPush(t *testing.T) {
	var got []refSeries
	var hdr http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr = r.Header.Clone()
		body, _ := io.ReadAll(r.Body)
		got = refDecode(t, body)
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
		if s.ts != fixedNow.UnixMilli() {
			t.Fatalf("timestamp %d", s.ts)
		}
		for _, l := range BaseLabels {
			if s.labels[l] == "" {
				t.Fatalf("base label %s missing: %v", l, s.labels)
			}
		}
		if _, ok := specFor(s.labels["__name__"]); !ok {
			t.Fatalf("metric outside the schema: %v", s.labels)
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

// --- HTTP --------------------------------------------------------------------------------------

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

func TestTimeHelpers(t *testing.T) {
	if got := MonthStart(time.Date(2026, 12, 31, 23, 59, 0, 0, time.FixedZone("x", -3600*5))); !got.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal(got)
	}
	if tm, err := ParseTime("2026-12-14T23:20:37.017344382Z"); err != nil || tm.Year() != 2026 {
		t.Fatal(err)
	}
	if tm, err := ParseTime(""); err != nil || !tm.IsZero() {
		t.Fatal(err)
	}
	if _, err := ParseTime("yesterday"); err == nil {
		t.Fatal("bad time accepted")
	}
}

// --- The README documents exactly the schema ---------------------------------------------------

func TestReadmeListsTheSchema(t *testing.T) {
	raw, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(raw)
	var want []string
	for _, m := range Metrics {
		want = append(want, m.Name)
		if !strings.Contains(readme, "| `"+m.Name+"` |") {
			t.Errorf("README has no table row for %s", m.Name)
		}
	}
	seen := map[string]bool{}
	for _, name := range regexp.MustCompile("`(llm_[a-z_]+)`").FindAllStringSubmatch(readme, -1) {
		seen[name[1]] = true
	}
	for name := range seen {
		i := sort.SearchStrings(sortedCopy(want), name)
		if i >= len(want) || sortedCopy(want)[i] != name {
			t.Errorf("README names %s, which is not in the schema", name)
		}
	}
}

func sortedCopy(s []string) []string {
	c := append([]string{}, s...)
	sort.Strings(c)
	return c
}
