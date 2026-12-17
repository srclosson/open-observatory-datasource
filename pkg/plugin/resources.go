package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/datacommons"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/declarative"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/generic"
)

// sampleRequest is the body of POST resources/generic/sample.
type sampleRequest struct {
	Spec declarative.Spec `json:"spec"`
	From int64            `json:"from"` // epoch ms; defaults to 7 days ago
	To   int64            `json:"to"`   // epoch ms; defaults to now
}

// importRequest is the body of POST resources/generic/import.
type importRequest struct {
	YAML string `json:"yaml"`
}

type handler func(context.Context, *backend.CallResourceRequest) (int, any)

// CallResource serves the query editor:
//
//	POST generic/sample    fetch a URL once and detect its row sets
//	POST generic/import    convert a YAML spec to the editor's JSON form
//	GET  statcan/tables    ?q=   search Statistics Canada tables
//	GET  statcan/table     ?pid= a table's dimensions and members
//	GET  boc/series        ?q=   search Bank of Canada series and groups
//	GET  ckan/datasets     ?portal=&q= search a CKAN catalog
//	GET  worldbank/indicators ?q=   search World Bank indicators
//	GET  worldbank/countries        World Bank economies and groups
//	GET  eccc/stations ?q=          search Environment Canada weather stations
//	GET  geocode       ?q=          search place names (the editors' place picker)
//	GET  datacommons/places ?lat=&lon= Data Commons places containing a point
//	GET  datacommons/topic  ?group=&place=&each= one level of the topic tree
//	GET  datacommons/childtypes ?place=     kinds of place inside a place
//	GET  datacommons/search ?q=&place=&each= find measures by name
func (d *Datasource) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	routes := map[string]struct {
		method string
		h      handler
	}{
		"generic/sample": {http.MethodPost, d.handleSample},
		"generic/import": {http.MethodPost, d.handleImport},
		"statcan/tables": {http.MethodGet, searchHandler(func(ctx context.Context, q url.Values) (any, error) {
			return d.statcan.SearchTables(ctx, q.Get("q"))
		})},
		"statcan/table": {http.MethodGet, searchHandler(func(ctx context.Context, q url.Values) (any, error) {
			return d.statcan.TableMeta(ctx, q.Get("pid"))
		})},
		"boc/series": {http.MethodGet, searchHandler(func(ctx context.Context, q url.Values) (any, error) {
			return d.boc.Search(ctx, q.Get("q"))
		})},
		"ckan/datasets": {http.MethodGet, searchHandler(func(ctx context.Context, q url.Values) (any, error) {
			return d.ckan.Search(ctx, q.Get("portal"), q.Get("q"))
		})},
		"worldbank/indicators": {http.MethodGet, searchHandler(func(ctx context.Context, q url.Values) (any, error) {
			return d.worldbank.SearchIndicators(ctx, q.Get("q"))
		})},
		"worldbank/countries": {http.MethodGet, searchHandler(func(ctx context.Context, _ url.Values) (any, error) {
			return d.worldbank.Countries(ctx)
		})},
		"eccc/stations": {http.MethodGet, searchHandler(func(ctx context.Context, q url.Values) (any, error) {
			return d.eccc.SearchStations(ctx, q.Get("q"))
		})},
		"geocode": {http.MethodGet, searchHandler(func(ctx context.Context, q url.Values) (any, error) {
			return d.geocoder.Search(ctx, q.Get("q"))
		})},
		"datacommons/places": {http.MethodGet, d.handleDataCommonsPlaces},
		"datacommons/topic": {http.MethodGet, keyedHandler(func(ctx context.Context, q url.Values, key string) (any, error) {
			return d.datacommons.Topic(ctx, q.Get("group"), d.availabilityPlaces(ctx, q.Get("place"), q.Get("each")), key)
		})},
		"datacommons/childtypes": {http.MethodGet, searchHandler(func(ctx context.Context, q url.Values) (any, error) {
			return d.datacommons.ChildTypes(ctx, q.Get("place"))
		})},
		"datacommons/search": {http.MethodGet, searchHandler(func(ctx context.Context, q url.Values) (any, error) {
			return d.datacommons.SearchMeasures(ctx, q.Get("q"), d.availabilityPlaces(ctx, q.Get("place"), q.Get("each")))
		})},
	}
	r, ok := routes[strings.Trim(req.Path, "/")]
	if !ok {
		return sendJSON(sender, http.StatusNotFound, errorBody("unknown resource "+req.Path))
	}
	if req.Method != r.method {
		return sendJSON(sender, http.StatusMethodNotAllowed, errorBody("use "+r.method))
	}
	status, body := r.h(ctx, req)
	return sendJSON(sender, status, body)
}

// searchHandler adapts a GET search to a handler; upstream failures are 502s.
func searchHandler(fn func(context.Context, url.Values) (any, error)) handler {
	return func(ctx context.Context, req *backend.CallResourceRequest) (int, any) {
		u, err := url.Parse(req.URL)
		if err != nil {
			return http.StatusBadRequest, errorBody("invalid URL: " + err.Error())
		}
		out, err := fn(ctx, u.Query())
		if err != nil {
			return http.StatusBadGateway, errorBody(err.Error())
		}
		return http.StatusOK, out
	}
}

func (d *Datasource) handleSample(ctx context.Context, req *backend.CallResourceRequest) (int, any) {
	var in sampleRequest
	if err := json.Unmarshal(req.Body, &in); err != nil {
		return http.StatusBadRequest, errorBody("invalid request: " + err.Error())
	}
	now := time.Now()
	tr := data.TimeRange{From: now.Add(-7 * 24 * time.Hour), To: now}
	if in.From > 0 && in.To > in.From {
		tr = data.TimeRange{From: time.UnixMilli(in.From), To: time.UnixMilli(in.To)}
	}
	var cfg connectors.ConnectorConfig
	if s := req.PluginContext.DataSourceInstanceSettings; s != nil {
		cfg.SecureJSONData = s.DecryptedSecureJSONData
	}
	det, err := d.generic.Sample(ctx, &in.Spec, cfg, tr)
	if err != nil {
		return http.StatusBadRequest, errorBody(err.Error())
	}
	return http.StatusOK, det
}

// availabilitySample is how many child places stand in for "each" when
// checking which topics have data.
const availabilitySample = 10

// availabilityPlaces is the place plus a sample of its children of type each
// (no place: the World). Failing to list children just drops the sample.
func (d *Datasource) availabilityPlaces(ctx context.Context, place, each string) []string {
	place = strings.TrimSpace(place)
	if place == "" {
		place = "Earth"
	}
	out := []string{place}
	if each = strings.TrimSpace(each); each != "" {
		if kids, err := d.datacommons.Children(ctx, place, each); err == nil {
			if len(kids) > availabilitySample {
				kids = kids[:availabilitySample]
			}
			out = append(out, kids...)
		}
	}
	return out
}

// keyedHandler is searchHandler with the Data Commons key passed along.
func keyedHandler(fn func(context.Context, url.Values, string) (any, error)) handler {
	return func(ctx context.Context, req *backend.CallResourceRequest) (int, any) {
		key := dataCommonsKey(req)
		return searchHandler(func(ctx context.Context, q url.Values) (any, error) { return fn(ctx, q, key) })(ctx, req)
	}
}

func dataCommonsKey(req *backend.CallResourceRequest) string {
	if s := req.PluginContext.DataSourceInstanceSettings; s != nil {
		return s.DecryptedSecureJSONData[datacommons.SecureKey]
	}
	return ""
}

func (d *Datasource) handleDataCommonsPlaces(ctx context.Context, req *backend.CallResourceRequest) (int, any) {
	u, err := url.Parse(req.URL)
	if err != nil {
		return http.StatusBadRequest, errorBody("invalid URL: " + err.Error())
	}
	lat, err1 := strconv.ParseFloat(u.Query().Get("lat"), 64)
	lon, err2 := strconv.ParseFloat(u.Query().Get("lon"), 64)
	if err1 != nil || err2 != nil {
		return http.StatusBadRequest, errorBody("lat and lon are required numbers")
	}
	places, err := d.datacommons.PlacesAt(ctx, lat, lon, dataCommonsKey(req))
	if err != nil {
		return http.StatusBadGateway, errorBody(err.Error())
	}
	return http.StatusOK, places
}

func (d *Datasource) handleImport(_ context.Context, req *backend.CallResourceRequest) (int, any) {
	var in importRequest
	if err := json.Unmarshal(req.Body, &in); err != nil {
		return http.StatusBadRequest, errorBody("invalid request: " + err.Error())
	}
	spec, err := generic.ParseSpec(in.YAML)
	if err != nil {
		return http.StatusBadRequest, errorBody(err.Error())
	}
	return http.StatusOK, spec
}

// errorBody uses "message", which Grafana's frontend surfaces on failures.
func errorBody(msg string) map[string]string { return map[string]string{"message": msg} }

func sendJSON(sender backend.CallResourceResponseSender, status int, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return sender.Send(&backend.CallResourceResponse{
		Status:  status,
		Headers: map[string][]string{"Content-Type": {"application/json"}},
		Body:    b,
	})
}
