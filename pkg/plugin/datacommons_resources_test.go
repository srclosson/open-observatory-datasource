package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors/datacommons"
)

func getResource(t *testing.T, d *Datasource, pathAndQuery string) (int, []byte) {
	t.Helper()
	var res *backend.CallResourceResponse
	path := pathAndQuery
	for i, c := range pathAndQuery {
		if c == '?' {
			path = pathAndQuery[:i]
			break
		}
	}
	err := d.CallResource(context.Background(), &backend.CallResourceRequest{
		Method: http.MethodGet, Path: path, URL: "/" + pathAndQuery,
		PluginContext: backend.PluginContext{DataSourceInstanceSettings: &backend.DataSourceInstanceSettings{
			DecryptedSecureJSONData: map[string]string{datacommons.SecureKey: "k"},
		}},
	}, backend.CallResourceResponseSenderFunc(func(r *backend.CallResourceResponse) error { res = r; return nil }))
	require.NoError(t, err)
	return res.Status, res.Body
}

// fakeDataCommons answers the website's descendent and topic calls and
// records the entities the topic call was asked about.
func fakeDataCommons(t *testing.T) (*Datasource, *[]string) {
	var mu sync.Mutex
	var entities []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/place/descendent":
			kids := []string{}
			if r.URL.Query().Get("descendentType") == "AdministrativeArea1" {
				for i := 0; i < 15; i++ {
					kids = append(kids, fmt.Sprintf("wikidataId/Q%d", i))
				}
			}
			_ = json.NewEncoder(w).Encode(map[string][]string{r.URL.Query().Get("dcids"): kids})
		case "/api/variable-group/info":
			var body struct {
				Entities []string `json:"entities"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			entities = body.Entities
			mu.Unlock()
			_, _ = w.Write([]byte(`{"absoluteName":"Economy","childStatVarGroups":[],"childStatVars":[{"id":"A","displayName":"A"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return &Datasource{datacommons: datacommons.NewWithURLs(srv.URL, srv.URL)}, &entities
}

func TestDataCommonsTopicRoute(t *testing.T) {
	d, entities := fakeDataCommons(t)
	status, body := getResource(t, d, "datacommons/topic?group=dc/g/Economy&place=country/CAN&each=AdministrativeArea1")
	require.Equal(t, http.StatusOK, status, string(body))
	assert.Len(t, *entities, 11, "the place plus 10 sampled children")
	assert.Equal(t, "country/CAN", (*entities)[0])
	var level datacommons.TopicLevel
	require.NoError(t, json.Unmarshal(body, &level))
	assert.Equal(t, "Economy", level.Name)

	status, _ = getResource(t, d, "datacommons/topic")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, []string{"Earth"}, *entities)
}

func TestDataCommonsChildTypesRoute(t *testing.T) {
	d, _ := fakeDataCommons(t)
	status, body := getResource(t, d, "datacommons/childtypes?place=country/CAN")
	require.Equal(t, http.StatusOK, status, string(body))
	var types []datacommons.ChildType
	require.NoError(t, json.Unmarshal(body, &types))
	assert.Equal(t, []datacommons.ChildType{{Type: "AdministrativeArea1", Label: "State / province", Count: 15}}, types)
}
