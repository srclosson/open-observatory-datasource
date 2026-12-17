package frames_test

import (
	"math"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/frames"
)

func metaCustom(f *data.Frame) map[string]any {
	return f.Meta.Custom.(map[string]any)
}

func TestBuilderLabelsAndMetadata(t *testing.T) {
	// Ruling: brief Step 1 test chains Append().Done(), but the brief's
	// Interfaces block defines Append with no return value — interfaces win.
	b := frames.New("t2m_max", map[string]string{"unit": "celsius", "location_id": "paris"})
	b.Append(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), 5)
	f := b.Done(frames.FrameMeta{Semantics: connectors.SemanticsGauge, Unit: "celsius", Source: "Open-Meteo", ConnectorID: "open-meteo"})

	require.Equal(t, "t2m_max", f.Name)
	require.Equal(t, "Time", f.Fields[0].Name)
	require.Equal(t, "Value", f.Fields[1].Name)
	labelKeys := []string{}
	for _, fld := range f.Fields[2:] {
		require.IsType(t, data.FieldTypeString, fld.Type())
		labelKeys = append(labelKeys, fld.Name)
	}
	require.ElementsMatch(t, []string{"unit", "location_id", "source", "connector_id"}, labelKeys)
	require.Equal(t, "celsius", metaCustom(f)["unit"])
	require.Equal(t, "open-meteo", metaCustom(f)["connector_id"])
	require.Equal(t, []string{"location_id", "unit"}, metaCustom(f)["label_keys"]) // sorted user labels
}

func TestBuilderNullsNeverLeakNaN(t *testing.T) {
	b := frames.New("x", nil)
	b.Append(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), 1)
	b.AppendNull(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	b.Append(time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC), 3)
	f := b.Done(frames.FrameMeta{})
	v := f.Fields[1]
	require.Equal(t, 3, v.Len())
	require.False(t, v.NilAt(0))
	require.True(t, v.NilAt(1))
	require.False(t, v.NilAt(2))
	want := []float64{1, math.NaN(), 3}
	for i := range want {
		got, err := v.FloatAt(i)
		require.NoError(t, err)
		if math.IsNaN(want[i]) {
			require.True(t, math.IsNaN(got), "null slot %d must read NaN, got %v", i, got)
		} else {
			require.Equal(t, want[i], got)
		}
	}
}
