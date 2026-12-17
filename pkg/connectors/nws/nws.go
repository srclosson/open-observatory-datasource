// Package nws implements a connector for the US National Weather Service API
// (api.weather.gov): station observations and active weather alerts. The data
// is public domain and needs no key, only a User-Agent header.
package nws

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/frames"
	"github.com/srclosson/open-observatory-datasource/pkg/memo"
)

// ID is the registry id of the NWS connector.
const ID = "nws"

// DefaultBaseURL is the public NWS API.
const DefaultBaseURL = "https://api.weather.gov"

const (
	DatasetObservations = "observations"
	DatasetAlerts       = "alerts"

	defaultStation   = "KNYC" // New York City, Central Park
	defaultVariables = "temperature"
	// The API keeps about a week of observations per station.
	retention = 7 * 24 * time.Hour
	userAgent = "open-observatory-grafana-datasource"
)

// Variable is one observed quantity, named the same in the NWS and ECCC
// connectors so dashboards can switch between them.
type Variable struct {
	Key, Label, Unit string
	field            string // NWS observation property
}

// Variables lists the observation quantities in display order.
var Variables = []Variable{
	{"temperature", "Temperature", "°C", "temperature"},
	{"dewpoint", "Dew point", "°C", "dewpoint"},
	{"humidity", "Relative humidity", "%", "relativeHumidity"},
	{"wind_speed", "Wind speed", "km/h", "windSpeed"},
	{"wind_gust", "Wind gust", "km/h", "windGust"},
	{"wind_direction", "Wind direction", "°", "windDirection"},
	{"pressure", "Station pressure", "hPa", "barometricPressure"},
	{"mslp", "Sea-level pressure", "hPa", "seaLevelPressure"},
	{"visibility", "Visibility", "km", "visibility"},
	{"precipitation", "Precipitation (last hour)", "mm", "precipitationLastHour"},
	{"wind_chill", "Wind chill", "°C", "windChill"},
	{"heat_index", "Heat index", "°C", "heatIndex"},
}

// Connector implements connectors.Connector for the NWS API.
type Connector struct {
	base     string
	client   *http.Client
	now      func() time.Time
	stations *memo.Cache[string, string] // "lat,lon" -> nearest station id
	places   *memo.Cache[string, [2]float64]
}

// New creates a connector for the public NWS API.
func New() *Connector { return NewWithBaseURL(DefaultBaseURL) }

// NewWithBaseURL creates a connector against another base URL (tests).
func NewWithBaseURL(base string) *Connector {
	return &Connector{
		base:     strings.TrimRight(base, "/"),
		client:   &http.Client{Timeout: 30 * time.Second},
		now:      time.Now,
		stations: memo.New[string, string](30 * 24 * time.Hour),
		places:   memo.New[string, [2]float64](30 * 24 * time.Hour),
	}
}

func (c *Connector) ID() string { return ID }

func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{
		ID:              ID,
		Name:            "US National Weather Service",
		Description:     "Station observations (temperature, wind, pressure, ...) and active watches, warnings and advisories for the United States.",
		DocsURL:         "https://www.weather.gov/documentation/services-web-api",
		Semantics:       connectors.SemanticsGauge,
		Frequency:       "hourly",
		CuriosityPrompt: "Is it colder in Central Park right now than at the airport?",
		CacheTTL:        5 * time.Minute,
		Timeout:         30 * time.Second,
	}
}

func (c *Connector) ValidateConfig(connectors.ConnectorConfig) error { return nil }

func (c *Connector) HealthCheck(ctx context.Context) (connectors.Health, error) {
	if _, err := c.get(ctx, c.base+"/stations/"+defaultStation); err != nil {
		return connectors.Health{Status: "error"}, err
	}
	return connectors.Health{Status: "ok", Message: "api.weather.gov is reachable"}, nil
}

func (c *Connector) DiscoverParameters(context.Context) []connectors.Parameter {
	keys := make([]string, len(Variables))
	for i, v := range Variables {
		keys[i] = v.Key
	}
	return []connectors.Parameter{
		{Name: "dataset", Type: "enum", Options: []string{DatasetObservations, DatasetCurrent, DatasetAlerts}, Default: DatasetObservations},
		{Name: "stations", Description: "Current conditions: station ids, comma-separated", Type: "string", SupportsVariable: true},
		{Name: "station", Description: "Station id (e.g. KNYC); empty = nearest to lat/lon", Type: "string", Default: defaultStation, SupportsVariable: true},
		{Name: "lat", Description: "Latitude (nearest station, or alerts at a point)", Type: "number", SupportsVariable: true},
		{Name: "lon", Description: "Longitude", Type: "number", SupportsVariable: true},
		{Name: "variables", Description: "Comma-separated: " + strings.Join(keys, ", "), Type: "string", Default: defaultVariables},
		{Name: "area", Description: "Alerts: state or marine area codes, comma-separated (e.g. NY, WA); empty = all", Type: "string", SupportsVariable: true},
	}
}

func (c *Connector) DiscoverSeries(context.Context, connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	return nil, fmt.Errorf("pick a station and variables in the query editor")
}

func (c *Connector) RecommendPanels([]*data.Frame) []connectors.PanelHint {
	return []connectors.PanelHint{
		{PanelID: "timeseries", Reason: "observations are hourly time series"},
		{PanelID: "table", Reason: "alerts are a list of events"},
	}
}

// Query dispatches to the chosen dataset.
func (c *Connector) Query(ctx context.Context, p connectors.QueryParams, _ connectors.ConnectorConfig) ([]*data.Frame, error) {
	switch ds := p.Params["dataset"]; ds {
	case "", DatasetObservations:
		return c.queryObservations(ctx, p)
	case DatasetCurrent:
		return c.queryCurrent(ctx, p)
	case DatasetAlerts:
		return c.queryAlerts(ctx, p)
	default:
		return nil, fmt.Errorf("unknown NWS dataset %q (use observations, current or alerts)", ds)
	}
}

func (c *Connector) get(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/geo+json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("NWS HTTP %d: %s", resp.StatusCode, problem(body))
	}
	return body, nil
}

// problem extracts an RFC 7807 problem's detail and parameter errors.
func problem(body []byte) string {
	var p struct {
		Title           string `json:"title"`
		Detail          string `json:"detail"`
		ParameterErrors []struct {
			Parameter, Message string
		} `json:"parameterErrors"`
	}
	if json.Unmarshal(body, &p) == nil && (p.Detail != "" || p.Title != "") {
		parts := []string{firstNonEmpty(p.Detail, p.Title)}
		for _, e := range p.ParameterErrors {
			parts = append(parts, e.Parameter+": "+e.Message)
		}
		return strings.Join(parts, "; ")
	}
	s := strings.TrimSpace(string(body))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// --- observations ---

type quantity struct {
	UnitCode string   `json:"unitCode"`
	Value    *float64 `json:"value"`
}

type observation struct {
	Properties map[string]json.RawMessage `json:"properties"`
}

func (c *Connector) queryObservations(ctx context.Context, p connectors.QueryParams) ([]*data.Frame, error) {
	vars, err := pickVariables(p.Params["variables"])
	if err != nil {
		return nil, err
	}
	station, err := c.station(ctx, p.Params)
	if err != nil {
		return nil, err
	}

	now := c.now().UTC()
	from, to := p.TimeRange.From.UTC(), p.TimeRange.To.UTC()
	if to.IsZero() || to.After(now) {
		to = now
	}
	if from.IsZero() {
		from = to.Add(-24 * time.Hour)
	}
	truncated := false
	if oldest := now.Add(-retention); from.Before(oldest) {
		from, truncated = oldest, true
	}
	if !from.Before(to) {
		return []*data.Frame{notice("The NWS keeps only the last 7 days of observations; choose a more recent time range.")}, nil
	}

	q := url.Values{"start": {from.Format(time.RFC3339)}, "end": {to.Format(time.RFC3339)}}
	body, err := c.get(ctx, c.base+"/stations/"+url.PathEscape(station)+"/observations?"+q.Encode())
	if err != nil {
		return nil, err
	}
	var resp struct {
		Features []observation `json:"features"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decode NWS observations: %w", err)
	}
	if len(resp.Features) == 0 {
		return []*data.Frame{notice(fmt.Sprintf("No observations from station %s in this range. Check the station id (e.g. KNYC, KSEA) or widen the range.", station))}, nil
	}

	type point struct {
		t     time.Time
		props map[string]json.RawMessage
	}
	pts := make([]point, 0, len(resp.Features))
	name := ""
	for _, f := range resp.Features {
		var ts string
		if json.Unmarshal(f.Properties["timestamp"], &ts) != nil {
			continue
		}
		t, err := time.Parse(time.RFC3339, ts)
		if err != nil {
			continue
		}
		if name == "" {
			_ = json.Unmarshal(f.Properties["stationName"], &name)
		}
		pts = append(pts, point{t, f.Properties})
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].t.Before(pts[j].t) })

	labels := map[string]string{"station": station}
	if name != "" {
		labels["station_name"] = name
	}
	var out []*data.Frame
	for _, v := range vars {
		b := frames.New(v.Label, cloneLabels(labels, "variable", v.Key))
		n := 0
		for _, pt := range pts {
			var qv quantity
			if json.Unmarshal(pt.props[v.field], &qv) != nil || qv.Value == nil {
				continue
			}
			val, ok := convert(*qv.Value, qv.UnitCode, v.Unit)
			if !ok {
				continue
			}
			b.Append(pt.t, val)
			n++
		}
		if n == 0 {
			continue // the station doesn't report this quantity
		}
		f := b.Done(frames.FrameMeta{
			Semantics:   connectors.SemanticsGauge,
			Unit:        v.Unit,
			Source:      "US National Weather Service",
			ConnectorID: ID,
			Parameter:   "station=" + station,
			Frequency:   "hourly",
		})
		out = append(out, f)
	}
	if len(out) == 0 {
		return []*data.Frame{notice(fmt.Sprintf("Station %s reported none of the chosen variables in this range.", station))}, nil
	}
	if truncated {
		out[0].Meta.Notices = append(out[0].Meta.Notices, data.Notice{Severity: data.NoticeSeverityInfo,
			Text: "The NWS keeps only the last 7 days of observations; older times are empty."})
	}
	return out, nil
}

// station returns the station param, or the one nearest lat/lon.
func (c *Connector) station(ctx context.Context, params map[string]string) (string, error) {
	if s := strings.ToUpper(strings.TrimSpace(params["station"])); s != "" {
		return s, nil
	}
	lat, lon := strings.TrimSpace(params["lat"]), strings.TrimSpace(params["lon"])
	if lat == "" && lon == "" {
		return defaultStation, nil
	}
	pt, err := point(lat, lon)
	if err != nil {
		return "", err
	}
	return c.stations.Get(pt, func() (string, error) {
		body, err := c.get(ctx, c.base+"/points/"+pt)
		if err != nil {
			return "", fmt.Errorf("look up %s: %w (the NWS covers the United States only)", pt, err)
		}
		var meta struct {
			Properties struct {
				ObservationStations string `json:"observationStations"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(body, &meta); err != nil || meta.Properties.ObservationStations == "" {
			return "", fmt.Errorf("no NWS observation stations near %s", pt)
		}
		body, err = c.get(ctx, meta.Properties.ObservationStations)
		if err != nil {
			return "", err
		}
		var list struct {
			Features []struct {
				Properties struct {
					StationIdentifier string `json:"stationIdentifier"`
				} `json:"properties"`
			} `json:"features"`
		}
		if err := json.Unmarshal(body, &list); err != nil || len(list.Features) == 0 {
			return "", fmt.Errorf("no NWS observation stations near %s", pt)
		}
		return list.Features[0].Properties.StationIdentifier, nil // nearest first
	})
}

// point validates lat/lon and formats them as the API expects (4 decimals).
func point(lat, lon string) (string, error) {
	la, err1 := strconv.ParseFloat(lat, 64)
	lo, err2 := strconv.ParseFloat(lon, 64)
	if err1 != nil || err2 != nil || la < -90 || la > 90 || lo < -180 || lo > 180 {
		return "", fmt.Errorf("latitude %q and longitude %q must be decimal degrees", lat, lon)
	}
	return strconv.FormatFloat(la, 'f', 4, 64) + "," + strconv.FormatFloat(lo, 'f', 4, 64), nil
}

// convert maps a WMO unit code value to the variable's display unit.
func convert(v float64, code, unit string) (float64, bool) {
	code = strings.TrimPrefix(code, "wmoUnit:")
	switch unit {
	case "°C":
		switch code {
		case "degC":
			return v, true
		case "degF":
			return (v - 32) * 5 / 9, true
		case "K":
			return v - 273.15, true
		}
	case "km/h":
		switch code {
		case "km_h-1":
			return v, true
		case "m_s-1":
			return v * 3.6, true
		case "kn":
			return v * 1.852, true
		}
	case "hPa":
		switch code {
		case "Pa":
			return v / 100, true
		case "hPa":
			return v, true
		}
	case "km":
		switch code {
		case "m":
			return v / 1000, true
		case "km":
			return v, true
		}
	case "mm":
		switch code {
		case "mm":
			return v, true
		case "m":
			return v * 1000, true
		}
	case "%":
		return v, code == "percent"
	case "°":
		return v, code == "degree_(angle)"
	}
	return 0, false
}

func pickVariables(s string) ([]Variable, error) {
	keys := splitList(s)
	if len(keys) == 0 {
		keys = []string{defaultVariables}
	}
	var out []Variable
	for _, k := range keys {
		found := false
		for _, v := range Variables {
			if v.Key == strings.ToLower(k) {
				out = append(out, v)
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown variable %q (use %s)", k, variableKeys())
		}
	}
	return out, nil
}

func variableKeys() string {
	keys := make([]string, len(Variables))
	for i, v := range Variables {
		keys[i] = v.Key
	}
	return strings.Join(keys, ", ")
}

// --- alerts ---

type alertFeature struct {
	ID       string          `json:"id"`
	Geometry json.RawMessage `json:"geometry"`
	Props    struct {
		Event       string `json:"event"`
		Severity    string `json:"severity"`
		Urgency     string `json:"urgency"`
		Certainty   string `json:"certainty"`
		Headline    string `json:"headline"`
		AreaDesc    string `json:"areaDesc"`
		Sent        string `json:"sent"`
		Effective   string `json:"effective"`
		Onset       string `json:"onset"`
		Expires     string `json:"expires"`
		Ends        string `json:"ends"`
		SenderName  string `json:"senderName"`
		MessageType string `json:"messageType"`
		Description string `json:"description"`
		Instruction string `json:"instruction"`
	} `json:"properties"`
}

// SeverityRank orders CAP severities for color mapping (Extreme = 4).
var SeverityRank = map[string]int64{"Extreme": 4, "Severe": 3, "Moderate": 2, "Minor": 1, "Unknown": 0}

func (c *Connector) queryAlerts(ctx context.Context, p connectors.QueryParams) ([]*data.Frame, error) {
	q := url.Values{}
	var area []string
	for _, a := range splitList(strings.ToUpper(p.Params["area"])) {
		if a == "ALL" || a == "*" {
			area = nil // everywhere
			break
		}
		if len(a) != 2 || strings.ToUpper(a) != a || strings.ContainsAny(a, "0123456789 ") {
			return nil, fmt.Errorf("unknown area %q (use two-letter state or marine area codes such as NY or PZ, or all)", a)
		}
		area = append(area, a)
	}
	if len(area) > 0 {
		q.Set("area", strings.Join(area, ","))
	} else if strings.EqualFold(strings.TrimSpace(p.Params["area"]), "all") || strings.TrimSpace(p.Params["area"]) == "*" {
		// every active alert
	} else if lat, lon := strings.TrimSpace(p.Params["lat"]), strings.TrimSpace(p.Params["lon"]); lat != "" || lon != "" {
		pt, err := point(lat, lon)
		if err != nil {
			return nil, err
		}
		q.Set("point", pt)
	}
	u := c.base + "/alerts/active"
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	body, err := c.get(ctx, u)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Features []alertFeature `json:"features"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decode NWS alerts: %w", err)
	}
	if len(resp.Features) == 0 {
		return []*data.Frame{notice("No active NWS alerts for this area.")}, nil
	}
	sort.SliceStable(resp.Features, func(i, j int) bool {
		return SeverityRank[resp.Features[i].Props.Severity] > SeverityRank[resp.Features[j].Props.Severity]
	})

	n := len(resp.Features)
	var (
		times                                  = make([]time.Time, 0, n)
		onsets, expires, ends                  = make([]*time.Time, 0, n), make([]*time.Time, 0, n), make([]*time.Time, 0, n)
		events, severities, urgencies, certs   = make([]string, 0, n), make([]string, 0, n), make([]string, 0, n), make([]string, 0, n)
		headlines, areas, senders, types, desc = make([]string, 0, n), make([]string, 0, n), make([]string, 0, n), make([]string, 0, n), make([]string, 0, n)
		instr, ids                             = make([]string, 0, n), make([]string, 0, n)
		ranks                                  = make([]int64, 0, n)
		lats, lons                             = make([]*float64, 0, n), make([]*float64, 0, n)
	)
	for _, a := range resp.Features {
		pr := a.Props
		t := parseTime(firstNonEmpty(pr.Effective, pr.Sent))
		if t == nil {
			continue
		}
		times = append(times, *t)
		onsets = append(onsets, parseTime(pr.Onset))
		expires = append(expires, parseTime(pr.Expires))
		ends = append(ends, parseTime(pr.Ends))
		events = append(events, pr.Event)
		severities = append(severities, pr.Severity)
		ranks = append(ranks, SeverityRank[pr.Severity])
		urgencies = append(urgencies, pr.Urgency)
		certs = append(certs, pr.Certainty)
		headlines = append(headlines, pr.Headline)
		areas = append(areas, pr.AreaDesc)
		senders = append(senders, pr.SenderName)
		types = append(types, pr.MessageType)
		desc = append(desc, pr.Description)
		instr = append(instr, pr.Instruction)
		ids = append(ids, a.ID)
		la, lo, ok := Centroid(a.Geometry)
		if ok {
			lats, lons = append(lats, &la), append(lons, &lo)
		} else {
			lats, lons = append(lats, nil), append(lons, nil)
		}
	}
	f := data.NewFrame("NWS active alerts",
		data.NewField("time", nil, times),
		data.NewField("event", nil, events),
		data.NewField("severity", nil, severities),
		data.NewField("severity_rank", nil, ranks),
		data.NewField("urgency", nil, urgencies),
		data.NewField("certainty", nil, certs),
		data.NewField("headline", nil, headlines),
		data.NewField("area", nil, areas),
		data.NewField("onset", nil, onsets),
		data.NewField("expires", nil, expires),
		data.NewField("ends", nil, ends),
		data.NewField("sender", nil, senders),
		data.NewField("message_type", nil, types),
		data.NewField("description", nil, desc),
		data.NewField("instruction", nil, instr),
		data.NewField("latitude", nil, lats),
		data.NewField("longitude", nil, lons),
		data.NewField("id", nil, ids),
	)
	f.SetMeta(&data.FrameMeta{PreferredVisualization: data.VisTypeTable})
	return []*data.Frame{f}, nil
}

// Centroid returns a GeoJSON geometry's position: a Point, or the average
// of a Polygon's (or a MultiPolygon's first polygon's) outer ring.
func Centroid(raw json.RawMessage) (lat, lon float64, ok bool) {
	var g struct {
		Type        string          `json:"type"`
		Coordinates json.RawMessage `json:"coordinates"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &g) != nil {
		return 0, 0, false
	}
	var ring [][]float64
	switch g.Type {
	case "Point":
		var pt []float64
		if json.Unmarshal(g.Coordinates, &pt) == nil && len(pt) >= 2 {
			return pt[1], pt[0], true
		}
		return 0, 0, false
	case "Polygon":
		var rings [][][]float64
		if json.Unmarshal(g.Coordinates, &rings) != nil || len(rings) == 0 {
			return 0, 0, false
		}
		ring = rings[0]
	case "MultiPolygon":
		var polys [][][][]float64
		if json.Unmarshal(g.Coordinates, &polys) != nil || len(polys) == 0 || len(polys[0]) == 0 {
			return 0, 0, false
		}
		ring = polys[0][0]
	default:
		return 0, 0, false
	}
	// A closed ring repeats its first point; leave it out of the average.
	if len(ring) > 1 && ring[0][0] == ring[len(ring)-1][0] && ring[0][1] == ring[len(ring)-1][1] {
		ring = ring[:len(ring)-1]
	}
	if len(ring) == 0 {
		return 0, 0, false
	}
	for _, pt := range ring {
		if len(pt) < 2 {
			return 0, 0, false
		}
		lon += pt[0]
		lat += pt[1]
	}
	n := float64(len(ring))
	return lat / n, lon / n, true
}

// --- helpers ---

func parseTime(s string) *time.Time {
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

func cloneLabels(base map[string]string, k, v string) map[string]string {
	out := make(map[string]string, len(base)+1)
	for bk, bv := range base {
		out[bk] = bv
	}
	out[k] = v
	return out
}

func notice(text string) *data.Frame {
	f := data.NewFrame("")
	f.SetMeta(&data.FrameMeta{Notices: []data.Notice{{Severity: data.NoticeSeverityInfo, Text: text}}})
	return f
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
