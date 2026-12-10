package datacommons

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeDC routes the website (/api/...) and API (/v2/...) paths to handlers
// and records what each request carried.
type fakeDC struct {
	mu     sync.Mutex
	hits   map[string]int
	keys   map[string]string // path -> X-API-Key seen
	bodies map[string]string
	routes map[string]http.HandlerFunc
}

func newFakeDC(t *testing.T, routes map[string]http.HandlerFunc) (*fakeDC, *Connector) {
	f := &fakeDC{hits: map[string]int{}, keys: map[string]string{}, bodies: map[string]string{}, routes: routes}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.hits[r.URL.Path]++
		f.keys[r.URL.Path] = r.Header.Get("X-API-Key")
		f.bodies[r.URL.Path] = string(b)
		f.mu.Unlock()
		if h, ok := f.routes[r.URL.Path]; ok {
			r.Body = io.NopCloser(strings.NewReader(string(b)))
			h(w, r)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("<!doctype html><title>404 Not Found</title>"))
	}))
	t.Cleanup(srv.Close)
	return f, NewWithURLs(srv.URL, srv.URL)
}

func reply(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
}

const groupInfo = `{"absoluteName":"Economy","childStatVarGroups":[
 {"id":"dc/g/Labor","displayName":"Labour","descendentStatVarCount":12},
 {"id":"dc/g/Empty","displayName":"Empty group"}],
 "childStatVars":[{"id":"UnemploymentRate_Person","displayName":"Unemployment rate"},
  {"id":"Count_Worker","displayName":"Count of workers"}]}`

func TestTopicFiltersAndCounts(t *testing.T) {
	f, c := newFakeDC(t, map[string]http.HandlerFunc{"/api/variable-group/info": reply(groupInfo)})
	got, err := c.Topic(context.Background(), "dc/g/Economy", []string{"country/CAN"}, "")
	require.NoError(t, err)
	assert.JSONEq(t, `{"dcid":"dc/g/Economy","entities":["country/CAN"],"numEntitiesExistence":1}`, f.bodies["/api/variable-group/info"])
	assert.Equal(t, "dc/g/Economy", got.ID)
	assert.Equal(t, "Economy", got.Name)
	assert.True(t, got.Filtered)
	assert.Equal(t, []TopicNode{{ID: "dc/g/Labor", Name: "Labour", Count: 12}}, got.Groups)
	require.Len(t, got.Measures, 2)
	assert.Equal(t, "Count of workers", got.Measures[0].Name)
	assert.Equal(t, "Unemployment rate", got.Measures[1].Name)

	_, err = c.Topic(context.Background(), "", []string{"Earth"}, "")
	require.NoError(t, err)
	assert.Contains(t, f.bodies["/api/variable-group/info"], `"dc/g/Root"`)
}

func TestTopicHidesEmptyBranches(t *testing.T) {
	_, c := newFakeDC(t, map[string]http.HandlerFunc{"/api/variable-group/info": reply(
		`{"childStatVarGroups":[{"id":"dc/g/A","displayName":"A"},{"id":"dc/g/B","displayName":"B","descendentStatVarCount":0}]}`)})
	got, err := c.Topic(context.Background(), "dc/g/Root", []string{"country/NRU"}, "")
	require.NoError(t, err)
	assert.Empty(t, got.Groups)
	assert.Empty(t, got.Measures)
}

func TestTopicFallsBackWhenSiteBreaks(t *testing.T) {
	f, c := newFakeDC(t, map[string]http.HandlerFunc{
		"/v2/node": func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Query().Get("property") {
			case "<-specializationOf":
				_, _ = w.Write([]byte(`{"data":{"dc/g/Economy":{"arcs":{"specializationOf":{"nodes":[{"dcid":"dc/g/Labor","name":"Labour"}]}}}}}`))
			case "<-memberOf":
				_, _ = w.Write([]byte(`{"data":{"dc/g/Economy":{"arcs":{"memberOf":{"nodes":[{"dcid":"UnemploymentRate_Person","name":"Unemployment rate"}]}}}}}`))
			case "->name":
				_, _ = w.Write([]byte(`{"data":{"dc/g/Economy":{"arcs":{"name":{"nodes":[{"value":"Economy"}]}}}}}`))
			}
		},
	})
	got, err := c.Topic(context.Background(), "dc/g/Economy", []string{"country/CAN"}, "k")
	require.NoError(t, err)
	assert.False(t, got.Filtered)
	assert.Equal(t, "Economy", got.Name)
	assert.Equal(t, []TopicNode{{ID: "dc/g/Labor", Name: "Labour", Count: -1}}, got.Groups)
	assert.Equal(t, []TopicNode{{ID: "UnemploymentRate_Person", Name: "Unemployment rate", Count: -1}}, got.Measures)
	assert.Equal(t, "k", f.keys["/v2/node"])
	assert.Empty(t, f.keys["/api/variable-group/info"], "the key must never go to the website")

	_, c2 := newFakeDC(t, nil)
	_, err = c2.Topic(context.Background(), "dc/g/Economy", nil, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Data Commons key")
}

func TestChildrenAndTypes(t *testing.T) {
	ids := make([]string, 15)
	for i := range ids {
		ids[i] = "wikidataId/Q" + string(rune('a'+i))
	}
	_, c := newFakeDC(t, map[string]http.HandlerFunc{
		"/api/place/descendent": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			out := map[string][]string{q.Get("dcids"): {}}
			if q.Get("dcids") == "country/CAN" {
				switch q.Get("descendentType") {
				case "AdministrativeArea1":
					out["country/CAN"] = ids
				case "City":
					out["country/CAN"] = []string{"geoId/x", "geoId/y"}
				}
			}
			_ = json.NewEncoder(w).Encode(out)
		},
	})
	kids, err := c.Children(context.Background(), "country/CAN", "AdministrativeArea1")
	require.NoError(t, err)
	assert.Equal(t, ids, kids)

	types, err := c.ChildTypes(context.Background(), "country/CAN")
	require.NoError(t, err)
	assert.Equal(t, []ChildType{
		{Type: "AdministrativeArea1", Label: "State / province", Count: 15},
		{Type: "City", Label: "City", Count: 2},
	}, types)
}

func TestNamesPrefersApiWithKey(t *testing.T) {
	f, c := newFakeDC(t, map[string]http.HandlerFunc{
		"/v2/node":        reply(`{"data":{"country/CAN":{"arcs":{"name":{"nodes":[{"value":"Canada"}]}}},"Count_Person":{"arcs":{"name":{"nodes":[{"value":"Total population"}]}}}}}`),
		"/api/place/name": reply(`{"country/CAN":"Canada (site)"}`),
	})
	got := c.Names(context.Background(), []string{"country/CAN", "Count_Person"}, "k")
	assert.Equal(t, map[string]string{"country/CAN": "Canada", "Count_Person": "Total population"}, got)
	assert.Equal(t, "k", f.keys["/v2/node"])

	_, c2 := newFakeDC(t, map[string]http.HandlerFunc{"/api/place/name": reply(`{"country/CAN":"Canada (site)"}`)})
	assert.Equal(t, map[string]string{"country/CAN": "Canada (site)"}, c2.Names(context.Background(), []string{"country/CAN"}, ""))

	_, c3 := newFakeDC(t, nil)
	assert.Empty(t, c3.Names(context.Background(), []string{"country/CAN"}, "k"))
}

func TestSearchMeasures(t *testing.T) {
	_, c := newFakeDC(t, map[string]http.HandlerFunc{
		"/api/stats/stat-var-search": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			assert.Equal(t, "unemployment", q.Get("query"))
			assert.Equal(t, "country/CAN", q.Get("places"))
			assert.Equal(t, "20", q.Get("limit"))
			_, _ = w.Write([]byte(`{"statVars":[{"name":"Unemployment Rate","dcid":"UnemploymentRate_Person"}]}`))
		},
	})
	got, err := c.SearchMeasures(context.Background(), "unemployment", []string{"country/CAN"})
	require.NoError(t, err)
	assert.Equal(t, []TopicNode{{ID: "UnemploymentRate_Person", Name: "Unemployment Rate", Count: 0}}, got)
}

func TestBrowseCaches(t *testing.T) {
	f, c := newFakeDC(t, map[string]http.HandlerFunc{"/api/variable-group/info": reply(groupInfo)})
	for i := 0; i < 2; i++ {
		_, err := c.Topic(context.Background(), "dc/g/Economy", []string{"geoId/53", "country/CAN"}, "")
		require.NoError(t, err)
	}
	_, err := c.Topic(context.Background(), "dc/g/Economy", []string{"country/CAN", "geoId/53"}, "")
	require.NoError(t, err)
	assert.Equal(t, 1, f.hits["/api/variable-group/info"])
}

func TestTopicDropsMeasuresWithoutData(t *testing.T) {
	f, c := newFakeDC(t, map[string]http.HandlerFunc{
		"/api/variable-group/info": reply(groupInfo),
		"/api/observation/existence": reply(`{"UnemploymentRate_Person":{"country/CAN":true,"geoId/53":false},
			"Count_Worker":{"country/CAN":false,"geoId/53":false}}`),
	})
	got, err := c.Topic(context.Background(), "dc/g/Economy", []string{"country/CAN", "geoId/53"}, "")
	require.NoError(t, err)
	assert.Equal(t, []TopicNode{{ID: "UnemploymentRate_Person", Name: "Unemployment rate"}}, got.Measures)
	assert.JSONEq(t, `{"entities":["country/CAN","geoId/53"],"variables":["UnemploymentRate_Person","Count_Worker"]}`, f.bodies["/api/observation/existence"])
	assert.Empty(t, f.keys["/api/observation/existence"])
}

func TestTopicKeepsMeasuresWhenExistenceFails(t *testing.T) {
	_, c := newFakeDC(t, map[string]http.HandlerFunc{"/api/variable-group/info": reply(groupInfo)}) // existence 404s
	got, err := c.Topic(context.Background(), "dc/g/Economy", []string{"country/CAN"}, "")
	require.NoError(t, err)
	assert.Len(t, got.Measures, 2, "unknown availability: show them rather than hide everything")
}
