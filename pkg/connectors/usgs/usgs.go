package usgs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/frames"
)

// ID is the registry id of the built-in USGS earthquakes connector.
const ID = "usgs-earthquakes"

// otherLabel is the group label for places that overflow the group cap.
const otherLabel = "other"

// maxGroups caps the number of place groups returned per query; overflow
// features are merged into the otherLabel group.
const maxGroups = 20

// USGSResponse is the schema for the USGS earthquake GeoJSON feed.
type USGSResponse struct {
	Type     string              `json:"type"`
	Features []earthquakeFeature `json:"features"`
}

// earthquakeFeature is a single Feature in the feed.
type earthquakeFeature struct {
	Type       string               `json:"type"`
	Properties earthquakeProperties `json:"properties"`
	Geometry   earthquakeGeometry   `json:"geometry"`
}

type earthquakeProperties struct {
	Time  FlexTime `json:"time"`
	Mag   float64  `json:"mag"`
	Place string   `json:"place"`
}

// earthquakeGeometry holds [lon, lat, depth].
type earthquakeGeometry struct {
	Coordinates []float64 `json:"coordinates"`
}

// FlexTime accepts both forms of the USGS `time` property: a millisecond-
// epoch number (what the live feed sends) and an RFC3339 string.
type FlexTime struct{ t time.Time }

// UnmarshalJSON parses a millisecond-epoch number or an RFC3339 string.
func (f *FlexTime) UnmarshalJSON(b []byte) error {
	var ms int64
	if err := json.Unmarshal(b, &ms); err == nil {
		f.t = time.UnixMilli(ms)
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("usgs time: unsupported JSON value %s", string(b))
	}
	tt, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return fmt.Errorf("usgs time %q: %w", s, err)
	}
	f.t = tt
	return nil
}

// MarshalJSON emits RFC3339 so round-trips through JSON stay valid.
func (f FlexTime) MarshalJSON() ([]byte, error) {
	return json.Marshal(f.t.Format(time.RFC3339))
}

// Time returns the parsed event time.
func (f FlexTime) Time() time.Time { return f.t }

// Connector implements connectors.Connector for the USGS earthquakes feed.
type Connector struct {
	baseURL string
	client  *http.Client
	now     func() time.Time
}

// New creates a new USGS connector.
func New() *Connector {
	return &Connector{
		baseURL: "https://earthquake.usgs.gov/earthquakes/feed/v1.0/summary",
		client:  &http.Client{Timeout: 10 * time.Second},
		now:     time.Now,
	}
}

// NewWithBaseURL allows overriding the base URL for testing.
func NewWithBaseURL(baseURL string) *Connector {
	return &Connector{
		baseURL: baseURL,
		client:  &http.Client{Timeout: 10 * time.Second},
		now:     time.Now,
	}
}

func (c *Connector) ID() string { return ID }

func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{
		ID:              ID,
		Name:            "USGS Earthquakes",
		Description:     "Real-time earthquake activity from USGS.",
		Semantics:       connectors.SemanticsGeoPoint,
		CuriosityPrompt: "Where is the planet currently restless?",
		Timeout:         10 * time.Second,
	}
}

func (c *Connector) ValidateConfig(cfg connectors.ConnectorConfig) error {
	return nil // Public feed, no config required.
}

func (c *Connector) HealthCheck(ctx context.Context) (connectors.Health, error) {
	url := c.baseURL + "/all_hour.geojson"
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return connectors.Health{Status: "error"}, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return connectors.Health{Status: "error"}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return connectors.Health{Status: "error"}, fmt.Errorf("health check failed: %d", resp.StatusCode)
	}
	return connectors.Health{Status: "ok"}, nil
}

func (c *Connector) DiscoverParameters(ctx context.Context) []connectors.Parameter {
	return []connectors.Parameter{
		{
			Name:        "magnitude",
			Description: "Minimum earthquake magnitude (USGS summary feed bucket).",
			Type:        "enum",
			Default:     "2.5",
			Options:     magnitudeOptions,
		},
	}
}

func (c *Connector) DiscoverSeries(ctx context.Context, p connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	frames, err := c.Query(ctx, p, connectors.ConnectorConfig{})
	if err != nil {
		return nil, err
	}
	series := make([]connectors.SeriesInfo, 0, len(frames))
	for _, f := range frames {
		series = append(series, connectors.SeriesInfo{Name: f.Name, Labels: constantLabels(f)})
	}
	return series, nil
}

// constantLabels reads the constant string fields (labels) off a frame built
// by frames.Builder, skipping Time and Value.
func constantLabels(f *data.Frame) map[string]string {
	labels := make(map[string]string)
	for _, field := range f.Fields {
		if field.Name == "Time" || field.Name == "Value" {
			continue
		}
		if field.Type() == data.FieldTypeString {
			if s, ok := field.At(0).(string); ok {
				labels[field.Name] = s
			}
		}
	}
	return labels
}

func (c *Connector) Query(ctx context.Context, p connectors.QueryParams, cfg connectors.ConnectorConfig) ([]*data.Frame, error) {
	mag := p.Params["magnitude"]
	if mag == "" {
		mag = "2.5"
	}
	if !validMagnitude(mag) {
		return nil, fmt.Errorf("unknown magnitude %q; want one of %v", mag, magnitudeOptions)
	}
	url := fmt.Sprintf("%s/%s_%s.geojson", c.baseURL, mag, feedWindow(p.TimeRange.From, c.now()))

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("USGS API error: %d", resp.StatusCode)
	}

	var doc USGSResponse
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode USGS response: %w", err)
	}

	// Filter by time range.
	startTime := p.TimeRange.From
	endTime := p.TimeRange.To
	if endTime.IsZero() {
		endTime = c.now()
	}

	// Group features by place: one frame per place, in first-seen order,
	// capped at maxGroups with overflow merged into the "other" group.
	builders := make(map[string]*frames.Builder)
	order := []string{} // group keys in first-seen order
	placeToGroup := make(map[string]string)

	for _, feat := range doc.Features {
		featTime := feat.Properties.Time.Time()
		if featTime.IsZero() || featTime.Before(startTime) || featTime.After(endTime) {
			continue
		}
		coords := feat.Geometry.Coordinates
		if len(coords) < 2 {
			continue
		}

		place := feat.Properties.Place
		key, ok := placeToGroup[place]
		if !ok {
			if len(order) < maxGroups {
				key = place
			} else {
				key = otherLabel
			}
			if _, exists := builders[key]; !exists {
				// Group labels come from the first feature in the group:
				// place name plus its [lon, lat] coordinates.
				labels := map[string]string{
					"place": key,
					"lat":   fmt.Sprintf("%f", coords[1]),
					"lon":   fmt.Sprintf("%f", coords[0]),
				}
				// Name the frame after its place so legends tell series apart.
				builders[key] = frames.New(key, labels)
				order = append(order, key)
			}
		}
		placeToGroup[place] = key
		builders[key].Append(featTime, feat.Properties.Mag)
	}

	out := make([]*data.Frame, 0, len(order))
	for _, key := range order {
		out = append(out, builders[key].Done(frames.FrameMeta{
			Semantics:   connectors.SemanticsEvent,
			Source:      "USGS",
			ConnectorID: ID,
			Parameter:   "magnitude=" + mag,
		}))
	}
	return out, nil
}

func (c *Connector) RecommendPanels(frames []*data.Frame) []connectors.PanelHint {
	return []connectors.PanelHint{
		{PanelID: "timeseries", Reason: "Show earthquake frequency over time"},
		{PanelID: "state-timeline", Reason: "Visualize earthquake events and magnitudes"},
		{PanelID: "geomap", Reason: "Display earthquake locations on a map"},
	}
}

// magnitudeOptions are the USGS summary-feed magnitude buckets; see
// https://earthquake.usgs.gov/earthquakes/feed/v1.0/geojson.php.
var magnitudeOptions = []string{"significant", "4.5", "2.5", "1.0", "all"}

func validMagnitude(m string) bool {
	for _, o := range magnitudeOptions {
		if m == o {
			return true
		}
	}
	return false
}

// feedWindow picks the smallest summary feed (past day, week, or month) that
// covers a range starting at from. Feeds are relative to now, so anything
// older than 30 days is filtered out by the time-range check in Query.
func feedWindow(from, now time.Time) string {
	age := now.Sub(from)
	switch {
	case from.IsZero() || age <= 24*time.Hour:
		return "day"
	case age <= 7*24*time.Hour:
		return "week"
	default:
		return "month"
	}
}
