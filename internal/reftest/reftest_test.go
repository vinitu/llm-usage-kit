package reftest

import (
	"bytes"
	"fmt"
	"testing"
)

// stop is what the recorder panics with, so a Fatal ends the helper the way a real test ends.
type stop struct{}

type recorder struct {
	testing.TB
	fatal string
}

func (r *recorder) Helper()           {}
func (r *recorder) Fatal(args ...any) { r.fatal = fmt.Sprint(args...); panic(stop{}) }
func (r *recorder) Fatalf(format string, args ...any) {
	r.fatal = fmt.Sprintf(format, args...)
	panic(stop{})
}

// fatalOf runs f and returns the message it failed the test with, or "".
func fatalOf(f func(testing.TB)) (msg string) {
	rec := &recorder{}
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(stop); !ok {
				panic(r)
			}
		}
		msg = rec.fatal
	}()
	f(rec)
	return ""
}

func TestSnappyDecodeReadsLiteralsAndCopies(t *testing.T) {
	// "abcdabcdabcd": a 4-byte literal, then a copy of 8 bytes from offset 4 (it overlaps itself).
	copy1 := []byte{12, 3 << 2, 'a', 'b', 'c', 'd', 1 | (8-4)<<2, 4}
	if got := SnappyDecode(t, copy1); string(got) != "abcdabcdabcd" {
		t.Fatalf("1-byte-offset copy: %q", got)
	}
	// The same text with a 2-byte-offset copy.
	copy2 := []byte{12, 3 << 2, 'a', 'b', 'c', 'd', 2 | (8-1)<<2, 4, 0}
	if got := SnappyDecode(t, copy2); string(got) != "abcdabcdabcd" {
		t.Fatalf("2-byte-offset copy: %q", got)
	}
	// A literal of 70 bytes carries its length in one extra byte.
	long := append([]byte{70, 60 << 2, 69}, bytes.Repeat([]byte{'x'}, 70)...)
	if got := SnappyDecode(t, long); len(got) != 70 {
		t.Fatalf("long literal: %d bytes", len(got))
	}
}

func TestSnappyDecodeFailsOnBrokenBlocks(t *testing.T) {
	for name, src := range map[string][]byte{
		"no length":             {},
		"length does not match": {5, 1 << 2, 'a', 'b'},
		"a 4-byte-offset copy":  {12, 3 << 2, 'a', 'b', 'c', 'd', 3 | (8-1)<<2, 4, 0, 0, 0},
	} {
		if msg := fatalOf(func(tb testing.TB) { SnappyDecode(tb, src) }); msg == "" {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDecodeReadsAWriteRequest(t *testing.T) {
	// One series: labels __name__=m and a=b, value 1.5, timestamp 1000.
	label := func(n, v string) []byte {
		l := append([]byte{0x0a, byte(len(n))}, n...)
		l = append(l, 0x12, byte(len(v)))
		l = append(l, v...)
		return append([]byte{0x0a, byte(len(l))}, l...)
	}
	sample := []byte{0x12, 12, 0x09, 0, 0, 0, 0, 0, 0, 0xf8, 0x3f, 0x10, 0xe8, 0x07}
	ts := append(label("__name__", "m"), label("a", "b")...)
	ts = append(ts, sample...)
	msg := append([]byte{0x0a, byte(len(ts))}, ts...)
	body := append([]byte{byte(len(msg)), byte(len(msg)-1) << 2}, msg...)

	got := Decode(t, body)
	if len(got) != 1 || got[0].Labels["__name__"] != "m" || got[0].Labels["a"] != "b" || got[0].Value != 1.5 || got[0].TimestampMs != 1000 {
		t.Fatalf("%+v", got)
	}
}

func TestDecodeFailsOnBrokenMessages(t *testing.T) {
	wrap := func(b ...byte) []byte { return append([]byte{byte(len(b)), byte(len(b)-1) << 2}, b...) }
	for name, body := range map[string][]byte{
		"a key that is cut":             wrap(0x80),
		"an unknown wire type":          wrap(0x0b),
		"a top field that is no series": wrap(0x10, 1),
	} {
		if msg := fatalOf(func(tb testing.TB) { Decode(tb, body) }); msg == "" {
			t.Errorf("%s: accepted", name)
		}
	}
}
