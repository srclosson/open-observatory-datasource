package nws

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
)

var now = time.Date(2026, 11, 28, 16, 0, 0, 0, time.UTC)

func fake(t *testing.T, got *[]*http.Request) *Connector {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = append(*got, r)
		switch r.URL.Path {
		case "/stations/KNYC/observations":
			// Newest first, like the API.
			fmt.Fprint(w, `{"features":[
			 {"properties":{"timestamp":"2026-11-28T15:51:00+00:00","stationName":"New York City, Central Park",
			   "temperature":{"unitCode":"wmoUnit:degC","value":8.3},
			   "windSpeed":{"unitCode":"wmoUnit:km_h-1","value":null},
			   "barometricPressure":{"unitCode":"wmoUnit:Pa","value":100340}}},
			 {"properties":{"timestamp":"2026-11-28T14:51:00+00:00","stationName":"New York City, Central Park",
			   "temperature":{"unitCode":"wmoUnit:degF","value":50},
			   "windSpeed":{"unitCode":"wmoUnit:m_s-1","value":2},
			   "barometricPressure":{"unitCode":"wmoUnit:Pa","value":100300}}}]}`)
		case "/stations/KNYC/observations/latest":
			fmt.Fprint(w, `{"geometry":{"type":"Point","coordinates":[-73.97,40.78]},"properties":{"timestamp":"2026-11-28T15:51:00+00:00",
			  "stationName":"New York City, Central Park","temperature":{"unitCode":"wmoUnit:degC","value":8.3},
			  "windSpeed":{"unitCode":"wmoUnit:km_h-1","value":14.4},"windDirection":{"unitCode":"wmoUnit:degree_(angle)","value":225},
			  "seaLevelPressure":{"unitCode":"wmoUnit:Pa","value":100260}}}`)
		case "/stations/KZZZ/observations/latest":
			w.WriteHeader(404)
			fmt.Fprint(w, `{"title":"Not Found","detail":"Station not found"}`)
		case "/stations/KZZZ/observations":
			fmt.Fprint(w, `{"features":[]}`)
		case "/points/40.7128,-74.0060":
			fmt.Fprintf(w, `{"properties":{"observationStations":"%s/gridpoints/OKX/33,42/stations"}}`, srv.URL)
		case "/gridpoints/OKX/33,42/stations":
			fmt.Fprint(w, `{"features":[{"properties":{"stationIdentifier":"KNYC"}},{"properties":{"stationIdentifier":"KLGA"}}]}`)
		case "/points/48.8566,2.3522":
			w.WriteHeader(404)
			fmt.Fprint(w, `{"title":"Data Unavailable For Requested Point","detail":"Unable to provide data for requested point 48.8566,2.3522"}`)
		case "/alerts/active":
			if r.URL.Query().Get("limit") != "" {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"title":"Bad Request","detail":"Bad Request","parameterErrors":[{"parameter":"query.limit","message":"not recognized"}]}`)
				return
			}
			fmt.Fprint(w, `{"features":[
			 {"id":"A1","geometry":null,"properties":{"event":"Dense Fog Advisory","severity":"Moderate","headline":"Fog",
			   "areaDesc":"Yakima Valley","effective":"2026-11-28T07:44:00-08:00","expires":"2026-11-28T11:00:00-08:00"}},
			 {"id":"A2","geometry":{"type":"Polygon","coordinates":[[[-120,46],[-118,46],[-118,48],[-120,48],[-120,46]]]},
			   "properties":{"event":"Winter Storm Warning","severity":"Severe","areaDesc":"Cascades",
			   "sent":"2026-11-28T06:00:00-08:00","instruction":"Avoid travel."}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c := NewWithBaseURL(srv.URL)
	c.now = func() time.Time { return now }
	return c
}

func q(params map[string]string, from, to time.Time) connectors.QueryParams {
	return connectors.QueryParams{Params: params, TimeRange: data.TimeRange{From: from, To: to}}
}

func TestObservationsConvertUnitsAndSortOldestFirst(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	frames, err := c.Query(context.Background(), q(map[string]string{"variables": "temperature, wind_speed, pressure, dewpoint"},
		now.Add(-30*24*time.Hour), now.Add(time.Hour)), connectors.ConnectorConfig{})
	require.NoError(t, err)

	require.Len(t, got, 1)
	assert.Equal(t, "open-observatory-grafana-datasource", got[0].Header.Get("User-Agent"))
	assert.Equal(t, now.Add(-retention).Format(time.RFC3339), got[0].URL.Query().Get("start"), "clamped to the retention window")
	assert.Equal(t, now.Format(time.RFC3339), got[0].URL.Query().Get("end"), "never asks for the future")

	require.Len(t, frames, 3, "dewpoint isn't reported, so it has no frame")
	temp := frames[0]
	assert.Equal(t, "Temperature", temp.Name)
	require.Equal(t, 2, temp.Rows())
	t0, _ := temp.Fields[0].ConcreteAt(0)
	v0, _ := temp.Fields[1].ConcreteAt(0)
	v1, _ := temp.Fields[1].ConcreteAt(1)
	assert.Equal(t, time.Date(2026, 11, 28, 14, 51, 0, 0, time.UTC), t0.(time.Time).UTC())
	assert.InDelta(t, 10.0, v0, 1e-9, "50 °F")
	assert.InDelta(t, 8.3, v1, 1e-9)
	require.NotEmpty(t, temp.Meta.Notices, "tells the user older times are empty")

	wind := frames[1]
	assert.Equal(t, 1, wind.Rows(), "null values are skipped")
	w0, _ := wind.Fields[1].ConcreteAt(0)
	assert.InDelta(t, 7.2, w0, 1e-9, "2 m/s")

	p0, _ := frames[2].Fields[1].ConcreteAt(0)
	assert.InDelta(t, 1003.0, p0, 1e-9, "Pa -> hPa")

	labels := map[string]string{}
	for _, f := range temp.Fields[2:] {
		v, _ := f.ConcreteAt(0)
		labels[f.Name] = v.(string)
	}
	assert.Equal(t, "KNYC", labels["station"])
	assert.Equal(t, "New York City, Central Park", labels["station_name"])
	assert.Equal(t, "temperature", labels["variable"])
}

func TestObservationsNearestStation(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	params := map[string]string{"station": "", "lat": "40.7128", "lon": "-74.006"}
	_, err := c.Query(context.Background(), q(params, now.Add(-time.Hour), now), connectors.ConnectorConfig{})
	require.NoError(t, err)
	_, err = c.Query(context.Background(), q(params, now.Add(-time.Hour), now), connectors.ConnectorConfig{})
	require.NoError(t, err)
	paths := make([]string, len(got))
	for i, r := range got {
		paths[i] = r.URL.Path
	}
	assert.Equal(t, []string{"/points/40.7128,-74.0060", "/gridpoints/OKX/33,42/stations",
		"/stations/KNYC/observations", "/stations/KNYC/observations"}, paths, "the station lookup is cached")

	_, err = c.Query(context.Background(), q(map[string]string{"lat": "48.8566", "lon": "2.3522"}, now.Add(-time.Hour), now), connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, "Unable to provide data for requested point")
	assert.ErrorContains(t, err, "United States only")
}

func TestObservationsErrorsAndNotices(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	_, err := c.Query(context.Background(), q(map[string]string{"variables": "snow"}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, `unknown variable "snow"`)

	frames, err := c.Query(context.Background(), q(map[string]string{"station": "kzzz"}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Contains(t, frames[0].Meta.Notices[0].Text, "No observations from station KZZZ")

	frames, err = c.Query(context.Background(), q(nil, now.Add(-20*24*time.Hour), now.Add(-10*24*time.Hour)), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Contains(t, frames[0].Meta.Notices[0].Text, "last 7 days")
}

func TestAlertsSortedBySeverityWithCentroids(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	frames, err := c.Query(context.Background(), q(map[string]string{"dataset": "alerts", "area": "wa, or"}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, "WA,OR", got[0].URL.Query().Get("area"))
	f := frames[0]
	require.Equal(t, 2, f.Rows())
	field := func(name string, i int) any {
		fd, _ := f.FieldByName(name)
		v, _ := fd.ConcreteAt(i)
		return v
	}
	assert.Equal(t, "Winter Storm Warning", field("event", 0), "severe first")
	assert.Equal(t, int64(3), field("severity_rank", 0))
	assert.Equal(t, 47.0, field("latitude", 0))
	assert.Equal(t, -119.0, field("longitude", 0))
	assert.Equal(t, "Avoid travel.", field("instruction", 0))
	assert.Equal(t, time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC), field("time", 0), "falls back to sent")
	latField, _ := f.FieldByName("latitude")
	assert.Nil(t, latField.At(1), "zone alerts have no geometry")
	assert.Equal(t, time.Date(2026, 11, 28, 19, 0, 0, 0, time.UTC), field("expires", 1))

	_, err = c.Query(context.Background(), q(map[string]string{"dataset": "alerts", "lat": "47.6", "lon": "-122.3"}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, url.Values{"point": {"47.6000,-122.3000"}}, got[1].URL.Query())
}

func TestCentroid(t *testing.T) {
	lat, lon, ok := Centroid([]byte(`{"type":"MultiPolygon","coordinates":[[[[0,0],[4,0],[4,2],[0,2],[0,0]]]]}`))
	assert.True(t, ok)
	assert.Equal(t, 1.0, lat)
	assert.Equal(t, 2.0, lon)
	_, _, ok = Centroid([]byte(`null`))
	assert.False(t, ok)
}

func TestAlertsAllAndUnknownArea(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	for _, area := range []string{"all", "*", "ALL", "ny, all"} {
		_, err := c.Query(context.Background(), q(map[string]string{"dataset": "alerts", "area": area}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
		require.NoError(t, err)
		assert.Empty(t, got[len(got)-1].URL.RawQuery, area)
	}
	_, err := c.Query(context.Background(), q(map[string]string{"dataset": "alerts", "area": "All states"}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, `unknown area "ALL STATES"`)
}

func TestCurrentOneRowPerStation(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	frames, err := c.Query(context.Background(), q(map[string]string{"dataset": "current", "stations": "knyc, kzzz"}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	f := frames[0]
	require.Equal(t, 1, f.Rows(), "the failed station is left out")
	assert.Contains(t, f.Meta.Notices[0].Text, "KZZZ")
	get := func(name string) any {
		fd, _ := f.FieldByName(name)
		require.NotNil(t, fd, name)
		v, _ := fd.ConcreteAt(0)
		return v
	}
	assert.Equal(t, "KNYC", get("station"))
	assert.Equal(t, "nws", get("source"))
	assert.Equal(t, "New York City, Central Park", get("station_name"))
	assert.Equal(t, 40.78, get("latitude"))
	assert.Equal(t, 8.3, get("temperature"))
	assert.InDelta(t, 1002.6, get("mslp"), 1e-9)
	assert.Equal(t, "SW 14 km/h", get("wind"))
	dew, _ := f.FieldByName("dewpoint")
	assert.Nil(t, dew.At(0), "not reported")

	_, err = c.Query(context.Background(), q(map[string]string{"dataset": "current", "stations": "kzzz"}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, "Station not found")
	_, err = c.Query(context.Background(), q(map[string]string{"dataset": "current"}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, "list one or more stations")
}

func TestCompass(t *testing.T) {
	for deg, want := range map[float64]string{0: "N", 359: "N", 225: "SW", -90: "W", 11.24: "N", 11.26: "NNE"} {
		assert.Equal(t, want, Compass(deg), deg)
	}
}
