package frames

import (
	"sort"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
)

// FrameMeta carries provenance metadata for a built frame.
type FrameMeta struct {
	Semantics   connectors.MeasurementSemantics
	Unit        string
	Source      string // human-readable upstream name
	ConnectorID string
	Parameter   string // value of the query's primary parameter (e.g. "location=48.8,2.3")
	Frequency   string
}

// Builder accumulates time/value points into a data.Frame.
//
// (Ruling: SDK v0.302.0 has no Nulls mask API — nulls are nil entries in a
// []*float64 column.)
type Builder struct {
	name   string
	labels map[string]string
	ts     []time.Time
	vals   []*float64 // nil entry = null point
}

// New creates a Builder for a series named name with the given constant labels.
func New(name string, labels map[string]string) *Builder {
	return &Builder{name: name, labels: labels}
}

// Append adds a normal data point.
func (b *Builder) Append(t time.Time, v float64) {
	b.ts = append(b.ts, t)
	b.vals = append(b.vals, &v)
}

// AppendNull adds a null data point at time t. The slot is a nil *float64, so
// the SDK renders it as a null and no NaN value ever exists in the column.
func (b *Builder) AppendNull(t time.Time) {
	b.ts = append(b.ts, t)
	b.vals = append(b.vals, nil)
}

// Done finalizes the frame: Time, Value (nullable float), one constant string
// field per label key (user labels plus non-empty FrameMeta standard labels,
// deduped by key), and provenance under Meta.Custom.
func (b *Builder) Done(meta FrameMeta) *data.Frame {
	f := data.NewFrame(b.name,
		data.NewField("Time", nil, b.ts),
		data.NewField("Value", nil, b.vals),
	)

	labelValues := make(map[string]string, len(b.labels)+5)
	for k, v := range b.labels {
		labelValues[k] = v
	}
	setIfMissing := func(key, val string) {
		if val != "" {
			if _, exists := labelValues[key]; !exists {
				labelValues[key] = val
			}
		}
	}
	setIfMissing("source", meta.Source)
	setIfMissing("connector_id", meta.ConnectorID)
	setIfMissing("parameter", meta.Parameter)
	setIfMissing("unit", meta.Unit)
	setIfMissing("frequency", meta.Frequency)

	keys := make([]string, 0, len(labelValues))
	for k := range labelValues {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	n := len(b.ts)
	for _, k := range keys {
		vals := make([]string, n)
		for i := range vals {
			vals[i] = labelValues[k]
		}
		f.Fields = append(f.Fields, data.NewField(k, nil, vals))
	}

	// label_keys lists only the caller-supplied labels (the standard fields are
	// a fixed, well-known set), sorted per spec.
	userKeys := make([]string, 0, len(b.labels))
	for k := range b.labels {
		userKeys = append(userKeys, k)
	}
	sort.Strings(userKeys)

	f.SetMeta(&data.FrameMeta{
		Custom: map[string]any{
			"label_keys":   userKeys,
			"semantics":    string(meta.Semantics),
			"unit":         meta.Unit,
			"source":       meta.Source,
			"connector_id": meta.ConnectorID,
		},
	})
	return f
}
