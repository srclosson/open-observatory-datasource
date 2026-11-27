package plugin

import (
	"context"
	"encoding/json"
	"net/http"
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

// CallResource serves the query editor:
//
//	POST generic/sample  fetch a URL once and detect its row sets
//	POST generic/import  convert a YAML spec to the editor's JSON form
func (d *Datasource) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	handlers := map[string]func(context.Context, *backend.CallResourceRequest) (int, any){
		"generic/sample": d.handleSample,
		"generic/import": d.handleImport,
	}
	h, ok := handlers[req.Path]
	if !ok {
		return sendJSON(sender, http.StatusNotFound, errorBody("unknown resource "+req.Path))
	}
	if req.Method != http.MethodPost {
		return sendJSON(sender, http.StatusMethodNotAllowed, errorBody("use POST"))
	}
	status, body := h(ctx, req)
	return sendJSON(sender, status, body)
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
