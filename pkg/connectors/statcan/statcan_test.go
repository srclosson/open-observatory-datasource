package statcan

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
)

const metaJSON = `[{"status":"SUCCESS","object":{"productId":"14100287","cubeTitleEn":"Labour force characteristics","cubeStartDate":"1976-01-01","cubeEndDate":"2026-10-01","frequencyCode":6,
 "dimension":[
  {"dimensionPositionId":1,"dimensionNameEn":"Geography","member":[{"memberId":1,"memberNameEn":"Canada"},{"memberId":7,"parentMemberId":1,"memberNameEn":"Quebec"}]},
  {"dimensionPositionId":2,"dimensionNameEn":"Labour force characteristics","member":[{"memberId":1,"memberNameEn":"Population","memberUomCode":249},{"memberId":7,"memberNameEn":"Unemployment rate","memberUomCode":239}]}]}}]`

const codesJSON = `{"status":"SUCCESS","object":{"uom":[{"memberUomCode":239,"memberUomEn":"Percentage"},{"memberUomCode":249,"memberUomEn":"Persons"}],
 "scalar":[{"scalarFactorCode":0,"scalarFactorDescEn":"units"},{"scalarFactorCode":3,"scalarFactorDescEn":"thousands"}],
 "frequency":[{"frequencyCode":6,"frequencyDescEn":"Monthly"}]}}`

const cubesJSON = `[{"productId":14100287,"cubeTitleEn":"Labour force characteristics, monthly","cubeStartDate":"1976-01-01","cubeEndDate":"2026-10-01","archived":"2","frequencyCode":6},
 {"productId":99100001,"cubeTitleEn":"Old labour table","cubeStartDate":"1990-01-01","cubeEndDate":"2000-01-01","archived":"1","frequencyCode":6},
 {"productId":18100004,"cubeTitleEn":"Consumer Price Index, monthly","cubeStartDate":"1914-01-01","cubeEndDate":"2026-10-01","archived":"2","frequencyCode":6}]`

type fake struct {
	dataReq []map[string]any
	srv     *httptest.Server
}

func newFake(t *testing.T) (*Connector, *fake) {
	f := &fake{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/getCubeMetadata":
			fmt.Fprint(w, metaJSON)
		case "/getCodeSets":
			fmt.Fprint(w, codesJSON)
		case "/getAllCubesListLite":
			fmt.Fprint(w, cubesJSON)
		case "/getDataFromCubePidCoordAndLatestNPeriods":
			require.NoError(t, json.Unmarshal(body, &f.dataReq))
			var out []string
			for i, req := range f.dataReq {
				coord := req["coordinate"].(string)
				if coord == "7.1.0.0.0.0.0.0.0.0" { // Quebec population: pretend it doesn't exist
					out = append(out, `{"status":"FAILED","object":"no such coordinate"}`)
					continue
				}
				out = append(out, fmt.Sprintf(`{"status":"SUCCESS","object":{"productId":14100287,"coordinate":%q,"vectorId":%d,"vectorDataPoint":[
				  {"refPer":"2026-08-01","value":%d,"scalarFactorCode":3},{"refPer":"2026-09-01","value":null,"scalarFactorCode":3},{"refPer":"2026-10-01","value":%d.5,"scalarFactorCode":3}]}}`,
					coord, 100+i, i, i))
			}
			fmt.Fprint(w, "[", joinComma(out), "]")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	c := NewWithBaseURL(f.srv.URL)
	c.now = func() time.Time { return time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC) }
	return c, f
}

func joinComma(s []string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += ","
		}
		out += x
	}
	return out
}

var lastYear = data.TimeRange{From: time.Date(2025, 11, 27, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)}

func TestQueryBuildsCoordinatesAndNamesSeries(t *testing.T) {
	c, f := newFake(t)
	frames, err := c.Query(context.Background(), connectors.QueryParams{
		Params:    map[string]string{"table": "14-10-0287-01", "d1": "1,7", "d2": "7"},
		TimeRange: lastYear,
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Len(t, f.dataReq, 2)
	assert.Equal(t, "1.7.0.0.0.0.0.0.0.0", f.dataReq[0]["coordinate"])
	assert.Equal(t, "7.7.0.0.0.0.0.0.0.0", f.dataReq[1]["coordinate"])
	assert.EqualValues(t, 16, f.dataReq[0]["latestN"], "12 months at 28 days + 3")

	require.Len(t, frames, 2)
	assert.Equal(t, "Canada · Unemployment rate", frames[0].Name)
	assert.Equal(t, "Quebec · Unemployment rate", frames[1].Name)
	assert.Equal(t, 2, frames[0].Rows(), "null values are skipped")
	var unit, geo string
	for _, fld := range frames[1].Fields {
		switch fld.Name {
		case "unit":
			unit = fld.At(0).(string)
		case "Geography":
			geo = fld.At(0).(string)
		}
	}
	assert.Equal(t, "Percentage (thousands)", unit)
	assert.Equal(t, "Quebec", geo)
}

func TestQueryDefaultsAndMissingCombinations(t *testing.T) {
	c, f := newFake(t)
	frames, err := c.Query(context.Background(), connectors.QueryParams{
		Params:    map[string]string{"table": "14100287", "d1": "1,7"},
		TimeRange: lastYear,
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Len(t, f.dataReq, 2)
	assert.Equal(t, "1.1.0.0.0.0.0.0.0.0", f.dataReq[0]["coordinate"], "undeclared dimension uses its first member")
	require.Len(t, frames, 1)
	assert.Equal(t, "Canada", frames[0].Name)
	require.NotNil(t, frames[0].Meta)
	assert.Contains(t, frames[0].Meta.Notices[0].Text, "1 of the selected combinations")
}

func TestQueryOutOfRangeExplains(t *testing.T) {
	c, _ := newFake(t)
	frames, err := c.Query(context.Background(), connectors.QueryParams{
		Params:    map[string]string{"table": "14100287"},
		TimeRange: data.TimeRange{From: time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)},
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Len(t, frames, 1)
	assert.Contains(t, frames[0].Meta.Notices[0].Text, "runs from 2026-08-01 to 2026-10-01")
}

func TestQueryRejectsBadInput(t *testing.T) {
	c, _ := newFake(t)
	for params, want := range map[string]map[string]string{
		"has no member 9":  {"table": "14100287", "d1": "9"},
		"not a member ID":  {"table": "14100287", "d1": "x"},
		"not a Statistics": {"table": "123"},
	} {
		_, err := c.Query(context.Background(), connectors.QueryParams{Params: want}, connectors.ConnectorConfig{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), params)
	}
}

func TestTableMetaAndSearch(t *testing.T) {
	c, _ := newFake(t)
	tb, err := c.TableMeta(context.Background(), "14100287")
	require.NoError(t, err)
	assert.Equal(t, "14-10-0287-01", tb.Number)
	assert.Equal(t, "Monthly", tb.Frequency)
	assert.Equal(t, "Canada", tb.Dimensions[0].Members[1].Parent)

	hits, err := c.SearchTables(context.Background(), "labour")
	require.NoError(t, err)
	require.Len(t, hits, 2)
	assert.Equal(t, "14100287", hits[0].Value, "current tables rank first")
	assert.Contains(t, hits[1].Description, "archived")

	hits, _ = c.SearchTables(context.Background(), "18-10-0004-01")
	require.Len(t, hits, 1)
	assert.Equal(t, "18100004", hits[0].Value)

	hits, _ = c.SearchTables(context.Background(), "")
	assert.Equal(t, []string{"14100287", "18100004"}, []string{hits[0].Value, hits[1].Value}, "popular tables that exist")
}

func TestParseProductID(t *testing.T) {
	for in, want := range map[string]int64{"14100287": 14100287, "14-10-0287-01": 14100287, "1410028701": 14100287} {
		got, err := ParseProductID(in)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}
