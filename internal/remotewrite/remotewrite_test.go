package remotewrite

import (
	"bytes"
	"testing"

	"github.com/vinitu/llm-usage-kit/internal/reftest"
)

func TestSnappyRoundTrip(t *testing.T) {
	for _, n := range []int{0, 1, 59, 60, 61, 255, 256, 257, 65535, 65536, 65537, 200000} {
		data := bytes.Repeat([]byte("abcdefg"), n/7+1)[:n]
		enc := snappyEncode(data)
		if got := reftest.SnappyDecode(t, enc); !bytes.Equal(got, data) {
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
	body := Encode(series, 1700000000123)
	got := reftest.Decode(t, body)
	if len(got) != 2 {
		t.Fatalf("got %d series", len(got))
	}
	if got[0].Labels["model"] != "m-1" || got[0].Value != 42 || got[0].TimestampMs != 1700000000123 {
		t.Fatalf("series 0: %+v", got[0])
	}
	if got[1].Labels["__name__"] != "llm_limit_used_ratio" || got[1].Value != 0.125 {
		t.Fatalf("series 1: %+v", got[1])
	}
	raw, _ := snappyDecode(body)
	back, stamps, err := unmarshal(raw)
	if err != nil || len(back) != 2 || stamps[1] != 1700000000123 || back[1].Value != 0.125 {
		t.Fatalf("own decoder: %v %+v %v", err, back, stamps)
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	in := []Series{
		{Labels: []Label{{"__name__", "llm_plan_info"}, {"plan", "legacy"}}, Value: 1},
		{Labels: []Label{{"__name__", "llm_spend_usd"}, {"model", "a \"quoted\" name"}}, Value: -0.5},
	}
	out, stamps, err := Decode(Encode(in, 42))
	if err != nil || len(out) != 2 || len(stamps) != 2 || stamps[0] != 42 {
		t.Fatalf("%v %+v %v", err, out, stamps)
	}
	for i := range in {
		if out[i].Value != in[i].Value || len(out[i].Labels) != len(in[i].Labels) || out[i].Labels[1] != in[i].Labels[1] {
			t.Fatalf("series %d: %+v", i, out[i])
		}
	}
	if out, stamps, err := Decode(Encode(nil, 1)); err != nil || len(out) != 0 || len(stamps) != 0 {
		t.Fatalf("empty request: %v %v %v", err, out, stamps)
	}
}

func TestSnappyDecodeRefusesBrokenBlocks(t *testing.T) {
	for name, src := range map[string][]byte{
		"empty input":             {},
		"length varint cut":       {0x80},
		"literal longer than src": {3, 2 << 2, 'a'},
		"long literal, no length": {70, 60 << 2},
		"long literal cut":        {70, 60 << 2, 69, 'a'},
		"length does not match":   {5, 1 << 2, 'a', 'b'},
	} {
		if _, err := snappyDecode(src); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, _, err := Decode(src); err == nil {
			t.Errorf("%s: Decode accepted it", name)
		}
	}
}

// raw wraps a protobuf payload in a literal-only snappy block.
func raw(b ...byte) []byte { return snappyEncode(b) }

func TestDecodeRefusesBrokenMessages(t *testing.T) {
	for name, body := range map[string][]byte{
		"key varint cut":                raw(0x80),
		"varint value cut":              raw(0x08, 0x80),
		"fixed64 cut":                   raw(0x09, 1, 2, 3),
		"bytes longer than the rest":    raw(0x0a, 5, 'a'),
		"bytes length cut":              raw(0x0a, 0x80),
		"group wire type":               raw(0x0b),
		"top field is not timeseries":   raw(0x10, 1),
		"timeseries holds garbage":      raw(0x0a, 1, 0x80),
		"label holds garbage":           raw(0x0a, 3, 0x0a, 1, 0x80),
		"top field with another number": raw(0x12, 0),
	} {
		if _, _, err := Decode(body); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDecodeSkipsUnknownFields(t *testing.T) {
	// A TimeSeries with a varint field 3 (unknown), then one label; the label has an unknown
	// varint field too. Readers must skip what they do not know.
	label := []byte{0x0a, 1, 'n', 0x12, 1, 'v', 0x18, 7}
	ts := append([]byte{0x18, 9, 0x0a, byte(len(label))}, label...)
	body := raw(append([]byte{0x0a, byte(len(ts))}, ts...)...)
	out, stamps, err := Decode(body)
	if err != nil || len(out) != 1 || len(stamps) != 0 {
		t.Fatalf("%v %+v %v", err, out, stamps)
	}
	if len(out[0].Labels) != 1 || out[0].Labels[0] != (Label{"n", "v"}) {
		t.Fatalf("%+v", out[0])
	}
}
