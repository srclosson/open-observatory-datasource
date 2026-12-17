// Package nasa implements a connector for three keyless NASA data services:
//
//   - POWER (power.larc.nasa.gov): daily or monthly weather and solar data
//     for any latitude/longitude since 1981, from satellites and models.
//   - EONET (eonet.gsfc.nasa.gov): natural events (wildfires, storms,
//     volcanoes, sea ice, ...) with their locations.
//   - GISTEMP (data.giss.nasa.gov): the global surface temperature anomaly.
package nasa

import (
	"context"
	"encoding/csv"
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

// ID is the registry id of the NASA connector.
const ID = "nasa"

// Base URLs of the three services.
type Endpoints struct {
	POWER, EONET, GISTEMP string
}

// DefaultEndpoints are NASA's public services.
var DefaultEndpoints = Endpoints{
	POWER:   "https://power.larc.nasa.gov/api",
	EONET:   "https://eonet.gsfc.nasa.gov/api/v3",
	GISTEMP: "https://data.giss.nasa.gov/gistemp/tabledata_v4",
}

const (
	DatasetPOWER   = "power"
	DatasetEONET   = "eonet"
	DatasetGISTEMP = "gistemp"

	defaultLat       = "45.42" // Ottawa
	defaultLon       = "-75.70"
	defaultParameter = "T2M"
	maxParameters    = 10
	powerFill        = -999
	// Ranges longer than this use POWER's monthly data instead of daily.
	dailyLimit   = 3 * 366 * 24 * time.Hour
	eonetLimit   = 1000
	powerStartYr = 1981
)

// Connector implements connectors.Connector for NASA.
type Connector struct {
	ep     Endpoints
	client *http.Client
	now    func() time.Time
	csvs   *memo.Cache[string, [][]string]
}

// New creates a connector for NASA's public services.
func New() *Connector { return NewWithEndpoints(DefaultEndpoints) }

// NewWithEndpoints creates a connector against other base URLs (tests).
func NewWithEndpoints(ep Endpoints) *Connector {
	return &Connector{
		ep:     ep,
		client: &http.Client{Timeout: 60 * time.Second},
		now:    time.Now,
		csvs:   memo.New[string, [][]string](6 * time.Hour),
	}
}

func (c *Connector) ID() string { return ID }

func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{
		ID:              ID,
		Name:            "NASA",
		Description:     "NASA POWER weather and solar data for any place, EONET natural events, and the GISTEMP global temperature record.",
		DocsURL:         "https://power.larc.nasa.gov/docs/services/api/",
		Semantics:       connectors.SemanticsGauge,
		CuriosityPrompt: "How much warmer is your town than when you were born?",
		Timeout:         60 * time.Second,
	}
}

func (c *Connector) ValidateConfig(connectors.ConnectorConfig) error { return nil }

func (c *Connector) HealthCheck(ctx context.Context) (connectors.Health, error) {
	if _, err := c.gistempRows(ctx, "GLB"); err != nil {
		return connectors.Health{Status: "error"}, err
	}
	return connectors.Health{Status: "ok", Message: "NASA services are reachable"}, nil
}

func (c *Connector) DiscoverParameters(context.Context) []connectors.Parameter {
	return []connectors.Parameter{
		{Name: "dataset", Type: "enum", Options: []string{DatasetPOWER, DatasetEONET, DatasetGISTEMP}, Default: DatasetPOWER},
		{Name: "lat", Description: "POWER latitude", Type: "number", Default: defaultLat, SupportsVariable: true},
		{Name: "lon", Description: "POWER longitude", Type: "number", Default: defaultLon, SupportsVariable: true},
		{Name: "parameters", Description: "POWER parameters, comma-separated (e.g. T2M, PRECTOTCORR)", Type: "string", Default: defaultParameter},
		{Name: "categories", Description: "EONET category ids, comma-separated (empty = all)", Type: "string"},
		{Name: "status", Description: "EONET event status", Type: "enum", Options: []string{"all", "open", "closed"}, Default: "all"},
		{Name: "region", Description: "GISTEMP region", Type: "enum", Options: []string{"GLB", "NH", "SH"}, Default: "GLB"},
		{Name: "resolution", Description: "GISTEMP resolution", Type: "enum", Options: []string{"monthly", "annual"}, Default: "monthly"},
	}
}

func (c *Connector) DiscoverSeries(context.Context, connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	return nil, fmt.Errorf("pick a NASA dataset in the query editor")
}

func (c *Connector) RecommendPanels([]*data.Frame) []connectors.PanelHint {
	return []connectors.PanelHint{
		{PanelID: "timeseries", Reason: "POWER and GISTEMP are time series"},
		{PanelID: "geomap", Reason: "EONET events have latitude and longitude"},
	}
}

func (c *Connector) get(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "open-observatory-grafana-datasource")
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
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, apiMessage(body))
	}
	return body, nil
}

// apiMessage extracts POWER's validation messages ({"detail":[{"msg":...}]}
// or {"messages":[...]}) or falls back to the start of the body.
func apiMessage(body []byte) string {
	var e struct {
		Detail []struct {
			Loc []any  `json:"loc"`
			Msg string `json:"msg"`
		} `json:"detail"`
		Messages []string `json:"messages"`
	}
	if json.Unmarshal(body, &e) == nil {
		var parts []string
		for _, d := range e.Detail {
			field := ""
			if len(d.Loc) > 0 {
				field = fmt.Sprint(d.Loc[len(d.Loc)-1]) + ": "
			}
			parts = append(parts, field+d.Msg)
		}
		parts = append(parts, e.Messages...)
		if len(parts) > 0 {
			return strings.Join(parts, "; ")
		}
	}
	s := strings.TrimSpace(string(body))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// Query dispatches to the chosen dataset.
func (c *Connector) Query(ctx context.Context, p connectors.QueryParams, _ connectors.ConnectorConfig) ([]*data.Frame, error) {
	switch ds := p.Params["dataset"]; ds {
	case "", DatasetPOWER:
		return c.queryPOWER(ctx, p)
	case DatasetEONET:
		return c.queryEONET(ctx, p)
	case DatasetGISTEMP:
		return c.queryGISTEMP(ctx, p)
	default:
		return nil, fmt.Errorf("unknown NASA dataset %q (use power, eonet or gistemp)", ds)
	}
}

// --- POWER ---

type powerResponse struct {
	Properties struct {
		Parameter map[string]map[string]float64 `json:"parameter"`
	} `json:"properties"`
	Parameters map[string]struct {
		Units    string `json:"units"`
		LongName string `json:"longname"`
	} `json:"parameters"`
	Messages []string `json:"messages"`
}

func (c *Connector) queryPOWER(ctx context.Context, p connectors.QueryParams) ([]*data.Frame, error) {
	lat, err := coord(p.Params["lat"], defaultLat, 90, "latitude")
	if err != nil {
		return nil, err
	}
	lon, err := coord(p.Params["lon"], defaultLon, 180, "longitude")
	if err != nil {
		return nil, err
	}
	params := splitList(p.Params["parameters"])
	if len(params) == 0 {
		params = []string{defaultParameter}
	}
	if len(params) > maxParameters {
		return nil, fmt.Errorf("at most %d POWER parameters per query, got %d", maxParameters, len(params))
	}
	for i := range params {
		params[i] = strings.ToUpper(params[i])
	}

	now := c.now().UTC()
	from, to := p.TimeRange.From.UTC(), p.TimeRange.To.UTC()
	if to.IsZero() || to.After(now) {
		to = now
	}
	if from.IsZero() {
		from = to.AddDate(0, -1, 0)
	}
	if first := time.Date(powerStartYr, 1, 1, 0, 0, 0, 0, time.UTC); from.Before(first) {
		from = first
	}
	if !from.Before(to) {
		return nil, fmt.Errorf("POWER data starts in %d; choose a later time range", powerStartYr)
	}

	monthly := to.Sub(from) > dailyLimit
	q := url.Values{
		"parameters": {strings.Join(params, ",")},
		"community":  {"RE"},
		"latitude":   {lat},
		"longitude":  {lon},
		"format":     {"JSON"},
	}
	path := "/temporal/daily/point"
	if monthly {
		path = "/temporal/monthly/point"
		// Monthly data is published for complete years only.
		end := to.Year()
		if end >= now.Year() {
			end = now.Year() - 1
		}
		if end < from.Year() {
			end = from.Year()
		}
		q.Set("start", strconv.Itoa(from.Year()))
		q.Set("end", strconv.Itoa(end))
	} else {
		q.Set("start", from.Format("20060102"))
		q.Set("end", to.Format("20060102"))
	}
	body, err := c.get(ctx, c.ep.POWER+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	var resp powerResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decode POWER response: %w", err)
	}

	var out []*data.Frame
	for _, name := range params {
		series, ok := resp.Properties.Parameter[name]
		if !ok {
			return nil, fmt.Errorf("POWER returned no %s; check the parameter name (e.g. T2M, PRECTOTCORR, ALLSKY_SFC_SW_DWN)", name)
		}
		keys := make([]string, 0, len(series))
		for k := range series {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		info := resp.Parameters[name]
		b := frames.New(firstNonEmpty(info.LongName, name), map[string]string{"parameter": name, "lat": lat, "lon": lon})
		n := 0
		for _, k := range keys {
			t, ok := powerDate(k)
			if !ok || t.Before(time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, time.UTC)) || t.After(to) {
				continue
			}
			v := series[k]
			if v == powerFill {
				continue // not yet processed (recent days) or unavailable
			}
			b.Append(t, v)
			n++
		}
		if n == 0 {
			continue
		}
		freq := "daily"
		if monthly {
			freq = "monthly"
		}
		out = append(out, b.Done(frames.FrameMeta{
			Semantics:   connectors.SemanticsGauge,
			Unit:        info.Units,
			Source:      "NASA POWER",
			ConnectorID: ID,
			Parameter:   "parameter=" + name,
			Frequency:   freq,
		}))
	}
	if len(out) == 0 {
		return []*data.Frame{notice("No POWER values in this range yet; the newest days take about a week to process. Widen the range (e.g. Last 30 days).")}, nil
	}
	return out, nil
}

// powerDate reads YYYYMMDD (daily) and YYYYMM (monthly) keys; month 13 is
// POWER's annual average and is skipped.
func powerDate(k string) (time.Time, bool) {
	switch len(k) {
	case 8:
		t, err := time.Parse("20060102", k)
		return t, err == nil
	case 6:
		if k[4:] == "13" {
			return time.Time{}, false
		}
		t, err := time.Parse("200601", k)
		return t, err == nil
	}
	return time.Time{}, false
}

func coord(s, def string, limit float64, name string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		s = def
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < -limit || v > limit {
		return "", fmt.Errorf("%s %q must be a number between -%g and %g", name, s, limit, limit)
	}
	return strconv.FormatFloat(v, 'f', -1, 64), nil
}

// --- EONET ---

type eonetEvent struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Link       string `json:"link"`
	Closed     string `json:"closed"`
	Categories []struct {
		Title string `json:"title"`
	} `json:"categories"`
	Sources []struct {
		URL string `json:"url"`
	} `json:"sources"`
	Geometry []struct {
		MagnitudeValue *float64        `json:"magnitudeValue"`
		MagnitudeUnit  string          `json:"magnitudeUnit"`
		Date           string          `json:"date"`
		Type           string          `json:"type"`
		Coordinates    json.RawMessage `json:"coordinates"`
	} `json:"geometry"`
}

func (c *Connector) queryEONET(ctx context.Context, p connectors.QueryParams) ([]*data.Frame, error) {
	q := url.Values{"limit": {strconv.Itoa(eonetLimit)}}
	status := strings.TrimSpace(p.Params["status"])
	if status == "" {
		status = "all"
	}
	q.Set("status", status)
	if !p.TimeRange.From.IsZero() {
		q.Set("start", p.TimeRange.From.UTC().Format("2006-01-02"))
	}
	if !p.TimeRange.To.IsZero() {
		q.Set("end", p.TimeRange.To.UTC().Format("2006-01-02"))
	}
	if cats := splitList(p.Params["categories"]); len(cats) > 0 {
		q.Set("category", strings.Join(cats, ","))
	}
	body, err := c.get(ctx, c.ep.EONET+"/events?"+q.Encode())
	if err != nil {
		return nil, err
	}
	var resp struct {
		Events []eonetEvent `json:"events"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decode EONET response: %w", err)
	}

	var (
		times             []time.Time
		titles, cats      []string
		lats, lons        []*float64
		mags              []*float64
		units, links, ids []string
		closed            []bool
	)
	for _, e := range resp.Events {
		if len(e.Geometry) == 0 {
			continue
		}
		g := e.Geometry[len(e.Geometry)-1] // the latest observation
		t, err := time.Parse(time.RFC3339, g.Date)
		if err != nil {
			continue
		}
		lat, lon, ok := center(g.Type, g.Coordinates)
		var latp, lonp *float64
		if ok {
			latp, lonp = &lat, &lon
		}
		catNames := make([]string, len(e.Categories))
		for i, ct := range e.Categories {
			catNames[i] = ct.Title
		}
		link := e.Link
		if len(e.Sources) > 0 && e.Sources[0].URL != "" {
			link = e.Sources[0].URL
		}
		times = append(times, t)
		titles = append(titles, e.Title)
		cats = append(cats, strings.Join(catNames, ", "))
		lats = append(lats, latp)
		lons = append(lons, lonp)
		mags = append(mags, g.MagnitudeValue)
		units = append(units, g.MagnitudeUnit)
		links = append(links, link)
		ids = append(ids, e.ID)
		closed = append(closed, e.Closed != "")
	}
	if len(times) == 0 {
		return []*data.Frame{notice("No EONET events in this range for these categories. Widen the range (e.g. Last 30 days).")}, nil
	}
	f := data.NewFrame("NASA EONET events",
		data.NewField("time", nil, times),
		data.NewField("title", nil, titles),
		data.NewField("category", nil, cats),
		data.NewField("latitude", nil, lats),
		data.NewField("longitude", nil, lons),
		data.NewField("magnitude", nil, mags),
		data.NewField("magnitudeUnit", nil, units),
		data.NewField("closed", nil, closed),
		data.NewField("id", nil, ids),
		data.NewField("source", nil, links),
	)
	f.SetMeta(&data.FrameMeta{PreferredVisualization: data.VisTypeTable})
	if len(resp.Events) >= eonetLimit {
		f.Meta.Notices = []data.Notice{{Severity: data.NoticeSeverityInfo, Text: fmt.Sprintf("Showing the first %d events; narrow the range or categories to see the rest.", eonetLimit)}}
	}
	return []*data.Frame{f}, nil
}

// center returns a Point's position or a Polygon's first-ring average.
func center(kind string, raw json.RawMessage) (lat, lon float64, ok bool) {
	switch kind {
	case "Point":
		var pt []float64
		if json.Unmarshal(raw, &pt) == nil && len(pt) >= 2 {
			return pt[1], pt[0], true
		}
	case "Polygon":
		var rings [][][]float64
		if json.Unmarshal(raw, &rings) == nil && len(rings) > 0 && len(rings[0]) > 0 {
			for _, pt := range rings[0] {
				lon += pt[0]
				lat += pt[1]
			}
			n := float64(len(rings[0]))
			return lat / n, lon / n, true
		}
	}
	return 0, 0, false
}

// --- GISTEMP ---

var gistempRegions = map[string]string{
	"GLB": "Global",
	"NH":  "Northern Hemisphere",
	"SH":  "Southern Hemisphere",
}

func (c *Connector) gistempRows(ctx context.Context, region string) ([][]string, error) {
	return c.csvs.Get(region, func() ([][]string, error) {
		body, err := c.get(ctx, c.ep.GISTEMP+"/"+region+".Ts+dSST.csv")
		if err != nil {
			return nil, err
		}
		// The first line is a title ("Land-Ocean: Global Means").
		if i := strings.IndexByte(string(body), '\n'); i >= 0 {
			body = body[i+1:]
		}
		r := csv.NewReader(strings.NewReader(string(body)))
		r.FieldsPerRecord = -1
		rows, err := r.ReadAll()
		if err != nil {
			return nil, fmt.Errorf("parse GISTEMP CSV: %w", err)
		}
		return rows, nil
	})
}

func (c *Connector) queryGISTEMP(ctx context.Context, p connectors.QueryParams) ([]*data.Frame, error) {
	region := strings.ToUpper(strings.TrimSpace(p.Params["region"]))
	if region == "" {
		region = "GLB"
	}
	name, ok := gistempRegions[region]
	if !ok {
		return nil, fmt.Errorf("unknown GISTEMP region %q (use GLB, NH or SH)", region)
	}
	annual := p.Params["resolution"] == "annual"
	rows, err := c.gistempRows(ctx, region)
	if err != nil {
		return nil, err
	}
	if len(rows) < 2 || len(rows[0]) < 14 || rows[0][0] != "Year" {
		return nil, fmt.Errorf("unexpected GISTEMP layout")
	}
	b := frames.New(name+" temperature anomaly", map[string]string{"region": region})
	n := 0
	for _, row := range rows[1:] {
		if len(row) < 14 {
			continue
		}
		y, err := strconv.Atoi(row[0])
		if err != nil {
			continue
		}
		cells := row[1:13]
		if annual {
			cells = row[13:14] // J-D, the calendar-year mean
		}
		for m, cell := range cells {
			v, err := strconv.ParseFloat(strings.TrimSpace(cell), 64)
			if err != nil {
				continue // "***": not yet available
			}
			t := time.Date(y, time.Month(m+1), 1, 0, 0, 0, 0, time.UTC)
			if (!p.TimeRange.From.IsZero() && t.Before(time.Date(p.TimeRange.From.Year(), p.TimeRange.From.Month(), 1, 0, 0, 0, 0, time.UTC))) ||
				(!p.TimeRange.To.IsZero() && t.After(p.TimeRange.To)) {
				continue
			}
			b.Append(t, v)
			n++
		}
	}
	if n == 0 {
		return []*data.Frame{notice("No GISTEMP values in this range; the record is monthly from 1880. Widen the range (e.g. Last 50 years).")}, nil
	}
	freq := "monthly"
	if annual {
		freq = "annual"
	}
	return []*data.Frame{b.Done(frames.FrameMeta{
		Semantics:   connectors.SemanticsGauge,
		Unit:        "°C vs 1951–1980",
		Source:      "NASA GISS Surface Temperature Analysis v4",
		ConnectorID: ID,
		Parameter:   "region=" + region,
		Frequency:   freq,
	})}, nil
}

// --- helpers ---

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
