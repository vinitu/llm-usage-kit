package kit

import (
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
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
