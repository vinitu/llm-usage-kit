package remotewrite

import (
	"encoding/binary"
	"errors"
	"math"
)

func appendUvarint(b []byte, v uint64) []byte {
	return binary.AppendUvarint(b, v)
}

func appendBytesField(b []byte, field int, payload []byte) []byte {
	b = appendUvarint(b, uint64(field)<<3|2)
	b = appendUvarint(b, uint64(len(payload)))
	return append(b, payload...)
}

// marshal encodes the series, every one with the same timestamp (milliseconds).
func marshal(series []Series, timestampMs int64) []byte {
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

// unmarshal reads back what marshal wrote: series and their timestamps.
func unmarshal(b []byte) ([]Series, []int64, error) {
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
