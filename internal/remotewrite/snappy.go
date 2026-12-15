package remotewrite

import (
	"encoding/binary"
	"errors"
)

// maxLiteral is the longest literal element written. The format allows more, but 64 KiB matches
// what snappy encoders themselves produce.
const maxLiteral = 1 << 16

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
		default: // m < 1<<16, because n is at most maxLiteral
			out = append(out, 61<<2, byte(m), byte(m>>8))
		}
		out = append(out, data[:n]...)
		data = data[n:]
	}
	return out
}

var errSnappy = errors.New("snappy: not a literal-only block")

// snappyDecode is the inverse of snappyEncode. It accepts literal elements only, which is all
// snappyEncode writes; it exists for Decode, which a dry run uses to read its own payload back.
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
