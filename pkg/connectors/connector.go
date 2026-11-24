package connectors

import (
	"context"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// ConnectorMetadata holds the metadata for a connector.
type ConnectorMetadata struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	DocsURL     string `json:"docsURL"`
	Defaults    ConnectorConfig `json:"defaults"`
}

// ConnectorConfig holds the default configuration values for a connector.
type ConnectorConfig struct {
	CacheTTL     int    `json:"cache_ttl"`
	RateLimit    int    `json:"rate_limit"`
	Timeout      int    `json:"timeout"`
	APIKey       string `json:"apiKey"`
}

// Health represents the result of a health check.
type Health struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

// QueryParams represents the parameters for a connector query.
type QueryParams struct {
	ConnectorID  string
	Parameters   map[string]string
	TimeRange    *TimeRange
}

// TimeRange represents a Grafana time range.
type TimeRange struct {
	From int64
	To   int64
}

// SeriesInfo holds information about a series discovered via DiscoverSeries.
type SeriesInfo struct {
	ID      string
	Labels  map[string]string
	Options []string
}

// PanelHint represents a recommendation for a Grafana panel type.
type PanelHint struct {
	PanelID     string
	FieldConfig map[string]interface{}
	Reason    string
}

// Parameter represents a typed parameter with a default value and $var note.
type Parameter struct {
	Name        string
	Label       string
	Description string
	Default     string
	IsTemplate  bool // whether the parameter supports $var substitution
}

// Connector is the interface that all data source connectors must implement.
type Connector interface {
	ID() string
	Metadata() ConnectorMetadata
	ValidateConfig(cfg ConnectorConfig) error
	HealthCheck(ctx context.Context) (Health, error)
	DiscoverParameters(ctx context.Context) []Parameter
	DiscoverSeries(ctx context.Context, p QueryParams) ([]SeriesInfo, error)
	Query(ctx context.Context, q QueryParams) ([]*data.Frame, error)
	RecommendPanels(frames []*data.Frame) []PanelHint
}

// ConnectorManager defines the minimal interface needed for the registry
// to manage connector lifecycle. The full registry interface lives in registry.go.
type ConnectorManager interface {
	Register(c Connector)
	Get(id string) (Connector, error)
	All() []Connector
}

// NewConnector creates a new connector instance from a declarative definition.
func NewConnector(def *ConnectorDefinition) Connector {
	// Implementation will be provided in Task 6
	return nil
}

// ConnectorDefinition represents a declarative YAML connector definition.
type ConnectorDefinition struct {
	ID          string            `yaml:"id"`
	Name        string            `yaml:"name"`
	BaseURL     string            `yaml:"base_url"`
	Method      string            `yaml:"method"`
	Path        string            `yaml:"path"`
	Response    ConnectorResponse `yaml:"response"`
	Metadata    ConnectorMetadata `yaml:"metadata"`
}

// ConnectorResponse defines how to extract data from the response.
type ConnectorResponse struct {
	Format         string `yaml:"format"`
	ListPath       string `yaml:"list_path"`
	Timestamp      string `yaml:"timestamp"`
	Value          string `yaml:"value"`
	Labels         string `yaml:"labels"`
	LabelSeparator string `yaml:"label_separator"`
}