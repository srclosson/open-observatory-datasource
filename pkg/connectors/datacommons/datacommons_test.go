package datacommons

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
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
		if got != nil && r.URL.Path == "/v2/observation" { // not the follow-up name lookup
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
	assert.Equal(t, "geoId/06 · Count_Person", ca.Name) // place · variable (names when known)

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

func TestEntitiesFor(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]string
		dcids  []string
		expr   string
	}{
		{"place alone", map[string]string{"place": "country/CAN"}, []string{"country/CAN"}, ""},
		{"place each", map[string]string{"place": "country/CAN", "each": "AdministrativeArea1"}, nil, "country/CAN<-containedInPlace+{typeOf:AdministrativeArea1}"},
		{"each without place", map[string]string{"each": "Country"}, []string{"country/USA"}, ""},
		{"legacy places", map[string]string{"place": "", "places": "country/USA, country/IND"}, []string{"country/USA", "country/IND"}, ""},
		{"place wins", map[string]string{"place": "Earth", "places": "country/USA"}, []string{"Earth"}, ""},
		{"legacy expression", map[string]string{"places": "geoId/06<-containedInPlace+{typeOf:County}"}, nil, "geoId/06<-containedInPlace+{typeOf:County}"},
		{"blank each", map[string]string{"place": "geoId/53", "each": "  "}, []string{"geoId/53"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dcids, expr := entitiesFor(c.params)
			assert.Equal(t, c.dcids, dcids)
			assert.Equal(t, c.expr, expr)
		})
	}
}

// manyPlaces is an observation response with n places for each variable.
func manyPlaces(n int, variables ...string) string {
	byVar := map[string]any{}
	for _, v := range variables {
		byEntity := map[string]any{}
		for i := 0; i < n; i++ {
			byEntity[fmt.Sprintf("country/C%03d", i)] = map[string]any{"orderedFacets": []any{map[string]any{
				"facetId": "f", "earliestDate": "2020", "latestDate": "2020",
				"observations": []any{map[string]any{"date": "2020", "value": i}},
			}}}
		}
		byVar[v] = map[string]any{"byEntity": byEntity}
	}
	b, _ := json.Marshal(map[string]any{"byVariable": byVar, "facets": map[string]any{"f": map[string]any{}}})
	return string(b)
}

func TestSeriesCaps(t *testing.T) {
	ctx := context.Background()
	q := func(body string, params map[string]string) ([]*data.Frame, error) {
		srv := server(t, http.StatusOK, body, nil)
		return NewWithBaseURL(srv.URL).Query(ctx, connectors.QueryParams{Params: params, TimeRange: years(2019, 2021)}, withKey)
	}
	frames, err := q(manyPlaces(257, "Count_Person"), map[string]string{"place": "Earth", "each": "Country", "variable": "Count_Person"})
	require.NoError(t, err)
	assert.Len(t, frames, 257)

	_, err = q(manyPlaces(257, "A", "B"), map[string]string{"place": "Earth", "each": "Country", "variable": "A,B"})
	assert.ErrorContains(t, err, "100")

	_, err = q(manyPlaces(101, "Count_Person"), map[string]string{"places": "Earth<-containedInPlace+{typeOf:Country}"})
	assert.ErrorContains(t, err, "100")

	_, err = q(manyPlaces(501, "Count_Person"), map[string]string{"place": "Earth", "each": "Country"})
	assert.ErrorContains(t, err, "500")
}

func TestFramesUseNames(t *testing.T) {
	var doc observationResponse
	require.NoError(t, json.Unmarshal([]byte(sampleResponse), &doc))
	names := map[string]string{"country/USA": "United States", "Count_Person": "Total population"}
	frames, err := buildFrames(doc, []string{"Count_Person"}, years(2020, 2022), names, maxSeries)
	require.NoError(t, err)
	require.Len(t, frames, 2)
	us, ca := frames[0], frames[1]
	assert.Equal(t, "United States · Total population", us.Name)
	assert.Equal(t, "United States", label(t, us, "place"))
	assert.Equal(t, "Total population", label(t, us, "variable"))
	assert.Equal(t, "country/USA", label(t, us, "place_dcid"))
	assert.Equal(t, "Count_Person", label(t, us, "variable_dcid"))
	// No name known: DCIDs everywhere, as before.
	assert.Equal(t, "geoId/06 · Total population", ca.Name)
	assert.Equal(t, "geoId/06", label(t, ca, "place"))
}

func TestKeyRejectedMentionsSecret(t *testing.T) {
	srv := server(t, http.StatusForbidden, `{"message":"no"}`, nil)
	_, err := NewWithBaseURL(srv.URL).Query(context.Background(), connectors.QueryParams{}, withKey)
	require.Error(t, err)
	assert.True(t, strings.HasSuffix(err.Error(), "check you pasted the Key, not the Secret"), err.Error())
}
