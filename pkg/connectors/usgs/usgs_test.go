package usgs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// label reads a constant label field off a frame built by frames.Builder.
// In SDK v0.302.0 *data.Frame has no .Labels map; labels are constant
// string fields (see pkg/frames).
func label(t *testing.T, f *data.Frame, name string) string {
	t.Helper()
	fld, idx := f.FieldByName(name)
	require.GreaterOrEqual(t, idx, 0, "frame %q missing label field %q", f.Name, name)
	s, isStr := fld.At(0).(string)
	require.True(t, isStr, "label field %q is not a string", name)
	return s
}

func TestConnector_Metadata(t *testing.T) {
	c := New()
	assert.Equal(t, ID, c.ID())
	meta := c.Metadata()
	assert.Equal(t, ID, meta.ID)
	assert.Equal(t, "USGS Earthquakes", meta.Name)
	assert.Equal(t, connectors.SemanticsGeoPoint, meta.Semantics)
}

func TestConnector_DiscoverParameters(t *testing.T) {
	c := New()
	params := c.DiscoverParameters(context.Background())
	assert.Len(t, params, 1)
	assert.Equal(t, "magnitude", params[0].Name)
	assert.Equal(t, "2.5", params[0].Default)
}

func TestConnector_HealthCheck(t *testing.T) {
	tests := []struct {
		name           string
		handler        func(w http.ResponseWriter, r *http.Request)
		expectedStatus connectors.Health
		expectedErr    bool
	}{
		{
			name: "success",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			},
			expectedStatus: connectors.Health{Status: "ok"},
			expectedErr:    false,
		},
		{
			name: "error 500",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			},
			expectedStatus: connectors.Health{Status: "error"},
			expectedErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(tt.handler))
			defer server.Close()

			c := NewWithBaseURL(server.URL)
			health, err := c.HealthCheck(context.Background())

			if tt.expectedErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.expectedStatus.Status, health.Status)
		})
	}
}

func TestConnector_Query(t *testing.T) {
	// Mock GeoJSON response
	mockData := USGSResponse{
		Type: "FeatureCollection",
		Features: []earthquakeFeature{
			{
				Type: "Feature",
				Properties: earthquakeProperties{
					Time:  FlexTime{t: time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)},
					Mag:   4.5,
					Place: "California",
				},
				Geometry: earthquakeGeometry{Coordinates: []float64{-120.0, 37.0, 10.0}},
			},
			{
				Type: "Feature",
				Properties: earthquakeProperties{
					Time:  FlexTime{t: time.Date(2026, 11, 26, 11, 0, 0, 0, time.UTC)},
					Mag:   3.0,
					Place: "California",
				},
				Geometry: earthquakeGeometry{Coordinates: []float64{-121.0, 36.0, 15.0}},
			},
			{
				Type: "Feature",
				Properties: earthquakeProperties{
					Time:  FlexTime{t: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)},
					Mag:   2.0,
					Place: "Washington",
				},
				Geometry: earthquakeGeometry{Coordinates: []float64{-122.0, 47.0, 20.0}},
			},
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/4.5_day.geojson", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(mockData)
	}))
	defer server.Close()

	c := NewWithBaseURL(server.URL)
	p := connectors.QueryParams{
		TimeRange: data.TimeRange{
			From: time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC),
			To:   time.Date(2026, 11, 26, 23, 59, 59, 0, time.UTC),
		},
		Params: map[string]string{
			"magnitude": "4.5",
		},
	}

	c.now = func() time.Time { return time.Date(2026, 11, 26, 23, 59, 59, 0, time.UTC) }
	frames, err := c.Query(context.Background(), p, connectors.ConnectorConfig{})
	require.NoError(t, err)
	// 2 features are California, 1 is Washington → 2 groups.
	assert.Len(t, frames, 2)

	// Check California group (labels from the first feature in the group)
	caFrame := frames[0]
	assert.Equal(t, "California", label(t, caFrame, "place"))
	assert.Equal(t, "37.000000", label(t, caFrame, "lat"))
	assert.Equal(t, "-120.000000", label(t, caFrame, "lon"))
	assert.Equal(t, 2, caFrame.Fields[0].Len()) // both California features in the group

	// Check Washington group
	waFrame := frames[1]
	assert.Equal(t, "Washington", label(t, waFrame, "place"))
	assert.Equal(t, "47.000000", label(t, waFrame, "lat"))
	assert.Equal(t, "-122.000000", label(t, waFrame, "lon"))
}

func TestConnector_Query_TimeRangeFiltering(t *testing.T) {
	mockData := USGSResponse{
		Type: "FeatureCollection",
		Features: []earthquakeFeature{
			{
				Type: "Feature",
				Properties: earthquakeProperties{
					Time:  FlexTime{t: time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)},
					Mag:   4.5,
					Place: "California",
				},
				Geometry: earthquakeGeometry{Coordinates: []float64{-120.0, 37.0, 10.0}},
			},
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(mockData)
	}))
	defer server.Close()

	c := NewWithBaseURL(server.URL)
	// Query for a range that EXCLUDES the only feature
	p := connectors.QueryParams{
		TimeRange: data.TimeRange{
			From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			To:   time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		},
		Params: map[string]string{
			"magnitude": "4.5",
		},
	}

	frames, err := c.Query(context.Background(), p, connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Len(t, frames, 0)
}

func TestConnector_Query_PlaceGroupingCap(t *testing.T) {
	// Create 25 different places
	features := make([]earthquakeFeature, 25)
	for i := 0; i < 25; i++ {
		features[i] = earthquakeFeature{
			Type: "Feature",
			Properties: earthquakeProperties{
				Time:  FlexTime{t: time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)},
				Mag:   1.0,
				Place: fmt.Sprintf("Place %d", i),
			},
			Geometry: earthquakeGeometry{Coordinates: []float64{0, 0, 0}},
		}
	}

	mockData := USGSResponse{
		Type:     "FeatureCollection",
		Features: features,
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(mockData)
	}))
	defer server.Close()

	c := NewWithBaseURL(server.URL)
	p := connectors.QueryParams{
		TimeRange: data.TimeRange{
			From: time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC),
			To:   time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC),
		},
		Params: map[string]string{
			"magnitude": "1.0",
		},
	}

	frames, err := c.Query(context.Background(), p, connectors.ConnectorConfig{})
	require.NoError(t, err)

	// 20 groups for the first 20 places + 1 group for "other" (the rest 5)
	assert.Len(t, frames, 21)
}

func TestFeedWindow(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	assert.Equal(t, "day", feedWindow(now.Add(-6*time.Hour), now))
	assert.Equal(t, "week", feedWindow(now.Add(-3*24*time.Hour), now))
	assert.Equal(t, "month", feedWindow(now.Add(-20*24*time.Hour), now))
	assert.Equal(t, "day", feedWindow(time.Time{}, now))
}

func TestConnector_Query_RejectsUnknownMagnitude(t *testing.T) {
	_, err := NewWithBaseURL("http://127.0.0.1:0").Query(context.Background(), connectors.QueryParams{
		Params: map[string]string{"magnitude": "4.0/../x"},
	}, connectors.ConnectorConfig{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown magnitude")
}
