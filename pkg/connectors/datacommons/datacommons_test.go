package datacommons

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

	"github.com/openobservatory/openobservatory/pkg/connectors"
)

// Two places; California has two sources (the second must be ignored), with
// observations deliberately out of order and values as numbers and strings.
const sampleResponse = `{
  "byVariable": {"Count_Person": {"byEntity": {
    "geoId/06": {"orderedFacets": [
      {"facetId": "f1", "earliestDate": "2019", "latestDate": "2022", "observations": [
        {"date": "2022", "value": 39029342}, {"date": "2019", "value": "39512223"}, {"date": "2021", "value": 39142991}]},
      {"facetId": "f2", "observations": [{"date": "2021", "value": 1}]}]},
    "country/USA": {"orderedFacets": [
      {"facetId": "f3", "earliestDate": "2020-01", "latestDate": "2021-06", "observations": [
        {"date": "2020-01", "value": 331000000}, {"date": "2021-06", "value": 332000000}]}]}
  }}},
  "facets": {
    "f1": {"importName": "USCensusPEP_Annual_Population", "provenanceUrl": "https://www.census.gov/", "unit": "Person"},
    "f2": {"importName": "OtherSource"},
    "f3": {"provenanceId": "dc/base/BLS_CPS", "provenanceUrl": "https://www.bls.gov/cps/", "observationPeriod": "P1M"}
  }
}`

type captured struct {
	query  url.Values
	apiKey string
}

func server(t *testing.T, status int, body string, got *captured) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got != nil {
			*got = captured{r.URL.Query(), r.Header.Get("X-API-Key")}
		}
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

var withKey = connectors.ConnectorConfig{SecureJSONData: map[string]string{SecureKey: "secret"}}

func years(from, to int) data.TimeRange {
	return data.TimeRange{
		From: time.Date(from, 1, 1, 0, 0, 0, 0, time.UTC),
		To:   time.Date(to, 12, 31, 0, 0, 0, 0, time.UTC),
	}
}

func label(t *testing.T, f *data.Frame, name string) string {
	t.Helper()
	fld, idx := f.FieldByName(name)
	require.GreaterOrEqual(t, idx, 0, "missing label %q", name)
	return fld.At(0).(string)
}

func TestQueryBuildsRequestAndFrames(t *testing.T) {
	var got captured
	srv := server(t, http.StatusOK, sampleResponse, &got)

	frames, err := NewWithBaseURL(srv.URL).Query(context.Background(), connectors.QueryParams{
		Params:    map[string]string{"variable": "Count_Person", "places": "geoId/06, country/USA"},
		TimeRange: years(2020, 2022),
	}, withKey)
	require.NoError(t, err)

	assert.Equal(t, "secret", got.apiKey)
	assert.Empty(t, got.query.Get("key"), "key goes in the header, not the URL")
	assert.Equal(t, []string{"Count_Person"}, got.query["variable.dcids"])
	assert.Equal(t, []string{"geoId/06", "country/USA"}, got.query["entity.dcids"])
	assert.ElementsMatch(t, []string{"date", "value", "variable", "entity", "facet"}, got.query["select"])
	assert.True(t, got.query.Has("date"))

	require.Len(t, frames, 2) // sorted by place DCID
	us, ca := frames[0], frames[1]
	assert.Equal(t, "country/USA", label(t, us, "place"))
	assert.Equal(t, "Count_Person · geoId/06", ca.Name)

	// California: top facet only, 2019 filtered out, sorted ascending.
	require.Equal(t, 2, ca.Fields[0].Len())
	assert.Equal(t, time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC), ca.Fields[0].At(0))
	v0, _ := ca.Fields[1].FloatAt(0)
	assert.Equal(t, 39142991.0, v0)
	assert.Equal(t, "USCensusPEP_Annual_Population", label(t, ca, "source"))
	assert.Equal(t, "Person", label(t, ca, "unit"))

	// Live-API facet shape: source from provenanceId, period label.
	assert.Equal(t, "BLS_CPS", label(t, us, "source"))
	assert.Equal(t, "P1M", label(t, us, "period"))
	_, idx := ca.FieldByName("period")
	assert.Equal(t, -1, idx, "no period label when the facet has none")

	// Monthly dates parse.
	assert.Equal(t, time.Date(2021, 6, 1, 0, 0, 0, 0, time.UTC), us.Fields[0].At(1))
}

func TestQueryUsesExpressionForContainedPlaces(t *testing.T) {
	var got captured
	srv := server(t, http.StatusOK, `{"byVariable": {}}`, &got)
	expr := "geoId/06<-containedInPlace+{typeOf:County}"

	_, err := NewWithBaseURL(srv.URL).Query(context.Background(), connectors.QueryParams{
		Params: map[string]string{"places": expr},
	}, withKey)
	require.NoError(t, err)
	assert.Equal(t, expr, got.query.Get("entity.expression"))
	assert.Empty(t, got.query["entity.dcids"])
	assert.Equal(t, []string{defaultVariable}, got.query["variable.dcids"])
}

func TestQueryNoticeWhenDataIsOutsideRange(t *testing.T) {
	srv := server(t, http.StatusOK, sampleResponse, nil)
	frames, err := NewWithBaseURL(srv.URL).Query(context.Background(), connectors.QueryParams{
		TimeRange: years(1990, 1991),
	}, withKey)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.Len(t, frames[0].Meta.Notices, 1)
	assert.Contains(t, frames[0].Meta.Notices[0].Text, "runs from 2019 to 2022")
}

func TestQueryErrors(t *testing.T) {
	ctx := context.Background()

	_, err := New().Query(ctx, connectors.QueryParams{}, connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, "apikeys.datacommons.org")

	srv := server(t, http.StatusUnauthorized, `{"message": "UNAUTHENTICATED"}`, nil)
	_, err = NewWithBaseURL(srv.URL).Query(ctx, connectors.QueryParams{}, withKey)
	assert.ErrorContains(t, err, "rejected the API key")

	srv = server(t, http.StatusBadRequest, `{"message": "bad dcid"}`, nil)
	_, err = NewWithBaseURL(srv.URL).Query(ctx, connectors.QueryParams{}, withKey)
	assert.ErrorContains(t, err, "bad dcid")

	_, err = New().Query(ctx, connectors.QueryParams{Params: map[string]string{"variable": "a,b,c,d,e,f"}}, withKey)
	assert.ErrorContains(t, err, "at most 5 variables")
}

func TestParseDate(t *testing.T) {
	for in, want := range map[string]time.Time{
		"2020":                 time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
		"2020-05":              time.Date(2020, 5, 1, 0, 0, 0, 0, time.UTC),
		"2020-05-17":           time.Date(2020, 5, 17, 0, 0, 0, 0, time.UTC),
		"2020-05-17T10:30:00Z": time.Date(2020, 5, 17, 10, 30, 0, 0, time.UTC),
	} {
		got, err := parseDate(in)
		require.NoError(t, err, in)
		assert.True(t, want.Equal(got), "%s: got %v", in, got)
	}
	_, err := parseDate("2020-W05")
	assert.Error(t, err)
}

func TestSourceNameFallbacks(t *testing.T) {
	assert.Equal(t, "Census", facetInfo{ImportName: "Census", ProvenanceID: "dc/base/X"}.sourceName())
	assert.Equal(t, "OECD_Deaths", facetInfo{ProvenanceID: "dc/base/OECD_Deaths"}.sourceName())
	assert.Equal(t, "www.cdc.gov", facetInfo{ProvenanceURL: "https://www.cdc.gov/nchs/"}.sourceName())
	assert.Equal(t, "", facetInfo{}.sourceName())
}
