// Package reftest is an independent reader of remote_write bodies, for tests only. It shares no
// code with package remotewrite and reads snappy copy elements too, so a mistake in the encoder
// cannot hide behind the same mistake in the module's own decoder.
package reftest

import (
	"math"
	"testing"
)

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

// SnappyDecode decodes a snappy block, copy elements included.
func SnappyDecode(t testing.TB, src []byte) []byte {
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

// Series is one decoded series: its labels by name, its value and the timestamp of its sample
// (milliseconds).
type Series struct {
	Labels      map[string]string
	Value       float64
	TimestampMs int64
}

func refMessage(t testing.TB, b []byte, each func(num int, wire int, v uint64, payload []byte)) {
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

// Decode reads a remote_write body: every series with its labels, value and timestamp.
func Decode(t testing.TB, body []byte) []Series {
	t.Helper()
	var out []Series
	refMessage(t, SnappyDecode(t, body), func(num, wire int, _ uint64, ts []byte) {
		if num != 1 || wire != 2 {
			t.Fatalf("WriteRequest field %d/%d", num, wire)
		}
		s := Series{Labels: map[string]string{}}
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
				s.Labels[name] = value
			case 2:
				refMessage(t, p, func(num, _ int, v uint64, _ []byte) {
					if num == 1 {
						s.Value = math.Float64frombits(v)
					} else {
						s.TimestampMs = int64(v)
					}
				})
			}
		})
		out = append(out, s)
	})
	return out
}
