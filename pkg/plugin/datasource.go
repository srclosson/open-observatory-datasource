package plugin

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/boc"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/ckan"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/datacommons"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/eccc"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/generic"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/statcan"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/worldbank"
	"github.com/srclosson/open-observatory-datasource/pkg/geocode"
)

var (
	_ backend.QueryDataHandler      = (*Datasource)(nil)
	_ backend.CheckHealthHandler    = (*Datasource)(nil)
	_ backend.CallResourceHandler   = (*Datasource)(nil)
	_ instancemgmt.InstanceDisposer = (*Datasource)(nil)
)

// NewDatasource creates a datasource instance, making sure the built-in
// connectors are registered first.
func NewDatasource(_ context.Context, _ backend.DataSourceInstanceSettings) (instancemgmt.Instance, error) {
	RegisterBuiltins()
	return &Datasource{generic: generic.New(), statcan: statcanConnector, boc: bocConnector, ckan: ckanConnector, worldbank: worldbankConn, eccc: ecccConn, geocoder: geocoder, datacommons: dataCommonsConn}, nil
}

// Datasource routes each query to the connector it names and serves the
// query editor's resource endpoints (see resources.go).
type Datasource struct {
	generic *generic.Connector // runs "Fetch sample" for the generic editor
	statcan *statcan.Connector // table search and metadata
	boc     *boc.Connector     // series search
	ckan    *ckan.Connector    // catalog search

	worldbank *worldbank.Connector // indicator and country lists
	eccc      *eccc.Connector      // weather station search

	geocoder    *geocode.Client        // place picker search
	datacommons *datacommons.Connector // places containing a point
}

// Dispose is called when the datasource settings change; nothing to clean up.
func (d *Datasource) Dispose() {}

// QueryData runs each query independently and keys responses by RefID.
func (d *Datasource) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	response := backend.NewQueryDataResponse()
	for _, q := range req.Queries {
		response.Responses[q.RefID] = d.query(ctx, req.PluginContext, q)
	}
	return response, nil
}

// queryModel is the query JSON the frontend sends (src/types.ts MyQuery).
type queryModel struct {
	ConnectorID string            `json:"connectorId"`
	Params      map[string]string `json:"params"`
	// Spec is the generic connector's form-built spec, passed to it as JSON.
	Spec json.RawMessage `json:"spec,omitempty"`
}

func (d *Datasource) query(ctx context.Context, pCtx backend.PluginContext, query backend.DataQuery) backend.DataResponse {
	var qm queryModel
	if err := json.Unmarshal(query.JSON, &qm); err != nil {
		return backend.ErrDataResponse(backend.StatusBadRequest, fmt.Sprintf("json unmarshal: %v", err))
	}
	if qm.ConnectorID == "" {
		return backend.ErrDataResponse(backend.StatusBadRequest, "no connector selected; set connectorId")
	}
	c, ok := connectors.Get(qm.ConnectorID)
	if !ok {
		return backend.ErrDataResponse(backend.StatusBadRequest, fmt.Sprintf("unknown connector %q", qm.ConnectorID))
	}

	params := qm.Params
	if len(qm.Spec) > 0 && string(qm.Spec) != "null" {
		params = make(map[string]string, len(qm.Params)+1)
		for k, v := range qm.Params {
			params[k] = v
		}
		params["spec"] = string(qm.Spec)
	}

	var cfg connectors.ConnectorConfig
	if s := pCtx.DataSourceInstanceSettings; s != nil {
		cfg.SecureJSONData = s.DecryptedSecureJSONData
	}

	frames, err := c.Query(ctx, connectors.QueryParams{
		ConnectorID: qm.ConnectorID,
		Params:      params,
		TimeRange:   data.TimeRange{From: query.TimeRange.From, To: query.TimeRange.To},
		Interval:    connectors.Interval{Duration: query.Interval},
	}, cfg)
	if err != nil {
		return backend.ErrDataResponseWithSource(backend.StatusBadGateway, backend.ErrorSourceDownstream,
			fmt.Sprintf("%s: %v", qm.ConnectorID, err))
	}
	for _, f := range frames {
		f.RefID = query.RefID
	}
	return backend.DataResponse{Frames: frames}
}

// CheckHealth handles the "Save & test" button on the datasource page. No
// key is required (most connectors need none); it says whether the Data
// Commons key is set, since that connector needs it.
func (d *Datasource) CheckHealth(_ context.Context, req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	msg := "Data source is working"
	if s := req.PluginContext.DataSourceInstanceSettings; s == nil || s.DecryptedSecureJSONData[datacommons.SecureKey] == "" {
		msg += ". The Data Commons key is not set, so Google Data Commons queries will fail; paste the Key (not the Secret) from apikeys.datacommons.org"
	}
	return &backend.CheckHealthResult{Status: backend.HealthStatusOk, Message: msg}, nil
}
