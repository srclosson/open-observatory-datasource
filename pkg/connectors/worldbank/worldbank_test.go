package worldbank

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
)

func server(t *testing.T, got *[]string) *Connector {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = append(*got, r.URL.Path+"?"+r.URL.RawQuery)
		switch r.URL.Path {
		case "/indicator":
			fmt.Fprint(w, `[{"page":1,"pages":1,"total":3},[
			  {"id":"SP.POP.TOTL","name":"Population, total","source":{"id":"2","value":"World Development Indicators"}},
			  {"id":"SP.POP.TOTL.FE.IN","name":"Population, female","source":{"id":"2","value":"World Development Indicators"}},
			  {"id":"CPTOTSAXN","name":"CPI Price, seas. adj.","source":{"id":"15","value":"Global Economic Monitor"}}]]`)
		case "/country":
			fmt.Fprint(w, `[{"page":1,"pages":1},[{"id":"WLD","name":"World","region":{"value":"Aggregates"}},
			  {"id":"CAN","name":"Canada","region":{"value":"North America"}}]]`)
		case "/country/CAN;FRA/indicator/SP.POP.TOTL":
			if r.URL.Query().Get("page") == "1" {
				fmt.Fprint(w, `[{"page":1,"pages":2},[{"indicator":{"id":"SP.POP.TOTL","value":"Population, total"},"country":{"id":"CA","value":"Canada"},"countryiso3code":"CAN","date":"2024","value":41262329},
				  {"indicator":{"id":"SP.POP.TOTL","value":"Population, total"},"country":{"id":"CA","value":"Canada"},"countryiso3code":"CAN","date":"2023","value":40049088}]]`)
				return
			}
			fmt.Fprint(w, `[{"page":2,"pages":2},[{"indicator":{"id":"SP.POP.TOTL","value":"Population, total"},"country":{"id":"FR","value":"France"},"countryiso3code":"FRA","date":"2024","value":null},
			  {"indicator":{"id":"SP.POP.TOTL","value":"Population, total"},"country":{"id":"FR","value":"France"},"countryiso3code":"FRA","date":"2023","value":68170228}]]`)
		case "/country/CAN/indicator/CPTOTSAXN":
			fmt.Fprint(w, `[{"page":1,"pages":1},[{"indicator":{"id":"CPTOTSAXN","value":"CPI"},"country":{"id":"CAN","value":"Canada"},"countryiso3code":"","date":"2024M03","value":137.9}]]`)
		case "/country/XXX/indicator/SP.POP.TOTL":
			fmt.Fprint(w, `[{"message":[{"id":"120","key":"Invalid value","value":"The provided parameter value is not valid"}]}]`)
		case "/country/CAN/indicator/SP.POP.TOTL":
			fmt.Fprint(w, `[{"page":1,"pages":1,"total":0}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return NewWithBaseURL(srv.URL)
}

var years = data.TimeRange{From: time.Date(2020, 6, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}

func TestQueryPagesAndGroupsByCountry(t *testing.T) {
	var got []string
	c := server(t, &got)
	frames, err := c.Query(context.Background(), connectors.QueryParams{
		Params: map[string]string{"indicator": "SP.POP.TOTL", "countries": "can, fra"}, TimeRange: years,
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Len(t, frames, 2)
	assert.Equal(t, "Canada", frames[0].Name)
	assert.Equal(t, 2, frames[0].Rows())
	assert.Equal(t, 1, frames[1].Rows(), "null values are skipped")
	assert.Contains(t, got[1], "date=2020%3A2026", "years of the range; mid-year start keeps that year")
	assert.NotContains(t, got[1], "source=", "WDI needs no source")
}

func TestQueryPassesSourceForNonWDIAndParsesMonths(t *testing.T) {
	var got []string
	c := server(t, &got)
	frames, err := c.Query(context.Background(), connectors.QueryParams{
		Params: map[string]string{"indicator": "CPTOTSAXN", "countries": "CAN"}, TimeRange: years,
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Contains(t, got[len(got)-1], "source=15")
	assert.Contains(t, got[len(got)-1], "date=2020M01%3A2026M12", "monthly range first")
	ts, _ := frames[0].Fields[0].ConcreteAt(0)
	assert.Equal(t, time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC), ts)
}

func TestQueryErrorsAndEmpty(t *testing.T) {
	var got []string
	c := server(t, &got)
	_, err := c.Query(context.Background(), connectors.QueryParams{Params: map[string]string{"indicator": "SP.POP.TOTL", "countries": "XXX"}}, connectors.ConnectorConfig{})
	assert.EqualError(t, err, "world bank: Invalid value: The provided parameter value is not valid")

	frames, err := c.Query(context.Background(), connectors.QueryParams{Params: map[string]string{"indicator": "SP.POP.TOTL", "countries": "CAN"}}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Contains(t, frames[0].Meta.Notices[0].Text, "no values")
}

func TestSearchAndCountries(t *testing.T) {
	var got []string
	c := server(t, &got)
	hits, err := c.SearchIndicators(context.Background(), "population")
	require.NoError(t, err)
	require.Len(t, hits, 2)
	assert.Equal(t, "SP.POP.TOTL", hits[0].Value, "shorter WDI names first")
	hits, _ = c.SearchIndicators(context.Background(), "")
	assert.Equal(t, "SP.POP.TOTL", hits[0].Value)

	cs, err := c.Countries(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"CAN", "WLD"}, []string{cs[0].Value, cs[1].Value}, "countries before groups")
	assert.Equal(t, "group", cs[1].Description)
}

func TestParseDate(t *testing.T) {
	for in, want := range map[string]string{"2024": "2024-01-01", "2024M03": "2024-03-01", "2024Q4": "2024-10-01"} {
		got, err := ParseDate(in)
		require.NoError(t, err)
		assert.Equal(t, want, got.Format("2006-01-02"))
	}
	_, err := ParseDate("2024M13")
	assert.Error(t, err)
}
