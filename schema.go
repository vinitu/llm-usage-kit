package kit

// Metric names. These are the only metric names an exporter built on this module can emit:
// the Batch methods write them, and an exporter never spells a metric name itself.
const (
	MetricLimitUsedRatio      = "llm_limit_used_ratio"
	MetricLimitResetTimestamp = "llm_limit_reset_timestamp_seconds"
	MetricLimitQuota          = "llm_limit_quota"
	MetricLimitRemaining      = "llm_limit_remaining"
	MetricLimitUnlimited      = "llm_limit_unlimited"
	MetricLimitOverage        = "llm_limit_overage"
	MetricSpendUSD            = "llm_spend_usd"
	MetricSpendLimitUSD       = "llm_spend_limit_usd"
	MetricBudgetUSD           = "llm_budget_usd"
	MetricBalanceUSD          = "llm_balance_usd"
	MetricBalanceCNY          = "llm_balance_cny"
	MetricTokensTotal         = "llm_tokens_total"
	MetricRequestsTotal       = "llm_requests_total"
	MetricUsageShareRatio     = "llm_usage_share_ratio"
	MetricPlanInfo            = "llm_plan_info"
	MetricExporterSuccess     = "llm_exporter_success"
	MetricExporterLastSuccess = "llm_exporter_last_success_timestamp_seconds"
	MetricExporterDuration    = "llm_exporter_duration_seconds"
)

// Label names.
const (
	LabelMetricName = "__name__"
	LabelJob        = "job"
	LabelInstance   = "instance"
	LabelProvider   = "provider"
	LabelAccount    = "account"
	LabelLimit      = "limit"
	LabelWindow     = "window"
	LabelScope      = "scope"
	LabelProject    = "project"
	LabelConsumer   = "consumer"
	LabelAPIKey     = "api_key"
	LabelModel      = "model"
	LabelTokenType  = "token_type"
	LabelKind       = "kind"
	LabelSurface    = "surface"
	LabelPlan       = "plan"
	LabelTier       = "tier"
	LabelSource     = "source"
)

// BaseLabels are put on every series by Run. An exporter cannot set them.
var BaseLabels = []string{LabelJob, LabelInstance, LabelProvider, LabelAccount}

// Window is the period a limit, a spend figure or a share belongs to.
// The values name the kind of period, not its length: providers do not all document the length
// of a "session", and a label must not claim what nobody measured.
type Window string

// Windows.
const (
	WindowSession Window = "session" // a rolling window of a few hours (Claude: 5 h)
	WindowDay     Window = "day"
	WindowWeek    Window = "week"
	WindowMonth   Window = "month"
)

// TokenType values are disjoint: their sum is the total number of tokens.
// "input" is the uncached input only, even where the provider's own input figure includes the
// cached part.
type TokenType string

// Token types.
const (
	TokenInput       TokenType = "input"
	TokenCachedInput TokenType = "cached_input"
	TokenCacheWrite  TokenType = "cache_write"
	TokenOutput      TokenType = "output"
	TokenInputAudio  TokenType = "input_audio"
	TokenOutputAudio TokenType = "output_audio"
)

// Currency of a balance. Money is never converted: each currency has its own metric.
type Currency string

// Currencies.
const (
	USD Currency = "USD"
	CNY Currency = "CNY"
)

// MetricSpec describes one metric of the schema.
type MetricSpec struct {
	Name   string
	Type   string // gauge or counter, as Prometheus would call it
	Help   string
	Labels []string // labels besides BaseLabels; any of them may be absent on a series
}

// Metrics is the whole schema. The README documents exactly this list; a test checks it.
var Metrics = []MetricSpec{
	{MetricLimitUsedRatio, "gauge", "Used share of a provider limit, 0 to 1 (above 1 when the provider allows overage).", []string{LabelLimit, LabelWindow, LabelScope}},
	{MetricLimitResetTimestamp, "gauge", "When the limit window resets, unix seconds.", []string{LabelLimit, LabelWindow, LabelScope}},
	{MetricLimitQuota, "gauge", "Size of a counted quota (requests, interactions) in its window.", []string{LabelLimit, LabelWindow, LabelScope}},
	{MetricLimitRemaining, "gauge", "What is left of a counted quota in its window.", []string{LabelLimit, LabelWindow, LabelScope}},
	{MetricLimitUnlimited, "gauge", "1 when the provider reports the limit as unlimited, else 0.", []string{LabelLimit, LabelWindow, LabelScope}},
	{MetricLimitOverage, "gauge", "Units used beyond the quota in the current window.", []string{LabelLimit, LabelWindow, LabelScope}},
	{MetricSpendUSD, "gauge", "Money spent in the current window, USD.", []string{LabelWindow, LabelProject, LabelConsumer, LabelAPIKey, LabelModel}},
	{MetricSpendLimitUSD, "gauge", "Spend limit set at the provider for the window, USD.", []string{LabelWindow, LabelKind}},
	{MetricBudgetUSD, "gauge", "Own budget for the window, USD, from the BUDGET_USD variable.", []string{LabelWindow, LabelScope}},
	{MetricBalanceUSD, "gauge", "Remaining prepaid balance or credits, USD.", []string{LabelKind}},
	{MetricBalanceCNY, "gauge", "Remaining prepaid balance or credits, CNY.", []string{LabelKind}},
	{MetricTokensTotal, "counter", "Tokens since the start of the calendar month (UTC); resets on the 1st.", []string{LabelProject, LabelConsumer, LabelAPIKey, LabelModel, LabelTokenType}},
	{MetricRequestsTotal, "counter", "Requests since the start of the calendar month (UTC); resets on the 1st.", []string{LabelProject, LabelConsumer, LabelAPIKey, LabelModel}},
	{MetricUsageShareRatio, "gauge", "Share of a window's usage that went to one surface (app, client), 0 to 1.", []string{LabelWindow, LabelSurface}},
	{MetricPlanInfo, "gauge", "Always 1; the labels name the plan the provider reports.", []string{LabelPlan, LabelTier}},
	{MetricExporterSuccess, "gauge", "1 when the source was read in this run, 0 when it failed.", []string{LabelSource}},
	{MetricExporterLastSuccess, "gauge", "When the source was last read successfully, unix seconds. Sent only on success.", []string{LabelSource}},
	{MetricExporterDuration, "gauge", "How long the run took to read all sources, seconds.", nil},
}

func specFor(name string) (MetricSpec, bool) {
	for _, m := range Metrics {
		if m.Name == name {
			return m, true
		}
	}
	return MetricSpec{}, false
}

func validWindow(w Window) bool {
	switch w {
	case WindowSession, WindowDay, WindowWeek, WindowMonth:
		return true
	}
	return false
}

func validTokenType(t TokenType) bool {
	switch t {
	case TokenInput, TokenCachedInput, TokenCacheWrite, TokenOutput, TokenInputAudio, TokenOutputAudio:
		return true
	}
	return false
}
