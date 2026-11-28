package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/openobservatory/openobservatory/pkg/connectors"
	"github.com/openobservatory/openobservatory/pkg/connectors/declarative"
	"github.com/openobservatory/openobservatory/pkg/connectors/generic"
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
