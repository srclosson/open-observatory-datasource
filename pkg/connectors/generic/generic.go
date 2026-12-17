// Package generic implements the built-in generic HTTP/JSON/CSV connector: it
// runs a user-built connector spec through the declarative runtime. The query
// editor builds the spec as JSON from a form (with help from Sample); YAML is
// still accepted for imported specs. User URLs are fetched with a netguard
// client, so internal addresses are refused (SSRF protection), and specs are
// never fetched by URL.
package generic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"gopkg.in/yaml.v3"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/declarative"
	"github.com/srclosson/open-observatory-datasource/pkg/netguard"
)

// ID is the registry id of the built-in generic connector.
const ID = "generic"

// maxSampleBytes caps how much of a response Sample reads.
const maxSampleBytes = 20 << 20

// Connector implements connectors.Connector. It is stateless: each query
// builds its own declarative connector from that query's spec.
type Connector struct {
	client *http.Client
}

// New creates the generic connector with an SSRF-guarded HTTP client.
func New() *Connector { return NewWithHTTPClient(netguard.NewClient(10 * time.Second)) }

// NewWithHTTPClient creates the connector with a specific client (tests).
func NewWithHTTPClient(c *http.Client) *Connector { return &Connector{client: c} }

func (c *Connector) ID() string { return ID }

// Metadata returns static metadata for the generic connector.
func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{
		ID:          ID,
		Name:        "Generic HTTP/JSON/CSV",
		Description: "Charts any public HTTP endpoint that returns JSON or CSV.",
		Semantics:   connectors.SemanticsGauge,
		CacheTTL:    time.Minute,
		Timeout:     10 * time.Second,
	}
}

// ParseSpec decodes a spec from JSON (what the query editor sends) or YAML
// (imported specs). It does not validate.
func ParseSpec(text string) (*declarative.Spec, error) {
	var s declarative.Spec
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "{") {
		if err := json.Unmarshal([]byte(trimmed), &s); err != nil {
			return nil, fmt.Errorf("parse spec JSON: %w", err)
		}
		return &s, nil
	}
	if err := yaml.Unmarshal([]byte(trimmed), &s); err != nil {
		return nil, fmt.Errorf("parse spec YAML: %w", err)
	}
	return &s, nil
}

// buildInner validates the query's spec and builds a declarative connector for
// it, plus the pass-through params (spec/specUrl stripped, apiKey injected so
// a spec can use ${apiKey}).
func (c *Connector) buildInner(p connectors.QueryParams, cfg connectors.ConnectorConfig) (*declarative.Connector, map[string]string, error) {
	if p.Params["specUrl"] != "" {
		return nil, nil, fmt.Errorf("specUrl is not supported (SSRF safety); build the spec in the query editor instead")
	}
	text := p.Params["spec"]
	if strings.TrimSpace(text) == "" {
		return nil, nil, fmt.Errorf("the generic connector needs a URL plus time and value fields; fill them in the query editor")
	}
	s, err := ParseSpec(text)
	if err != nil {
		return nil, nil, err
	}
	s.ID = ID // user specs cannot collide with registry ids
	if s.Name == "" {
		if u, err := url.Parse(s.BaseURL); err == nil {
			s.Name = u.Host
		}
	}
	if err := checkURL(s.BaseURL); err != nil {
		return nil, nil, err
	}
	inner, err := declarative.NewWithClient(s, c.client)
	if err != nil {
		return nil, nil, err
	}

	pass := make(map[string]string, len(p.Params))
	for k, v := range p.Params {
		if k != "spec" && k != "specUrl" {
			pass[k] = v
		}
	}
	if key := cfg.SecureJSONData["apiKey"]; key != "" {
		pass["apiKey"] = key
	}
	return inner, pass, nil
}

func checkURL(raw string) error {
	if raw == "" {
		return fmt.Errorf("enter a URL")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("URL %q must be an absolute http(s) URL", raw)
	}
	return nil
}

// Query executes the user's spec against the upstream endpoint.
func (c *Connector) Query(ctx context.Context, p connectors.QueryParams, cfg connectors.ConnectorConfig) ([]*data.Frame, error) {
	inner, pass, err := c.buildInner(p, cfg)
	if err != nil {
		return nil, err
	}
	return inner.Query(ctx, connectors.QueryParams{
		ConnectorID: ID,
		Params:      pass,
		TimeRange:   p.TimeRange,
		Interval:    p.Interval,
	}, cfg)
}

// Sample fetches the spec's URL once (with apiKey available as ${apiKey})
// and returns the row sets found in the response, for the query editor.
// Only the request and response.format parts of the spec are used.
func (c *Connector) Sample(ctx context.Context, s *declarative.Spec, cfg connectors.ConnectorConfig, tr data.TimeRange) (*declarative.Detection, error) {
	if err := checkURL(s.BaseURL); err != nil {
		return nil, err
	}
	params := map[string]string{}
	if key := cfg.SecureJSONData["apiKey"]; key != "" {
		params["apiKey"] = key
	}
	req, err := s.BuildRequest(ctx, params, tr, connectors.Interval{Duration: time.Hour})
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch sample: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSampleBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read sample: %w", err)
	}
	if resp.StatusCode >= 400 {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 200 {
			snippet = snippet[:200] + "…"
		}
		return nil, fmt.Errorf("the URL returned HTTP %d: %s", resp.StatusCode, snippet)
	}
	format := s.Response.Format
	if format == "" && (strings.Contains(resp.Header.Get("Content-Type"), "csv") || strings.HasSuffix(strings.ToLower(req.URL.Path), ".csv")) {
		format = "csv"
	}
	if len(body) > maxSampleBytes {
		// A CSV's first rows are a fair sample of a large file (catalog
		// downloads often are); JSON can't be cut without breaking it.
		cut := bytes.LastIndexByte(body[:maxSampleBytes], '\n')
		if format != "csv" || cut <= 0 {
			return nil, fmt.Errorf("response is larger than %d MB; narrow the request (e.g. a shorter time range)", maxSampleBytes>>20)
		}
		body = body[:cut+1]
	}
	return declarative.Detect(format, body)
}

// ValidateConfig accepts any secure settings; only apiKey is used.
func (c *Connector) ValidateConfig(connectors.ConnectorConfig) error { return nil }

// HealthCheck has nothing to check until a query supplies a URL.
func (c *Connector) HealthCheck(context.Context) (connectors.Health, error) {
	return connectors.Health{Status: "ok", Message: "Generic connector is ready; configure it per query"}, nil
}

// DiscoverParameters returns nil: everything lives in the per-query spec.
func (c *Connector) DiscoverParameters(context.Context) []connectors.Parameter { return nil }

// DiscoverSeries runs the query and reports one series per frame.
func (c *Connector) DiscoverSeries(ctx context.Context, p connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	inner, pass, err := c.buildInner(p, connectors.ConnectorConfig{})
	if err != nil {
		return nil, err
	}
	return inner.DiscoverSeries(ctx, connectors.QueryParams{ConnectorID: ID, Params: pass, TimeRange: p.TimeRange, Interval: p.Interval})
}

// RecommendPanels suggests panels that suit arbitrary time series.
func (c *Connector) RecommendPanels([]*data.Frame) []connectors.PanelHint {
	return []connectors.PanelHint{
		{PanelID: "timeseries", Reason: "Plot the extracted values over time"},
		{PanelID: "table", Reason: "Inspect the extracted rows"},
	}
}
