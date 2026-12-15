package kit

import (
	"strings"
	"testing"
)

func TestSeriesString(t *testing.T) {
	s := Series{Labels: []Label{{"__name__", "llm_plan_info"}, {"plan", `a"b\c`}}, Value: 1}
	if got := s.String(); got != `llm_plan_info{plan="a\"b\\c"} 1` {
		t.Fatal(got)
	}
}

func TestSeriesLabelAndValueFormats(t *testing.T) {
	s := Series{Labels: []Label{{LabelMetricName, "llm_plan_info"}, {"plan", "a\\b\"c\nd"}}, Value: 1}
	if s.Name() != "llm_plan_info" || s.Label("plan") == "" || s.Label("absent") != "" {
		t.Fatalf("%+v", s)
	}
	if got, want := s.String(), `llm_plan_info{plan="a\\b\"c\nd"} 1`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if got := (Series{Labels: []Label{{LabelMetricName, "x"}}, Value: 0.5}).String(); got != "x 0.5" {
		t.Fatalf("no labels: %q", got)
	}
	for v, want := range map[float64]string{1797330600: "1797330600", -3: "-3", 0.125: "0.125", 1e20: "1e+20", 1.5e-7: "1.5e-07"} {
		if got := formatValue(v); got != want {
			t.Errorf("formatValue(%v) = %s, want %s", v, got, want)
		}
	}
}

func TestCleanLabel(t *testing.T) {
	long := strings.Repeat("é", maxLabelRunes+10)
	for in, want := range map[string]string{
		"  two   words \n": "two words",
		"tab\there\x00":    "tab here",
		"":                 "",
		long:               strings.Repeat("é", maxLabelRunes),
	} {
		if got := cleanLabel(in); got != want {
			t.Errorf("cleanLabel(%q) = %q", in, got)
		}
	}
}

func TestWithBase(t *testing.T) {
	in := []Series{
		{Labels: []Label{{LabelMetricName, "b"}}, Value: 2},
		{Labels: []Label{{LabelMetricName, "a"}, {"plan", "x"}}, Value: 1},
	}
	out, err := withBase(in, []Label{{LabelProvider, "p"}, {LabelAccount, "acc"}})
	if err != nil || len(out) != 2 {
		t.Fatal(err, out)
	}
	if out[0].Name() != "a" || out[0].String() != `a{account="acc",plan="x",provider="p"} 1` {
		t.Fatalf("not sorted or not labelled: %s", out[0])
	}
	if len(in[0].Labels) != 1 {
		t.Fatal("withBase changed its input")
	}
	clash := []Series{{Labels: []Label{{LabelMetricName, "a"}, {LabelProvider, "mine"}}}}
	if _, err := withBase(clash, []Label{{LabelProvider, "p"}}); err == nil {
		t.Fatal("a series that sets a base label was accepted")
	}
}
