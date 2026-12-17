package eccc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
)

var now = time.Date(2026, 11, 28, 16, 0, 0, 0, time.UTC)

const stationsJSON = `{"features":[
 {"geometry":{"type":"Point","coordinates":[-75.67,45.32,114]},"properties":{"msc_id":"6106001","name":"Ottawa/Macdonald-Cartier Interna","iata_id":"CYOW","province_territory":"Ontario"}},
 {"geometry":{"type":"Point","coordinates":[-75.72,45.38,79]},"properties":{"msc_id":"6105978","name":"OTTAWA CDA RCS","iata_id":"CXOA","province_territory":"Ontario"}},
 {"geometry":{"type":"Point","coordinates":[-79.63,43.68,173]},"properties":{"msc_id":"6158731","name":"Toronto Pearson","iata_id":"CYYZ","province_territory":"Ontario"}},
 {"geometry":{"type":"Point","coordinates":[-105.1,69.1,20]},"properties":{"msc_id":"2400602","name":"CAMBRIDGE BAY GSN","iata_id":"CXCM","province_territory":"Nunavut"}}]}`

func fake(t *testing.T, got *[]*http.Request) *Connector {
	var mu sync.Mutex // the connector fetches stations in parallel
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*got = append(*got, r)
		mu.Unlock()
		q := r.URL.Query()
		switch r.URL.Path {
		case "/collections/swob-stations/items":
			fmt.Fprint(w, stationsJSON)
		case "/collections/swob-realtime/items":
			switch q.Get("msc_id-value") {
			case "6106001":
				// Out of order on purpose; the second record lacks a 2-minute wind.
				fmt.Fprint(w, `{"numberMatched":3,"features":[
				 {"properties":{"obs_date_tm":"2026-11-28T15:00:00.000Z","stn_nam-value":"Ottawa","air_temp":3.8,"air_temp-uom":"°C","avg_wnd_spd_10m_pst2mts":10,"avg_wnd_spd_10m_pst2mts-uom":"km/h"}},
				 {"properties":{"obs_date_tm":"2026-11-28T14:00:00.000Z","stn_nam-value":"Ottawa","air_temp":3.1,"air_temp-uom":"°C","avg_wnd_spd_10m_pst2mts":null,"avg_wnd_spd_10m_pst10mts":5,"avg_wnd_spd_10m_pst10mts-uom":"m/s"}},
				 {"properties":{"obs_date_tm":"2026-11-28T14:30:00.000Z","stn_nam-value":"Ottawa","air_temp":null}}]}`)
			case "2400602":
				// Minute data in pages; the fake serves pageSize records per page.
				offset, _ := strconv.Atoi(q.Get("offset"))
				total := pageSize + 5
				var feats []string
				for i := offset; i < total && i < offset+pageSize; i++ {
					ts := now.Add(-24 * time.Hour).Add(time.Duration(i) * time.Minute / 10)
					feats = append(feats, fmt.Sprintf(`{"properties":{"obs_date_tm":%q,"air_temp":%d,"air_temp-uom":"°C"}}`, ts.Format(time.RFC3339), i))
				}
				matched := total
				if offset > 0 {
					matched = 0 // later pages don't report it reliably
				}
				fmt.Fprintf(w, `{"numberMatched":%d,"features":[%s]}`, matched, strings.Join(feats, ","))
			default:
				fmt.Fprint(w, `{"numberMatched":0,"features":[]}`)
			}
		case "/collections/weather-alerts/items":
			fmt.Fprint(w, `{"features":[
			 {"geometry":{"type":"Polygon","coordinates":[[[-65,44],[-63,44],[-63,46],[-65,46],[-65,44]]]},
			  "properties":{"alert_type":"statement","alert_code":"CFS","alert_name_en":"coastal flooding statement","alert_name_fr":"bulletin de submersion côtière",
			   "publication_datetime":"2026-11-28T08:40:55.690Z","expiration_datetime":"2026-11-28T20:00:55.690Z","feature_name_en":"Coastline of Queens County",
			   "province":"NS","alert_text_en":"Large waves.","risk_colour_en":null,"feature_id":"fea1-3112"}},
			 {"geometry":{"type":"MultiPolygon","coordinates":[[[[-76,45],[-75,45],[-75,46],[-76,46],[-76,45]]]]},
			  "properties":{"alert_type":"warning","alert_name_en":"snowfall warning","publication_datetime":"2026-11-28T10:00:00Z",
			   "feature_name_en":"Ottawa North","province":"ON","risk_colour_en":"yellow"}}]}`)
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

func paths(reqs []*http.Request) []string {
	out := make([]string, len(reqs))
	for i, r := range reqs {
		out[i] = r.URL.Path
	}
	return out
}

func TestObservationsByICAOWithFallbackElements(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	frames, err := c.Query(context.Background(), q(map[string]string{"station": "yow", "variables": "temperature,wind_speed,pressure"},
		now.Add(-60*24*time.Hour), now.Add(time.Hour)), connectors.ConnectorConfig{})
	require.NoError(t, err)

	obs := got[len(got)-1].URL.Query()
	assert.Equal(t, "6106001", obs.Get("msc_id-value"), "YOW resolves through the station list")
	assert.Equal(t, now.Add(-retention).Format(time.RFC3339)+"/"+now.Format(time.RFC3339), obs.Get("datetime"))
	assert.Equal(t, "true", obs.Get("skipGeometry"))
	assert.Contains(t, obs.Get("properties"), "avg_wnd_spd_10m_pst10mts-uom")

	require.Len(t, frames, 2, "pressure isn't reported")
	temp := frames[0]
	require.Equal(t, 2, temp.Rows(), "null temperatures are skipped")
	t0, _ := temp.Fields[0].ConcreteAt(0)
	assert.Equal(t, time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC), t0, "sorted oldest first")
	stn, _ := temp.FieldByName("station_name")
	name, _ := stn.ConcreteAt(0)
	assert.Equal(t, "Ottawa/Macdonald-Cartier Interna", name)
	assert.NotEmpty(t, temp.Meta.Notices, "older than 30 days is empty")

	wind := frames[1]
	w0, _ := wind.Fields[1].ConcreteAt(0)
	w1, _ := wind.Fields[1].ConcreteAt(1)
	assert.InDelta(t, 18.0, w0, 1e-9, "falls back to the 10-minute mean, m/s -> km/h")
	assert.InDelta(t, 10.0, w1, 1e-9)
}

func TestObservationsNearestStation(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	_, err := c.Query(context.Background(), q(map[string]string{"lat": "43.7", "lon": "-79.6"}, now.Add(-time.Hour), now), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, "6158731", got[len(got)-1].URL.Query().Get("msc_id-value"), "Toronto Pearson")

	_, err = c.Query(context.Background(), q(map[string]string{"lat": "x", "lon": "-79.6"}, now.Add(-time.Hour), now), connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, "decimal degrees")
	_, err = c.Query(context.Background(), q(map[string]string{"variables": "snow"}, now.Add(-time.Hour), now), connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, `unknown variable "snow"`)
	frames, err := c.Query(context.Background(), q(map[string]string{"station": "CYOW", "variables": "temperature,wind_chill"}, now.Add(-2*time.Hour), now), connectors.ConnectorConfig{})
	require.NoError(t, err, "NWS-only variables are skipped")
	assert.Len(t, frames, 1)
}

func TestObservationsPageAndThin(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	p := q(map[string]string{"station": "2400602"}, now.Add(-2*24*time.Hour), now)
	frames, err := c.Query(context.Background(), p, connectors.ConnectorConfig{})
	require.NoError(t, err)
	obsReqs := 0
	for _, r := range got {
		if r.URL.Path == "/collections/swob-realtime/items" {
			obsReqs++
		}
	}
	assert.Equal(t, 2, obsReqs, "two pages")
	assert.Equal(t, pageSize+5, frames[0].Rows())

	p.Interval = connectors.Interval{Duration: time.Hour}
	frames, err = c.Query(context.Background(), p, connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, 17, frames[0].Rows(), "one point per hour over ~16.7 hours of 6-second data")
}

func TestUnknownStationGetsNotice(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	frames, err := c.Query(context.Background(), q(map[string]string{"station": "9999999"}, now.Add(-time.Hour), now), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Contains(t, frames[0].Meta.Notices[0].Text, "No observations from station 9999999")
}

func TestSearchStations(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	opts, err := c.SearchStations(context.Background(), "ottawa")
	require.NoError(t, err)
	require.Len(t, opts, 2)
	assert.Equal(t, "6105978", opts[0].Value, "sorted by name")
	assert.Equal(t, "CYOW · Ontario · 6106001", opts[1].Description)

	opts, err = c.SearchStations(context.Background(), "cyyz")
	require.NoError(t, err)
	require.Len(t, opts, 1)
	assert.Equal(t, "Toronto Pearson", opts[0].Label)
	_, _ = c.SearchStations(context.Background(), "")
	assert.Equal(t, []string{"/collections/swob-stations/items"}, paths(got), "the station list is cached")
}

func TestAlertsRankedWithCentroids(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	frames, err := c.Query(context.Background(), q(map[string]string{"dataset": "alerts", "province": "on", "lat": "45.4", "lon": "-75.7"}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	aq := got[0].URL.Query()
	assert.Equal(t, "ON", aq.Get("province"))
	assert.Equal(t, "en", aq.Get("lang"))
	assert.Equal(t, "-75.7100,45.3900,-75.6900,45.4100", aq.Get("bbox"))

	f := frames[0]
	require.Equal(t, 2, f.Rows())
	field := func(name string, i int) any {
		fd, _ := f.FieldByName(name)
		v, _ := fd.ConcreteAt(i)
		return v
	}
	assert.Equal(t, "snowfall warning", field("alert", 0), "warnings first")
	assert.Equal(t, int64(3), field("type_rank", 0))
	assert.Equal(t, "yellow", field("risk_colour", 0))
	assert.Equal(t, 45.5, field("latitude", 0))
	assert.Equal(t, -64.0, field("longitude", 1))
	assert.Equal(t, "Large waves.", field("text", 1))
	assert.Equal(t, "", field("risk_colour", 1), "null colour is empty")

	frames, err = c.Query(context.Background(), q(map[string]string{"dataset": "alerts", "lang": "fr"}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	v, _ := frames[0].Fields[1].ConcreteAt(1)
	assert.Equal(t, "bulletin de submersion côtière", v)
}

func TestAlertsAllAndUnknownProvince(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	for _, prov := range []string{"all", "*", "All"} {
		_, err := c.Query(context.Background(), q(map[string]string{"dataset": "alerts", "province": prov}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
		require.NoError(t, err)
		assert.Empty(t, got[len(got)-1].URL.Query().Get("province"), prov)
	}
	_, err := c.Query(context.Background(), q(map[string]string{"dataset": "alerts", "province": "All of Canada"}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, `unknown province "All of Canada"`)
}

func TestCurrentUsesNewestValueOfEachVariable(t *testing.T) {
	var got []*http.Request
	c := fake(t, &got)
	frames, err := c.Query(context.Background(), q(map[string]string{"dataset": "current", "stations": "CYOW,9999999"}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	var obs *http.Request
	for _, r := range got {
		if r.URL.Path == "/collections/swob-realtime/items" && r.URL.Query().Get("msc_id-value") == "6106001" {
			obs = r
		}
	}
	require.NotNil(t, obs)
	assert.Equal(t, "-obs_date_tm", obs.URL.Query().Get("sortby"))
	assert.Equal(t, now.Add(-currentWindow).Format(time.RFC3339)+"/"+now.Format(time.RFC3339), obs.URL.Query().Get("datetime"))

	f := frames[0]
	require.Equal(t, 1, f.Rows())
	assert.Contains(t, f.Meta.Notices[0].Text, "9999999")
	get := func(name string) any {
		fd, _ := f.FieldByName(name)
		require.NotNil(t, fd, name)
		v, _ := fd.ConcreteAt(0)
		return v
	}
	assert.Equal(t, "eccc", get("source"))
	assert.Equal(t, "CYOW", get("station"), "the id as asked for")
	assert.Equal(t, "Ottawa/Macdonald-Cartier Interna", get("station_name"))
	assert.Equal(t, 45.32, get("latitude"))
	assert.Equal(t, 3.8, get("temperature"), "the first (newest) record")
	assert.Equal(t, 10.0, get("wind_speed"))
	assert.Equal(t, time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC), get("time"))
}
