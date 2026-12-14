package kit

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// maxLabelRunes caps a label value. Provider strings (model names, key names) are short; a long
// one is cut rather than refused.
const maxLabelRunes = 128

// Label is one name/value pair of a series.
type Label struct {
	Name, Value string
}

// Series is one sample to push: its labels (sorted by name, __name__ included) and its value.
type Series struct {
	Labels []Label
	Value  float64
}

// Name returns the metric name of the series.
func (s Series) Name() string { return s.Label(LabelMetricName) }

// Label returns the value of one label, or "" when the series has none by that name.
func (s Series) Label(name string) string {
	for _, l := range s.Labels {
		if l.Name == name {
			return l.Value
		}
	}
	return ""
}

// String renders the series as one line of the Prometheus text format.
func (s Series) String() string {
	var b strings.Builder
	b.WriteString(s.Name())
	first := true
	for _, l := range s.Labels {
		if l.Name == LabelMetricName {
			continue
		}
		if first {
			b.WriteByte('{')
			first = false
		} else {
			b.WriteByte(',')
		}
		b.WriteString(l.Name)
		b.WriteString(`="`)
		b.WriteString(escapeLabel(l.Value))
		b.WriteByte('"')
	}
	if !first {
		b.WriteByte('}')
	}
	b.WriteByte(' ')
	b.WriteString(formatValue(s.Value))
	return b.String()
}

// formatValue prints whole numbers (timestamps, counts) without an exponent.
func formatValue(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func escapeLabel(v string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	return r.Replace(v)
}

// Usage names who or what a usage figure belongs to. Every field is optional: a provider that
// reports usage per account only leaves them all empty.
type Usage struct {
	Project  string // the provider's project or workspace name
	Consumer string // the application behind a key; the key name without its date suffix
	APIKey   string // the key's own name, never its value
	Model    string
}

func (u Usage) pairs() []string {
	return []string{LabelProject, u.Project, LabelConsumer, u.Consumer, LabelAPIKey, u.APIKey, LabelModel, u.Model}
}

// Batch collects the series of one source. Exporters write to it only through its methods, so
// every series follows the schema. The first mistake (an unknown window, a NaN, the same gauge
// written twice) is kept and fails the source.
type Batch struct {
	now    time.Time
	series map[string]*Series
	err    error
}

func newBatch(now time.Time) *Batch {
	return &Batch{now: now, series: map[string]*Series{}}
}

// Now is the time of the run. Use it instead of time.Now, so tests can fix it.
func (b *Batch) Now() time.Time { return b.now }

// Err returns the first schema mistake made on this batch, or nil.
func (b *Batch) Err() error { return b.err }

func (b *Batch) fail(format string, args ...any) {
	if b.err == nil {
		b.err = fmt.Errorf(format, args...)
	}
}

// LimitUsed records the used share of a limit: 0 is unused, 1 is the whole limit.
func (b *Batch) LimitUsed(limit string, w Window, scope string, ratio float64) {
	b.limit(MetricLimitUsedRatio, limit, w, scope, ratio, false)
}

// LimitReset records when the limit window resets. A zero time records nothing.
func (b *Batch) LimitReset(limit string, w Window, scope string, at time.Time) {
	if at.IsZero() {
		return
	}
	b.limit(MetricLimitResetTimestamp, limit, w, scope, float64(at.Unix()), false)
}

// LimitQuota records the size of a counted quota and what is left of it.
func (b *Batch) LimitQuota(limit string, w Window, scope string, quota, remaining float64) {
	b.limit(MetricLimitQuota, limit, w, scope, quota, false)
	b.limit(MetricLimitRemaining, limit, w, scope, remaining, false)
}

// LimitUnlimited records whether the provider reports the limit as unlimited.
func (b *Batch) LimitUnlimited(limit string, w Window, scope string, unlimited bool) {
	v := 0.0
	if unlimited {
		v = 1
	}
	b.limit(MetricLimitUnlimited, limit, w, scope, v, false)
}

// LimitOverage records the units used beyond the quota in the current window.
func (b *Batch) LimitOverage(limit string, w Window, scope string, units float64) {
	b.limit(MetricLimitOverage, limit, w, scope, units, false)
}

func (b *Batch) limit(metric, limit string, w Window, scope string, v float64, add bool) {
	if limit == "" {
		b.fail("%s: empty limit name", metric)
		return
	}
	if !validWindow(w) {
		b.fail("%s: unknown window %q", metric, w)
		return
	}
	b.set(metric, add, v, LabelLimit, limit, LabelWindow, string(w), LabelScope, scope)
}

// Spend adds money spent in the window, USD. Calls with the same window and usage add up.
func (b *Batch) Spend(w Window, u Usage, usd float64) {
	if !validWindow(w) {
		b.fail("%s: unknown window %q", MetricSpendUSD, w)
		return
	}
	b.set(MetricSpendUSD, true, usd, append([]string{LabelWindow, string(w)}, u.pairs()...)...)
}

// SpendLimit records a spend limit set at the provider, USD. kind names it when a provider has
// more than one (for example "extra_usage"); it may be empty.
func (b *Batch) SpendLimit(w Window, kind string, usd float64) {
	if !validWindow(w) {
		b.fail("%s: unknown window %q", MetricSpendLimitUSD, w)
		return
	}
	b.set(MetricSpendLimitUSD, false, usd, LabelWindow, string(w), LabelKind, kind)
}

// Balance records a remaining balance. kind says which pot it is ("purchased", "included",
// "granted", "topped_up", "total").
func (b *Batch) Balance(kind string, c Currency, amount float64) {
	if kind == "" {
		b.fail("balance: empty kind")
		return
	}
	switch c {
	case USD:
		b.set(MetricBalanceUSD, false, amount, LabelKind, kind)
	case CNY:
		b.set(MetricBalanceCNY, false, amount, LabelKind, kind)
	default:
		b.fail("balance: unsupported currency %q", c)
	}
}

// MonthTokens adds tokens used since the start of the calendar month (UTC).
// Calls with the same usage and token type add up.
func (b *Batch) MonthTokens(u Usage, t TokenType, n float64) {
	if !validTokenType(t) {
		b.fail("%s: unknown token type %q", MetricTokensTotal, t)
		return
	}
	b.set(MetricTokensTotal, true, n, append(u.pairs(), LabelTokenType, string(t))...)
}

// MonthRequests adds requests made since the start of the calendar month (UTC).
// Calls with the same usage add up.
func (b *Batch) MonthRequests(u Usage, n float64) {
	b.set(MetricRequestsTotal, true, n, u.pairs()...)
}

// UsageShare records the share of a window's usage that went to one surface, 0 to 1.
func (b *Batch) UsageShare(w Window, surface string, ratio float64) {
	if !validWindow(w) {
		b.fail("%s: unknown window %q", MetricUsageShareRatio, w)
		return
	}
	if surface == "" {
		b.fail("%s: empty surface", MetricUsageShareRatio)
		return
	}
	b.set(MetricUsageShareRatio, false, ratio, LabelWindow, string(w), LabelSurface, surface)
}

// Plan records the plan the provider reports. tier may be empty.
func (b *Batch) Plan(plan, tier string) {
	if plan == "" {
		b.fail("plan: empty plan name")
		return
	}
	b.set(MetricPlanInfo, false, 1, LabelPlan, plan, LabelTier, tier)
}

// set writes one series. pairs are label name, value, name, value...; empty values are dropped.
// add sums with an existing series; otherwise writing the same series twice is a mistake.
func (b *Batch) set(metric string, add bool, v float64, pairs ...string) {
	spec, ok := specFor(metric)
	if !ok {
		b.fail("unknown metric %q", metric)
		return
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		b.fail("%s: value is not a finite number", metric)
		return
	}
	labels := []Label{{LabelMetricName, metric}}
	for i := 0; i+1 < len(pairs); i += 2 {
		name, value := pairs[i], cleanLabel(pairs[i+1])
		if value == "" {
			continue
		}
		if !contains(spec.Labels, name) {
			b.fail("%s: label %q is not in the schema", metric, name)
			return
		}
		labels = append(labels, Label{name, value})
	}
	sortLabels(labels)
	key := labelKey(labels)
	if old, ok := b.series[key]; ok {
		if !add {
			b.fail("%s: the same series written twice", metric)
			return
		}
		old.Value += v
		return
	}
	b.series[key] = &Series{Labels: labels, Value: v}
}

func (b *Batch) list() []Series {
	out := make([]Series, 0, len(b.series))
	for _, s := range b.series {
		out = append(out, *s)
	}
	sortSeries(out)
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// cleanLabel removes control characters, collapses whitespace and caps the length.
func cleanLabel(v string) string {
	v = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, v)
	v = strings.Join(strings.Fields(v), " ")
	if r := []rune(v); len(r) > maxLabelRunes {
		v = string(r[:maxLabelRunes])
	}
	return v
}

func sortLabels(l []Label) {
	sort.Slice(l, func(i, j int) bool { return l[i].Name < l[j].Name })
}

func labelKey(l []Label) string {
	var b strings.Builder
	for _, x := range l {
		b.WriteString(x.Name)
		b.WriteByte(0)
		b.WriteString(x.Value)
		b.WriteByte(0)
	}
	return b.String()
}

func sortSeries(s []Series) {
	sort.Slice(s, func(i, j int) bool { return labelKey(s[i].Labels) < labelKey(s[j].Labels) })
}

// withBase returns the series with the base labels added. Base labels are never empty.
func withBase(s []Series, base []Label) ([]Series, error) {
	out := make([]Series, 0, len(s))
	for _, x := range s {
		labels := append([]Label{}, x.Labels...)
		for _, bl := range base {
			for _, l := range labels {
				if l.Name == bl.Name {
					return nil, errors.New("a series already carries base label " + bl.Name)
				}
			}
			labels = append(labels, bl)
		}
		sortLabels(labels)
		out = append(out, Series{Labels: labels, Value: x.Value})
	}
	sortSeries(out)
	return out, nil
}
