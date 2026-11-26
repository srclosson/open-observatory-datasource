// Package generic implements the built-in generic HTTP/JSON/CSV connector:
// it runs a user-supplied connector spec (YAML, pasted into the `spec` query
// parameter) through the declarative runtime. It never fetches a spec by URL
// (SSRF safety) — users paste the YAML directly.
package generic

import (
	"context"
	"fmt"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"gopkg.in/yaml.v3"

	"github.com/openobservatory/openobservatory/pkg/connectors"
	"github.com/openobservatory/openobservatory/pkg/connectors/declarative"
)

// ID is the registry id of the built-in generic connector.
const ID = "generic"

// Connector implements connectors.Connector by wrapping a declarative.Connector
// built from the user's spec on each query.
type Connector struct {
	inner *declarative.Connector
}

// New creates the generic connector. It has no state of its own; the inner
// declarative connector is built lazily from the first query's spec.
func New() *Connector { return &Connector{} }

func (c *Connector) ID() string { return ID }

// Metadata returns static metadata for the generic connector.
func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{
		ID:          ID,
		Name:        "Generic HTTP/JSON/CSV",
		Description: "Runs a user-supplied connector spec (YAML) against any HTTP/JSON/CSV endpoint.",
		Semantics:   connectors.SemanticsGauge,
		CacheTTL:    time.Minute,
		Timeout:     10 * time.Second,
	}
}

// buildInner parses the user's spec YAML, validates it, and builds the inner
// declarative connector. It returns the connector plus the pass-through
// query params (spec/specUrl stripped, apiKey injected from secure data).
func (c *Connector) buildInner(p connectors.QueryParams, cfg connectors.ConnectorConfig) (*declarative.Connector, map[string]string, error) {
	specYAML, ok := p.Params["spec"]
	if !ok || specYAML == "" {
		return nil, nil, fmt.Errorf("the generic connector requires a `spec` parameter containing the connector YAML")
	}

	var s declarative.Spec
	if err := yaml.Unmarshal([]byte(specYAML), &s); err != nil {
		return nil, nil, fmt.Errorf("parse spec YAML: %w", err)
	}

	// Force the ID so user specs cannot collide with registry ids.
	s.ID = ID
	if err := s.Validate(); err != nil {
		return nil, nil, err
	}

	inner, err := declarative.New(&s)
	if err != nil {
		return nil, nil, err
	}

	// Pass-through params: strip spec/specUrl (they must not leak into the
	// upstream query string), and inject apiKey from secure data.
	pass := make(map[string]string, len(p.Params))
	for k, v := range p.Params {
		if k == "spec" || k == "specUrl" {
			continue
		}
		pass[k] = v
	}
	if key := cfg.SecureJSONData["apiKey"]; key != "" {
		pass["apiKey"] = key
	}

	c.inner = inner
	return inner, pass, nil
}

// Query executes the user's spec against the upstream endpoint.
func (c *Connector) Query(ctx context.Context, p connectors.QueryParams, cfg connectors.ConnectorConfig) ([]*data.Frame, error) {
	if p.Params["specUrl"] != "" {
		return nil, fmt.Errorf("specUrl is not supported (SSRF safety); paste the connector YAML into the `spec` parameter instead of a URL")
	}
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

// ValidateConfig accepts an empty config or one with only the optional apiKey.
func (c *Connector) ValidateConfig(cfg connectors.ConnectorConfig) error {
	for k := range cfg.SecureJSONData {
		if k != "apiKey" {
			return fmt.Errorf("unknown secure parameter %q; only apiKey is supported", k)
		}
	}
	return nil
}

// HealthCheck delegates to the last-built inner connector, or returns a
// guidance message if no spec has been queried yet.
func (c *Connector) HealthCheck(ctx context.Context) (connectors.Health, error) {
	if c.inner != nil {
		return c.inner.HealthCheck(ctx)
	}
	return connectors.Health{
		Status:  "ok",
		Message: "Generic connector is ready; set the `spec` query parameter to configure it",
	}, nil
}

// DiscoverParameters returns nil — the generic connector's parameters are
// whatever the user's spec declares, discovered at query time.
func (c *Connector) DiscoverParameters(ctx context.Context) []connectors.Parameter {
	return nil
}

// DiscoverSeries delegates to the last-built inner connector.
func (c *Connector) DiscoverSeries(ctx context.Context, p connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	if p.Params["specUrl"] != "" {
		return nil, fmt.Errorf("specUrl is not supported (SSRF safety); paste the connector YAML into the `spec` parameter instead of a URL")
	}
	inner, pass, err := c.buildInner(p, connectors.ConnectorConfig{})
	if err != nil {
		return nil, err
	}
	return inner.DiscoverSeries(ctx, connectors.QueryParams{
		ConnectorID: ID,
		Params:      pass,
		TimeRange:   p.TimeRange,
		Interval:    p.Interval,
	})
}

// RecommendPanels delegates to the last-built inner connector.
func (c *Connector) RecommendPanels(frames []*data.Frame) []connectors.PanelHint {
	if c.inner == nil {
		return nil
	}
	return c.inner.RecommendPanels(frames)
}
