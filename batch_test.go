package kit

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestBatchAddsUpCountersAndRefusesDuplicateGauges(t *testing.T) {
	b := NewBatch(time.Unix(0, 0))
	b.MonthRequests(Usage{Model: "a"}, 2)
	b.MonthRequests(Usage{Model: "a"}, 3)
	b.MonthTokens(Usage{Model: "a"}, TokenOutput, 7)
	b.Spend(WindowMonth, Usage{Model: "a"}, 0.5)
	b.Spend(WindowMonth, Usage{Model: "a"}, 0.25)
	if b.Err() != nil {
		t.Fatal(b.Err())
	}
	got := map[string]float64{}
	for _, s := range b.Series() {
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
		b := NewBatch(time.Unix(0, 0))
		f(b)
		if b.Err() == nil {
			t.Errorf("%s: mistake not caught", name)
		}
	}
}

func TestBatchDropsEmptyLabelsAndCleansValues(t *testing.T) {
	b := NewBatch(time.Unix(0, 0))
	b.MonthRequests(Usage{Model: "  big\tmodel\n  v2 ", Project: ""}, 1)
	s := b.Series()[0]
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
	b := NewBatch(time.Unix(0, 0))
	b.LimitReset("weekly", WindowWeek, "", time.Time{})
	if len(b.Series()) != 0 {
		t.Fatal("zero time recorded")
	}
}

// value returns the value of the only series of a metric with these labels, or fails.
func value(t *testing.T, b *Batch, metric string, pairs ...string) float64 {
	t.Helper()
	for _, s := range b.Series() {
		if s.Name() != metric || len(s.Labels) != 1+len(pairs)/2 {
			continue
		}
		match := true
		for i := 0; i+1 < len(pairs); i += 2 {
			if s.Label(pairs[i]) != pairs[i+1] {
				match = false
			}
		}
		if match {
			return s.Value
		}
	}
	t.Fatalf("no series %s %v in %v", metric, pairs, b.Series())
	return 0
}

func TestBatchLimitMethods(t *testing.T) {
	b := NewBatch(time.Unix(0, 0))
	b.LimitQuota("premium", WindowMonth, "", 300, 120)
	b.LimitUnlimited("chat", WindowMonth, "", true)
	b.LimitUnlimited("premium", WindowMonth, "", false)
	b.LimitOverage("premium", WindowMonth, "", 4)
	b.LimitUsed("weekly", WindowWeek, "model-x", 1.25)
	if err := b.Err(); err != nil {
		t.Fatal(err)
	}
	premium := []string{LabelLimit, "premium", LabelWindow, "month"}
	for metric, want := range map[string]float64{
		MetricLimitQuota: 300, MetricLimitRemaining: 120, MetricLimitUnlimited: 0, MetricLimitOverage: 4,
	} {
		if got := value(t, b, metric, premium...); got != want {
			t.Errorf("%s = %v, want %v", metric, got, want)
		}
	}
	if got := value(t, b, MetricLimitUnlimited, LabelLimit, "chat", LabelWindow, "month"); got != 1 {
		t.Errorf("unlimited chat = %v", got)
	}
	if got := value(t, b, MetricLimitUsedRatio, LabelLimit, "weekly", LabelWindow, "week", LabelScope, "model-x"); got != 1.25 {
		t.Errorf("scoped limit = %v", got)
	}
}

func TestBatchMoneyAndShareMethods(t *testing.T) {
	b := NewBatch(time.Unix(0, 0))
	b.SpendLimit(WindowMonth, "extra_usage", 50)
	b.SpendLimit(WindowDay, "", 5)
	b.Balance("total", CNY, 12.5)
	b.Balance("total", USD, 3)
	b.UsageShare(WindowWeek, "claude_code", 0.75)
	b.Plan("max", "5x")
	if err := b.Err(); err != nil {
		t.Fatal(err)
	}
	if got := value(t, b, MetricSpendLimitUSD, LabelWindow, "month", LabelKind, "extra_usage"); got != 50 {
		t.Errorf("spend limit = %v", got)
	}
	if got := value(t, b, MetricSpendLimitUSD, LabelWindow, "day"); got != 5 {
		t.Errorf("spend limit without a kind = %v", got)
	}
	if got := value(t, b, MetricBalanceCNY, LabelKind, "total"); got != 12.5 {
		t.Errorf("CNY balance = %v", got)
	}
	if got := value(t, b, MetricBalanceUSD, LabelKind, "total"); got != 3 {
		t.Errorf("USD balance = %v", got)
	}
	if got := value(t, b, MetricUsageShareRatio, LabelWindow, "week", LabelSurface, "claude_code"); got != 0.75 {
		t.Errorf("usage share = %v", got)
	}
	if got := value(t, b, MetricPlanInfo, LabelPlan, "max", LabelTier, "5x"); got != 1 {
		t.Errorf("plan = %v", got)
	}
}

// Every way to break the schema fails the batch, and only the first mistake is kept.
func TestBatchEveryMistakeFails(t *testing.T) {
	bad := Window("fortnight")
	for name, write := range map[string]func(*Batch){
		"limit without a name":      func(b *Batch) { b.LimitUsed("", WindowDay, "", 0.1) },
		"limit with a bad window":   func(b *Batch) { b.LimitQuota("x", bad, "", 1, 1) },
		"spend with a bad window":   func(b *Batch) { b.Spend(bad, Usage{}, 1) },
		"spend limit, bad window":   func(b *Batch) { b.SpendLimit(bad, "", 1) },
		"balance without a kind":    func(b *Batch) { b.Balance("", USD, 1) },
		"balance in another money":  func(b *Batch) { b.Balance("total", Currency("EUR"), 1) },
		"tokens of an unknown type": func(b *Batch) { b.MonthTokens(Usage{}, TokenType("thought"), 1) },
		"share with a bad window":   func(b *Batch) { b.UsageShare(bad, "chat", 0.1) },
		"share without a surface":   func(b *Batch) { b.UsageShare(WindowDay, "", 0.1) },
		"plan without a name":       func(b *Batch) { b.Plan("", "tier") },
		"a value that is NaN":       func(b *Batch) { b.MonthRequests(Usage{}, math.NaN()) },
		"a value that is infinite":  func(b *Batch) { b.Balance("total", USD, math.Inf(1)) },
		"a metric outside the list": func(b *Batch) { b.set("llm_made_up", false, 1) },
		"a label outside the spec":  func(b *Batch) { b.set(MetricPlanInfo, false, 1, LabelModel, "m") },
		"the same gauge twice":      func(b *Batch) { b.Plan("a", ""); b.Plan("a", "") },
	} {
		b := NewBatch(time.Unix(0, 0))
		write(b)
		first := b.Err()
		if first == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		b.Plan("", "")
		if b.Err() != first {
			t.Errorf("%s: a later mistake replaced the first one", name)
		}
	}
}

func TestBatchSeriesIsACopyAndMergeRefusesDuplicates(t *testing.T) {
	a := NewBatch(time.Unix(0, 0))
	a.Plan("legacy", "")
	a.MonthRequests(Usage{Model: "m"}, 2)
	got := a.Series()
	got[0].Labels[0].Value = "changed"
	if a.Series()[0].Labels[0].Value == "changed" {
		t.Fatal("Series handed out the batch's own labels")
	}

	all := NewBatch(time.Unix(0, 0))
	all.merge(a)
	if err := all.Err(); err != nil || len(all.Series()) != 2 {
		t.Fatalf("%v %v", err, all.Series())
	}
	all.merge(a)
	if all.Err() == nil {
		t.Fatal("the same series from two sources was accepted")
	}
}
