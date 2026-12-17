package cwop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/memo"
)

var now = time.Date(2026, 11, 29, 17, 0, 0, 0, time.UTC)

func rec(v, id string, lat, lon float64, t, val, qc string) string {
	return fmt.Sprintf(`<record var="%s" shef_id="%s" elev="10.00" lat="%.4f" lon="%.4f" ObTime="%s" provider="APRSWXNET" data_value="%s" QCD="%s" QCA="0" QCR="0" />`,
		v, id, lat, lon, t, val, qc)
}

func page(recs ...string) string {
	return `<?xml version="1.0" ?><mesonet>` + "\n" + strings.Join(recs, "\n") + "\n</mesonet>"
}

const noData = `<!DOCTYPE html><html><body><h3><PRE> No matching data found.</PRE></h3></body></html>`

type fakeMadis struct {
	mu  sync.Mutex
	got []url.Values
}

func (f *fakeMadis) queries() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values(nil), f.got...)
}

func fake(t *testing.T) (*Connector, *fakeMadis) {
	fm := &fakeMadis{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		fm.mu.Lock()
		fm.got = append(fm.got, q)
		fm.mu.Unlock()
		switch {
		case q.Get("dfltrsel") == "1": // area: two stations near Ottawa, one far
			fmt.Fprint(w, page(
				rec("V-T", "AS100", 45.42, -75.70, "2026-11-29T16:50", "270.15", "V"),
				rec("V-FF", "AS100", 45.42, -75.70, "2026-11-29T16:50", "5.0", "S"),
				rec("V-DD", "AS100", 45.42, -75.70, "2026-11-29T16:50", "225", "S"),
				rec("V-ALTSE", "AS100", 45.42, -75.70, "2026-11-29T16:50", "101500", "S"),
				rec("V-T", "AS200", 45.50, -75.60, "2026-11-29T16:40", "268.15", "V"),
				rec("V-RH", "AS200", 45.50, -75.60, "2026-11-29T16:40", "-99999.000000", "Z"),
				rec("V-T", "AS300", 45.60, -74.80, "2026-11-29T16:40", "260.15", "X"), // QC failed
				rec("V-T", "AS400", 45.95, -74.90, "2026-11-29T16:45", "265.15", "V"), // outside 25 km
			))
		case q.Get("stanam") == "AS100" && q.Get("recwin") == "4" && q.Get("time") == "0" && q.Get("minbck") == "-179":
			fmt.Fprint(w, page(
				rec("V-T", "AS100", 45.42, -75.70, "2026-11-29T16:40", "271.15", "V"),
				rec("V-T", "AS100", 45.42, -75.70, "2026-11-29T16:50", "270.15", "V"),
				rec("V-TD", "AS100", 45.42, -75.70, "2026-11-29T16:50", "268.15", "V"),
			))
		case q.Get("stanam") == "AS100" && q.Get("recwin") == "4":
			// Observation chunks: one temperature at the end of each window.
			end := now
			if at := q.Get("time"); at != "0" {
				end, _ = time.Parse("20060102_1504", at)
			}
			fmt.Fprint(w, page(
				rec("V-T", "AS100", 45.42, -75.70, end.Add(-10*time.Minute).Format("2006-01-02T15:04"), "273.15", "V"),
				rec("V-FF", "AS100", 45.42, -75.70, end.Add(-10*time.Minute).Format("2006-01-02T15:04"), "1", "V"),
			))
		default:
			fmt.Fprint(w, noData)
		}
	}))
	t.Cleanup(srv.Close)
	c := NewWithBaseURL(srv.URL)
	c.now = func() time.Time { return now }
	return c, fm
}

func col(t *testing.T, f *data.Frame, name string) *data.Field {
	t.Helper()
	fd, _ := f.FieldByName(name)
	require.NotNil(t, fd, name)
	return fd
}

func TestCurrentAreaFiltersByRadiusAndQC(t *testing.T) {
	c, fm := fake(t)
	frames, err := c.Query(context.Background(), connectors.QueryParams{Params: map[string]string{
		"dataset": "current", "lat": "45.42", "lon": "-75.70"}}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Len(t, frames, 1)
	f := frames[0]
	assert.Equal(t, 2, f.Rows(), "AS300 failed QC, AS400 is outside 25 km")
	assert.Equal(t, "AS100", col(t, f, "station").At(0), "nearest first")
	assert.Equal(t, "cwop", col(t, f, "source").At(0))
	assert.InDelta(t, -3.0, *col(t, f, "temperature").At(0).(*float64), 1e-9, "kelvin to °C")
	assert.InDelta(t, 18.0, *col(t, f, "wind_speed").At(0).(*float64), 1e-9, "m/s to km/h")
	assert.InDelta(t, 1015.0, *col(t, f, "mslp").At(0).(*float64), 1e-9, "Pa to hPa")
	assert.Equal(t, "SW 18 km/h", col(t, f, "wind").At(0))
	assert.Nil(t, col(t, f, "humidity").At(1), "-99999 is missing")
	assert.Equal(t, 0.0, *col(t, f, "distance_km").At(0).(*float64))

	q := fm.queries()[0]
	assert.Equal(t, "APRSWXNET", q.Get("pvd"))
	assert.Equal(t, "3", q.Get("recwin"), "latest only")
	assert.Equal(t, "45.1948", q.Get("latll"))
}

func TestCurrentBBoxAndValidation(t *testing.T) {
	c, _ := fake(t)
	frames, err := c.Query(context.Background(), connectors.QueryParams{Params: map[string]string{
		"dataset": "current", "bbox": "45,-76,46,-74"}}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, 3, frames[0].Rows(), "no radius filter on a bbox")
	_, hasDist := frames[0].FieldByName("distance_km")
	assert.Equal(t, -1, hasDist)

	for params, want := range map[string]string{
		"bbox=46,-76,45,-74":            "south must be below north",
		"bbox=1,2,3":                    "south,west,north,east",
		"lat=45&lon=-75&radius_km=9999": "radius_km must be",
		"":                              "give station ids",
	} {
		vals, _ := url.ParseQuery(params)
		p := map[string]string{"dataset": "current"}
		for k := range vals {
			p[k] = vals.Get(k)
		}
		_, err := c.Query(context.Background(), connectors.QueryParams{Params: p}, connectors.ConnectorConfig{})
		assert.ErrorContains(t, err, want, params)
	}
}

func TestCurrentStationsTakesNewestAndReportsMissing(t *testing.T) {
	c, _ := fake(t)
	frames, err := c.Query(context.Background(), connectors.QueryParams{Params: map[string]string{
		"dataset": "current", "stations": "as100, AS999"}}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	f := frames[0]
	require.Equal(t, 1, f.Rows())
	assert.InDelta(t, -3.0, *col(t, f, "temperature").At(0).(*float64), 1e-9, "16:50 beats 16:40")
	assert.Equal(t, time.Date(2026, 11, 29, 16, 50, 0, 0, time.UTC), *col(t, f, "time").At(0).(*time.Time))
	require.Len(t, f.Meta.Notices, 1)
	assert.Contains(t, f.Meta.Notices[0].Text, "AS999")

	lat, lon, err := c.Locate(context.Background(), "as100")
	require.NoError(t, err)
	assert.Equal(t, [2]float64{45.42, -75.70}, [2]float64{lat, lon})
}

func TestObservationsChunkTheRange(t *testing.T) {
	c, fm := fake(t)
	frames, err := c.Query(context.Background(), connectors.QueryParams{
		Params:    map[string]string{"dataset": "observations", "station": "AS100", "variables": "temperature,wind_speed,visibility"},
		TimeRange: data.TimeRange{From: now.Add(-9 * time.Hour), To: now},
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Len(t, frames, 2, "visibility is an NWS/ECCC variable: skipped, not an error")
	assert.Equal(t, 4, frames[0].Rows(), "one point per chunk")
	v, _ := frames[0].Fields[1].ConcreteAt(0)
	assert.InDelta(t, 0.0, v, 1e-9)

	var times []string
	for _, q := range fm.queries() {
		times = append(times, q.Get("time")+q.Get("minbck"))
	}
	// 15:00-17:00 live, then fixed 3-hour UTC chunks back to 08:00.
	assert.ElementsMatch(t, []string{"0-119", "20261129_1500-179", "20261129_1200-179", "20261129_0900-179"}, times)

	// Finished chunks are cached; only the live one is asked again.
	c.pages = memo.New[string, []record](0)
	_, err = c.Query(context.Background(), connectors.QueryParams{
		Params:    map[string]string{"dataset": "observations", "station": "AS100"},
		TimeRange: data.TimeRange{From: now.Add(-9 * time.Hour), To: now},
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Len(t, fm.queries(), 5)

	_, err = c.Query(context.Background(), connectors.QueryParams{Params: map[string]string{
		"dataset": "observations", "station": "AS100", "variables": "snow"}}, connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, `unknown variable "snow"`)
}

func TestObservationsCapAt12Hours(t *testing.T) {
	c, fm := fake(t)
	frames, err := c.Query(context.Background(), connectors.QueryParams{
		Params:    map[string]string{"dataset": "observations", "station": "AS100"},
		TimeRange: data.TimeRange{From: now.Add(-6 * 24 * time.Hour), To: now},
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Len(t, fm.queries(), 5, "17:00 back to 05:00")
	require.NotEmpty(t, frames[0].Meta.Notices)
	assert.Contains(t, frames[0].Meta.Notices[0].Text, "12 hours")
}

func TestPanelsOpenedTogetherShareRequests(t *testing.T) {
	c, fm := fake(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := c.Query(context.Background(), connectors.QueryParams{Params: map[string]string{
				"dataset": "current", "lat": "45.42", "lon": "-75.70"}}, connectors.ConnectorConfig{})
			assert.NoError(t, err)
		}()
	}
	wg.Wait()
	assert.Len(t, fm.queries(), 1)
}
