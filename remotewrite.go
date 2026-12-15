package kit

import (
	"encoding/binary"
	"errors"
	"math"
)

// The remote_write body is built by hand: a minimal protobuf encoder for the Prometheus
// WriteRequest (remote write 1.0) and a snappy block encoder that writes literal elements only.
// A literal-only block is valid snappy that every decoder accepts; it is just not compressed,
// which does not matter for a few hundred series. This keeps the module free of dependencies.
//
//	WriteRequest { repeated TimeSeries timeseries = 1; }
//	TimeSeries   { repeated Label labels = 1; repeated Sample samples = 2; }
//	Label        { string name = 1; string value = 2; }
//	Sample       { double value = 1; int64 timestamp = 2; }

// maxLiteral is the longest literal element written. The format allows more, but 64 KiB matches
// what snappy encoders themselves produce.
const maxLiteral = 1 << 16

func appendUvarint(b []byte, v uint64) []byte {
	return binary.AppendUvarint(b, v)
}

func appendBytesField(b []byte, field int, payload []byte) []byte {
	b = appendUvarint(b, uint64(field)<<3|2)
	b = appendUvarint(b, uint64(len(payload)))
	return append(b, payload...)
}

// encodeWriteRequest encodes the series, every one with the same timestamp (milliseconds).
func encodeWriteRequest(series []Series, timestampMs int64) []byte {
	var out []byte
	for _, s := range series {
		var ts []byte
		for _, l := range s.Labels {
			var lb []byte
			lb = appendBytesField(lb, 1, []byte(l.Name))
			lb = appendBytesField(lb, 2, []byte(l.Value))
			ts = appendBytesField(ts, 1, lb)
		}
		sample := []byte{0x09} // field 1, wire type 1 (64-bit)
		sample = binary.LittleEndian.AppendUint64(sample, math.Float64bits(s.Value))
		sample = append(sample, 0x10) // field 2, wire type 0 (varint)
		sample = appendUvarint(sample, uint64(timestampMs))
		ts = appendBytesField(ts, 2, sample)
		out = appendBytesField(out, 1, ts)
	}
	return out
}

// snappyEncode writes a snappy block made of literal elements only.
func snappyEncode(data []byte) []byte {
	out := appendUvarint(nil, uint64(len(data)))
	for len(data) > 0 {
		n := len(data)
		if n > maxLiteral {
			n = maxLiteral
		}
		m := n - 1
		switch {
		case m < 60:
			out = append(out, byte(m)<<2)
		case m < 1<<8:
			out = append(out, 60<<2, byte(m))
		case m < 1<<16:
			out = append(out, 61<<2, byte(m), byte(m>>8))
		default:
			out = append(out, 62<<2, byte(m), byte(m>>8), byte(m>>16))
		}
		out = append(out, data[:n]...)
		data = data[n:]
	}
	return out
}

var errSnappy = errors.New("snappy: not a literal-only block")

// snappyDecode is the inverse of snappyEncode. It accepts literal elements only, which is all
// snappyEncode writes; it exists for DRY_RUN, which decodes its own payload back.
func snappyDecode(src []byte) ([]byte, error) {
	length, n := binary.Uvarint(src)
	if n <= 0 {
		return nil, errSnappy
	}
	src = src[n:]
	out := make([]byte, 0, length)
	for len(src) > 0 {
		tag := src[0]
		if tag&3 != 0 {
			return nil, errSnappy
		}
		m := int(tag >> 2)
		src = src[1:]
		if m >= 60 {
			extra := m - 59
			if len(src) < extra {
				return nil, errSnappy
			}
			m = 0
			for i := 0; i < extra; i++ {
				m |= int(src[i]) << (8 * i)
			}
			src = src[extra:]
		}
		m++
		if len(src) < m {
			return nil, errSnappy
		}
		out = append(out, src[:m]...)
		src = src[m:]
	}
	if uint64(len(out)) != length {
		return nil, errSnappy
	}
	return out, nil
}

var errProto = errors.New("protobuf: malformed WriteRequest")

type field struct {
	num     int
	wire    int
	varint  uint64
	fixed64 uint64
	bytes   []byte
}

func readFields(b []byte) ([]field, error) {
	var out []field
	for len(b) > 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 {
			return nil, errProto
		}
		b = b[n:]
		f := field{num: int(key >> 3), wire: int(key & 7)}
		switch f.wire {
		case 0:
			v, n := binary.Uvarint(b)
			if n <= 0 {
				return nil, errProto
			}
			f.varint, b = v, b[n:]
		case 1:
			if len(b) < 8 {
				return nil, errProto
			}
			f.fixed64, b = binary.LittleEndian.Uint64(b), b[8:]
		case 2:
			l, n := binary.Uvarint(b)
			if n <= 0 || uint64(len(b)-n) < l {
				return nil, errProto
			}
			f.bytes, b = b[n:n+int(l)], b[n+int(l):]
		default:
			return nil, errProto
		}
		out = append(out, f)
	}
	return out, nil
}

// decodeWriteRequest reads back what encodeWriteRequest wrote: series and their timestamps.
func decodeWriteRequest(b []byte) ([]Series, []int64, error) {
	top, err := readFields(b)
	if err != nil {
		return nil, nil, err
	}
	var series []Series
	var stamps []int64
	for _, t := range top {
		if t.num != 1 || t.wire != 2 {
			return nil, nil, errProto
		}
		s, ts, err := decodeTimeSeries(t.bytes)
		if err != nil {
			return nil, nil, err
		}
		series = append(series, s)
		stamps = append(stamps, ts...)
	}
	return series, stamps, nil
}

func decodeTimeSeries(b []byte) (Series, []int64, error) {
	var s Series
	var stamps []int64
	fs, err := readFields(b)
	if err != nil {
		return s, nil, err
	}
	for _, f := range fs {
		if f.wire != 2 {
			continue
		}
		sub, err := readFields(f.bytes)
		if err != nil {
			return s, nil, err
		}
		switch f.num {
		case 1:
			var l Label
			for _, x := range sub {
				if x.wire == 2 && x.num == 1 {
					l.Name = string(x.bytes)
				} else if x.wire == 2 && x.num == 2 {
					l.Value = string(x.bytes)
				}
			}
			s.Labels = append(s.Labels, l)
		case 2:
			for _, x := range sub {
				if x.wire == 1 && x.num == 1 {
					s.Value = math.Float64frombits(x.fixed64)
				} else if x.wire == 0 && x.num == 2 {
					stamps = append(stamps, int64(x.varint))
				}
			}
		}
	}
	return s, stamps, nil
}
