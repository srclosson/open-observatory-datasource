package connectors

import (
	"context"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// MeasurementSemantics represents the data semantics assigned to a connector.
type MeasurementSemantics string

const (
	SemanticsGauge        MeasurementSemantics = "gauge"
	SemanticsCounter      MeasurementSemantics = "counter"
	SemanticsEvent        MeasurementSemantics = "event"
	SemanticsGeoPoint     MeasurementSemantics = "geo_point"
	SemanticsDistribution MeasurementSemantics = "distribution"
)

// Health summarizes a connector health status.
type Health struct {
	Status, Message string
}

// Parameter describes a data source parameter.
type Parameter struct {
	Name             string
	Description      string
	Type             string // "string" | "number" | "bool" | "enum"
	Default          string
	Options          []string
	SupportsVariable bool
}

// SeriesInfo holds metadata about a returned series.
type SeriesInfo struct {
	Name   string
	Labels map[string]string
}

// Interval carries Grafana's query interval ($__interval).
// (Ruling: SDK has no data.Interval; local type stands in.)
type Interval struct{ Duration time.Duration }

// QueryParams contains the arguments for a Query.
type QueryParams struct {
	ConnectorID string
	Params      map[string]string
	TimeRange   data.TimeRange
	Interval    Interval
}

// ConnectorConfig holds configuration, exposing only secure JSON data.
type ConnectorConfig struct{ SecureJSONData map[string]string }

// PanelHint is a recommendation for a Grafana panel.
type PanelHint struct {
	PanelID     string
	FieldConfig map[string]interface{}
	Reason      string
}

// ConnectorMetadata describes the public properties of a connector.
type ConnectorMetadata struct {
	ID              string
	Name            string
	Description     string
	DocsURL         string
	Unit            string
	Semantics       MeasurementSemantics
	Frequency       string
	CuriosityPrompt string
	CacheTTL        time.Duration
	RateLimit       float64 // requests/second
	Timeout         time.Duration
}

// Connector is the interface all connectors must implement.
type Connector interface {
	ID() string
	Metadata() ConnectorMetadata
	ValidateConfig(cfg ConnectorConfig) error
	HealthCheck(ctx context.Context) (Health, error)
	DiscoverParameters(ctx context.Context) []Parameter
	DiscoverSeries(ctx context.Context, p QueryParams) ([]SeriesInfo, error)
	Query(ctx context.Context, p QueryParams, cfg ConnectorConfig) ([]*data.Frame, error)
	RecommendPanels(frames []*data.Frame) []PanelHint
}

// Option is one entry of a catalog search served to the query editor's
// pickers (Grafana ComboboxOption shape).
type Option struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}
