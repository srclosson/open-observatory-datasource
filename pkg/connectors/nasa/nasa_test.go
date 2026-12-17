package nasa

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

func fake(t *testing.T, got *[]url.URL) *Connector {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = append(*got, *r.URL)
		switch r.URL.Path {
		case "/power/temporal/daily/point":
			if r.URL.Query().Get("latitude") == "95" {
				w.WriteHeader(422)
				fmt.Fprint(w, `{"detail":[{"loc":["query","latitude"],"msg":"Input should be less than or equal to 90"}]}`)
				return
			}
			fmt.Fprint(w, `{"properties":{"parameter":{"T2M":{"20261120":7.96,"20261121":5.93,"20261125":-999.0}}},
			  "parameters":{"T2M":{"units":"C","longname":"Temperature at 2 Meters"}}}`)
		case "/power/temporal/monthly/point":
			fmt.Fprint(w, `{"properties":{"parameter":{"T2M":{"202001":-9.2,"202002":-9.1,"202013":6.4}}},"parameters":{"T2M":{"units":"C","longname":"Temperature at 2 Meters"}}}`)
		case "/eonet/events":
			fmt.Fprint(w, `{"events":[
			 {"id":"E1","title":"Wildfire A","closed":"2026-11-25T00:00:00Z","categories":[{"title":"Wildfires"}],"sources":[{"url":"https://gdacs.example/1"}],
			  "geometry":[{"magnitudeValue":10,"magnitudeUnit":"hectare","date":"2026-11-20T00:00:00Z","type":"Point","coordinates":[30,10]},
			              {"magnitudeValue":6357,"magnitudeUnit":"hectare","date":"2026-11-24T19:00:00Z","type":"Point","coordinates":[31.4,10.04]}]},
			 {"id":"E2","title":"Iceberg","closed":null,"categories":[{"title":"Sea and Lake Ice"}],"link":"https://eonet.example/E2",
			  "geometry":[{"date":"2026-11-22T00:00:00Z","type":"Polygon","coordinates":[[[0,0],[2,0],[2,2],[0,2]]]}]}]}`)
		case "/gistemp/GLB.Ts+dSST.csv":
			fmt.Fprint(w, "Land-Ocean: Global Means\nYear,Jan,Feb,Mar,Apr,May,Jun,Jul,Aug,Sep,Oct,Nov,Dec,J-D,D-N\n"+
				"2025,1.1,1.2,1.3,1.1,1.1,1.1,1.2,1.3,1.3,1.4,1.2,1.2,1.21,1.2\n"+
				"2026,1.08,1.23,***,***,***,***,***,***,***,***,***,***,***,***\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c := NewWithEndpoints(Endpoints{POWER: srv.URL + "/power", EONET: srv.URL + "/eonet", GISTEMP: srv.URL + "/gistemp"})
	c.now = func() time.Time { return time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC) }
	return c
}

func q(params map[string]string, from, to time.Time) connectors.QueryParams {
	return connectors.QueryParams{Params: params, TimeRange: data.TimeRange{From: from, To: to}}
}

func TestPOWERDailySkipsFillValues(t *testing.T) {
	var got []url.URL
	c := fake(t, &got)
	frames, err := c.Query(context.Background(), q(map[string]string{"dataset": "power", "parameters": "t2m"},
		time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, "20261113", got[0].Query().Get("start"))
	assert.Equal(t, "20261127", got[0].Query().Get("end"), "never asks for the future")
	assert.Equal(t, "45.42", got[0].Query().Get("latitude"))
	require.Len(t, frames, 1)
	assert.Equal(t, "Temperature at 2 Meters", frames[0].Name)
	assert.Equal(t, 2, frames[0].Rows(), "-999 is skipped")
}

func TestPOWERLongRangesUseMonthlyData(t *testing.T) {
	var got []url.URL
	c := fake(t, &got)
	frames, err := c.Query(context.Background(), q(map[string]string{"dataset": "power"},
		time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, "/power/temporal/monthly/point", got[0].Path)
	assert.Equal(t, "2025", got[0].Query().Get("end"), "monthly data covers complete years")
	assert.Equal(t, 2, frames[0].Rows(), "month 13 (annual mean) is skipped")
}

func TestPOWERReportsValidationMessages(t *testing.T) {
	var got []url.URL
	c := fake(t, &got)
	_, err := c.Query(context.Background(), q(map[string]string{"lat": "95"}, time.Time{}, time.Time{}), connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, "latitude \"95\" must be a number between -90 and 90")
}

func TestEONETUsesLatestGeometry(t *testing.T) {
	var got []url.URL
	c := fake(t, &got)
	frames, err := c.Query(context.Background(), q(map[string]string{"dataset": "eonet", "categories": "wildfires, seaLakeIce"},
		time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, "wildfires,seaLakeIce", got[0].Query().Get("category"))
	assert.Equal(t, "all", got[0].Query().Get("status"))
	f := frames[0]
	require.Equal(t, 2, f.Rows())
	lat, _ := f.Fields[3].ConcreteAt(0)
	mag, _ := f.Fields[5].ConcreteAt(0)
	src, _ := f.Fields[9].ConcreteAt(0)
	assert.Equal(t, 10.04, lat)
	assert.Equal(t, 6357.0, mag)
	assert.Equal(t, "https://gdacs.example/1", src)
	lat2, _ := f.Fields[3].ConcreteAt(1)
	assert.Equal(t, 1.0, lat2, "polygon center")
}

func TestGISTEMPMonthlyAndAnnual(t *testing.T) {
	var got []url.URL
	c := fake(t, &got)
	from, to := time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	frames, err := c.Query(context.Background(), q(map[string]string{"dataset": "gistemp"}, from, to), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, 14, frames[0].Rows(), "12 months of 2025 + 2 of 2026; *** skipped")
	frames, err = c.Query(context.Background(), q(map[string]string{"dataset": "gistemp", "resolution": "annual"}, from, to), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, 1, frames[0].Rows())
	assert.Len(t, got, 1, "the CSV is cached")
	_, err = c.Query(context.Background(), q(map[string]string{"dataset": "gistemp", "region": "XX"}, from, to), connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, "unknown GISTEMP region")
}
