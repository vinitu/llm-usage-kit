// Package remotewrite builds and reads the body of a Prometheus remote_write request
// (remote write 1.0): a protobuf WriteRequest inside a snappy block.
//
// The body is built by hand: a minimal protobuf encoder for the Prometheus
// WriteRequest (remote write 1.0) and a snappy block encoder that writes literal elements only.
// A literal-only block is valid snappy that every decoder accepts; it is just not compressed,
// which does not matter for a few hundred series. This keeps the module free of dependencies.
//
//	WriteRequest { repeated TimeSeries timeseries = 1; }
//	TimeSeries   { repeated Label labels = 1; repeated Sample samples = 2; }
//	Label        { string name = 1; string value = 2; }
//	Sample       { double value = 1; int64 timestamp = 2; }
package remotewrite

// Label is one name/value pair of a series.
type Label struct {
	Name, Value string
}

// Series is one sample: its labels (the metric name is the label __name__) and its value.
type Series struct {
	Labels []Label
	Value  float64
}

// Encode returns the request body for the series, every one with the same timestamp
// (milliseconds since the epoch).
func Encode(series []Series, timestampMs int64) []byte {
	return snappyEncode(marshal(series, timestampMs))
}

// Decode reads back a body that Encode wrote: the series and the timestamp of every sample.
// It is not a general remote_write reader: it accepts literal-only snappy blocks.
func Decode(body []byte) ([]Series, []int64, error) {
	raw, err := snappyDecode(body)
	if err != nil {
		return nil, nil, err
	}
	return unmarshal(raw)
}
