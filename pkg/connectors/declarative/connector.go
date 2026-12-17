package declarative

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
)

// Connector implements the connectors.Connector interface for declarative connectors.
type Connector struct {
	spec       *Spec
	httpClient *http.Client
}

// New creates a new declarative connector with a plain HTTP client. Use it
// for trusted specs (shipped YAMLs); user-supplied specs go through
// NewWithClient with a netguard client.
func New(spec *Spec) (*Connector, error) {
	return NewWithClient(spec, &http.Client{Timeout: spec.ToMetadata().Timeout})
}

// NewWithClient creates a declarative connector that uses client.
func NewWithClient(spec *Spec, client *http.Client) (*Connector, error) {
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	return &Connector{spec: spec, httpClient: client}, nil
}

// ID returns the connector ID.
func (c *Connector) ID() string {
	return c.spec.ID
}

// Query executes a query against the configured data source.
func (c *Connector) Query(ctx context.Context, params connectors.QueryParams, cfg connectors.ConnectorConfig) ([]*data.Frame, error) {
	// Grafana's $__interval; fall back to 1h when the caller didn't set one.
	interval := params.Interval
	if interval.Duration <= 0 {
		interval = connectors.Interval{Duration: time.Hour}
	}
	req, err := c.spec.BuildRequest(ctx, params.Params, params.TimeRange, interval)
	if err != nil {
		return nil, err
	}

	// 3. Execute.
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("http request failed with status %d", resp.StatusCode)
	}

	// 4. Normalize.
	if c.spec.Response.Format == "csv" {
		bodyBytes, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("read response body: %w", err)
		}
		return NormalizeCSV(c.spec, bodyBytes)
	}

	var doc interface{}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	return NormalizeJSON(c.spec, doc)
}

// DiscoverParameters returns the parameters available for the connector.
func (c *Connector) DiscoverParameters(ctx context.Context) []connectors.Parameter {
	var result []connectors.Parameter
	for _, p := range c.spec.Parameters {
		result = append(result, connectors.Parameter{
			Name:        p.Name,
			Type:        p.Type,
			Description: p.Description,
			Default:     p.Default,
			Options:     p.Options,
		})
	}
	return result
}

// DiscoverSeries returns the series available in the connector.
func (c *Connector) DiscoverSeries(ctx context.Context, params connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	frames, err := c.Query(ctx, params, connectors.ConnectorConfig{})
	if err != nil {
		return nil, err
	}

	var series []connectors.SeriesInfo
	for _, frame := range frames {
		if len(frame.Fields) > 0 {
			timeField := frame.Fields[0]
			labels := timeField.Labels
			series = append(series, connectors.SeriesInfo{
				Labels: labels,
			})
		}
	}
	return series, nil
}

// RecommendPanels suggests panels for the given query.
func (c *Connector) RecommendPanels(frames []*data.Frame) []connectors.PanelHint {
	var hints []connectors.PanelHint
	for _, p := range c.spec.Panels {
		hints = append(hints, connectors.PanelHint{
			PanelID: p.Panel,
		})
	}
	return hints
}

// ValidateConfig checks if the provided parameters are valid for the spec.
func (c *Connector) ValidateConfig(cfg connectors.ConnectorConfig) error {
	// apiKey is always allowed (generic-only, Task 7).
	if _, ok := cfg.SecureJSONData["apiKey"]; ok {
		// apiKey is explicitly allowed
	}

	for _, p := range c.spec.Parameters {
		if val, ok := cfg.SecureJSONData[p.Name]; ok {
			if p.Type == "enum" {
				found := false
				for _, opt := range p.Options {
					if opt == val {
						found = true
						break
					}
				}
				if !found {
					return fmt.Errorf("parameter %q must be one of %v", p.Name, p.Options)
				}
			}
		}
	}
	return nil
}

// HealthCheck performs a simple health check.
func (c *Connector) HealthCheck(ctx context.Context) (connectors.Health, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// Build full URL for health check.
	fullURL := c.spec.BaseURL
	if !strings.HasSuffix(fullURL, "/") {
		fullURL += "/"
	}
	fullURL += "health"

	req, err := http.NewRequestWithContext(ctx, "GET", fullURL, nil)
	if err != nil {
		return connectors.Health{Status: "error"}, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return connectors.Health{Status: "error"}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return connectors.Health{Status: "error"}, fmt.Errorf("health check failed with status %d", resp.StatusCode)
	}

	return connectors.Health{Status: "ok"}, nil
}

// Metadata returns the connector metadata.
func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return c.spec.ToMetadata()
}

// BundledDir returns the directory holding the declarative connector YAMLs:
// $OPENOBSERVATORY_CONNECTORS_DIR when set, else the packaged "connectors" dir
// relative to the plugin binary's working directory.
func BundledDir() string {
	if dir := os.Getenv("OPENOBSERVATORY_CONNECTORS_DIR"); dir != "" {
		return dir
	}
	return "connectors"
}

// RegisterFromDir registers all connectors found in the specified directory.
func RegisterFromDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() && (strings.HasSuffix(entry.Name(), ".yml") || strings.HasSuffix(entry.Name(), ".yaml")) {
			f, err := os.Open(filepath.Join(dir, entry.Name()))
			if err != nil {
				return err
			}
			defer f.Close()

			spec, err := LoadSpec(f)
			if err != nil {
				return err
			}

			c, err := New(spec)
			if err != nil {
				return err
			}

			if err := connectors.RegisterErr(c); err != nil {
				return err
			}
		}
	}
	return nil
}

// UserAgent is sent on every declarative request unless the spec sets one.
const UserAgent = "OpenObservatory-Grafana-Datasource/1.0 (Grafana plugin; open data dashboards)"

// BuildRequest expands the spec's request templates (path, params, headers,
// body) into an HTTP request. Parameter defaults fill unset ${name}s. The
// query string comes from request.params only: a user param with the same
// key overrides that entry, and any other user param reaches the request only
// through ${name} templates, so path-only params and the generic connector's
// apiKey never leak into the URL.
func (s *Spec) BuildRequest(ctx context.Context, params map[string]string, tr data.TimeRange, interval connectors.Interval) (*http.Request, error) {
	effective := make(map[string]string, len(s.Parameters)+len(params))
	for _, p := range s.Parameters {
		effective[p.Name] = p.Default
	}
	for k, v := range params {
		effective[k] = v
	}
	expand := func(what, tmpl string) (string, error) {
		v, err := Expand(tmpl, effective, tr, interval)
		if err != nil {
			return "", fmt.Errorf("expand %s: %w", what, err)
		}
		return v, nil
	}

	path, err := expand("request path", s.Request.Path)
	if err != nil {
		return nil, err
	}
	queryValues := url.Values{}
	for k, tmpl := range s.Request.Params {
		if v, ok := params[k]; ok {
			queryValues.Set(k, v)
			continue
		}
		ev, err := expand(fmt.Sprintf("param %q", k), tmpl)
		if err != nil {
			return nil, err
		}
		queryValues.Set(k, ev)
	}
	fullURL := s.BaseURL + path
	if len(queryValues) > 0 {
		sep := "?"
		if strings.Contains(fullURL, "?") {
			sep = "&"
		}
		fullURL += sep + queryValues.Encode()
	}

	var body io.Reader
	if s.Request.Method != "" && !strings.EqualFold(s.Request.Method, http.MethodGet) {
		eb, err := expand("request body", s.Request.Body)
		if err != nil {
			return nil, err
		}
		body = strings.NewReader(eb)
	}
	req, err := http.NewRequestWithContext(ctx, s.Request.Method, fullURL, body)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	for k, tmpl := range s.Request.Headers {
		v, err := expand(fmt.Sprintf("header %q", k), tmpl)
		if err != nil {
			return nil, err
		}
		req.Header.Set(k, v)
	}
	// Some public APIs (e.g. Wikimedia) reject requests without a descriptive
	// User-Agent; specs can still set their own.
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", UserAgent)
	}
	if body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}
