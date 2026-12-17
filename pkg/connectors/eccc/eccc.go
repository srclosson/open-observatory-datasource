// Package eccc implements a connector for Environment and Climate Change
// Canada's MSC GeoMet OGC API (api.weather.gc.ca): real-time surface weather
// observations (SWOB) and public weather alerts. The data is published under
// the Open Government Licence – Canada and needs no key.
package eccc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/nws"
	"github.com/srclosson/open-observatory-datasource/pkg/frames"
	"github.com/srclosson/open-observatory-datasource/pkg/memo"
)

// ID is the registry id of the ECCC connector.
const ID = "eccc"

// DefaultBaseURL is the public MSC GeoMet OGC API.
const DefaultBaseURL = "https://api.weather.gc.ca"

const (
	DatasetObservations = "observations"
	DatasetAlerts       = "alerts"

	defaultStation   = "6106001" // Ottawa Macdonald-Cartier International Airport
	defaultVariables = "temperature"
	// swob-realtime keeps about 30 days of observations.
	retention = 30 * 24 * time.Hour
	pageSize  = 10000
	// Automatic stations report every minute (~44,000 records a month).
	maxRecords  = 50000
	maxStations = 50
	userAgent   = "open-observatory-grafana-datasource"
)

// variable maps a shared variable key (see nws.Variables) to the SWOB
// elements that carry it, in order of preference: stations report different
// averaging periods.
type variable struct {
	nws.Variable
	elements []string
}

var variables = func() []variable {
	elements := map[string][]string{
		"temperature":    {"air_temp"},
		"dewpoint":       {"dwpt_temp"},
		"humidity":       {"rel_hum"},
		"wind_speed":     {"avg_wnd_spd_10m_pst2mts", "avg_wnd_spd_10m_pst10mts", "avg_wnd_spd_10m_pst1hr", "avg_wnd_spd_10m_pst1mt"},
		"wind_gust":      {"max_wnd_gst_spd_10m_pst10mts", "max_wnd_spd_10m_pst10mts", "max_wnd_spd_10m_pst1hr", "max_wnd_spd_10m_pst1mt"},
		"wind_direction": {"avg_wnd_dir_10m_pst2mts", "avg_wnd_dir_10m_pst10mts", "avg_wnd_dir_10m_pst1hr", "avg_wnd_dir_10m_pst1mt"},
		"pressure":       {"stn_pres"},
		"mslp":           {"mslp"},
		"visibility":     {"vis"},
		"precipitation":  {"pcpn_amt_pst1hr"},
	}
	var out []variable
	for _, v := range nws.Variables {
		if el, ok := elements[v.Key]; ok {
			out = append(out, variable{v, el})
		}
	}
	return out
}()

// Station is one SWOB station.
type Station struct {
	ID, Name, ICAO, Province string
	Lat, Lon                 float64
}

// Connector implements connectors.Connector for ECCC.
type Connector struct {
	base     string
	client   *http.Client
	now      func() time.Time
	stations *memo.Cache[string, []Station]
}

// New creates a connector for the public MSC GeoMet API.
func New() *Connector { return NewWithBaseURL(DefaultBaseURL) }

// NewWithBaseURL creates a connector against another base URL (tests).
func NewWithBaseURL(base string) *Connector {
	return &Connector{
		base:     strings.TrimRight(base, "/"),
		client:   &http.Client{Timeout: 60 * time.Second},
		now:      time.Now,
		stations: memo.New[string, []Station](24 * time.Hour),
	}
}

func (c *Connector) ID() string { return ID }

func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{
		ID:              ID,
		Name:            "Environment Canada weather",
		Description:     "Real-time observations from ~900 Canadian weather stations and Environment Canada's public weather alerts.",
		DocsURL:         "https://eccc-msc.github.io/open-data/msc-geomet/ogc_api_en/",
		Semantics:       connectors.SemanticsGauge,
		Frequency:       "hourly",
		CuriosityPrompt: "How fast did the temperature drop when the cold front came through?",
		CacheTTL:        5 * time.Minute,
		Timeout:         60 * time.Second,
	}
}

func (c *Connector) ValidateConfig(connectors.ConnectorConfig) error { return nil }

func (c *Connector) HealthCheck(ctx context.Context) (connectors.Health, error) {
	if _, err := c.get(ctx, c.base+"/collections/swob-realtime?f=json"); err != nil {
		return connectors.Health{Status: "error"}, err
	}
	return connectors.Health{Status: "ok", Message: "api.weather.gc.ca is reachable"}, nil
}

func (c *Connector) DiscoverParameters(context.Context) []connectors.Parameter {
	keys := make([]string, len(variables))
	for i, v := range variables {
		keys[i] = v.Key
	}
	return []connectors.Parameter{
		{Name: "dataset", Type: "enum", Options: []string{DatasetObservations, DatasetCurrent, DatasetAlerts}, Default: DatasetObservations},
		{Name: "stations", Description: "Current conditions: station ids, comma-separated", Type: "string", SupportsVariable: true},
		{Name: "station", Description: "Station MSC id or ICAO code (e.g. 6106001, CYOW); empty = nearest to lat/lon", Type: "string", Default: defaultStation, SupportsVariable: true},
		{Name: "lat", Description: "Latitude (nearest station, or alerts at a point)", Type: "number", SupportsVariable: true},
		{Name: "lon", Description: "Longitude", Type: "number", SupportsVariable: true},
		{Name: "variables", Description: "Comma-separated: " + strings.Join(keys, ", "), Type: "string", Default: defaultVariables},
		{Name: "province", Description: "Alerts: province or territory code (e.g. ON); empty = all", Type: "string", SupportsVariable: true},
		{Name: "lang", Description: "Alert language", Type: "enum", Options: []string{"en", "fr"}, Default: "en"},
	}
}

func (c *Connector) DiscoverSeries(context.Context, connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	return nil, fmt.Errorf("pick a station and variables in the query editor")
}

func (c *Connector) RecommendPanels([]*data.Frame) []connectors.PanelHint {
	return []connectors.PanelHint{
		{PanelID: "timeseries", Reason: "observations are time series"},
		{PanelID: "geomap", Reason: "alerts have the center of their region"},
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
		return nil, fmt.Errorf("unknown ECCC dataset %q (use observations, current or alerts)", ds)
	}
}

func (c *Connector) get(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		var e struct {
			Description string `json:"description"`
		}
		msg := strings.TrimSpace(string(body))
		if json.Unmarshal(body, &e) == nil && e.Description != "" {
			msg = e.Description
		}
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		return nil, fmt.Errorf("ECCC HTTP %d: %s", resp.StatusCode, msg)
	}
	return body, nil
}

// --- stations ---

// Stations returns every SWOB station, cached for a day.
func (c *Connector) Stations(ctx context.Context) ([]Station, error) {
	return c.stations.Get("", func() ([]Station, error) {
		body, err := c.get(ctx, c.base+"/collections/swob-stations/items?f=json&limit=5000")
		if err != nil {
			return nil, err
		}
		var resp struct {
			Features []struct {
				Geometry struct {
					Coordinates []float64 `json:"coordinates"`
				} `json:"geometry"`
				Properties struct {
					MSCID    string `json:"msc_id"`
					Name     string `json:"name"`
					IATA     string `json:"iata_id"`
					Province string `json:"province_territory"`
				} `json:"properties"`
			} `json:"features"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("decode ECCC stations: %w", err)
		}
		seen := map[string]bool{}
		out := make([]Station, 0, len(resp.Features))
		for _, f := range resp.Features {
			pr := f.Properties
			if pr.MSCID == "" || seen[pr.MSCID] || len(f.Geometry.Coordinates) < 2 {
				continue
			}
			seen[pr.MSCID] = true
			out = append(out, Station{
				ID: pr.MSCID, Name: pr.Name, ICAO: strings.ToUpper(pr.IATA), Province: pr.Province,
				Lat: f.Geometry.Coordinates[1], Lon: f.Geometry.Coordinates[0],
			})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out, nil
	})
}

// SearchStations serves the editor's station picker: name, MSC id or ICAO
// code matches, best (prefix) matches first.
func (c *Connector) SearchStations(ctx context.Context, q string) ([]connectors.Option, error) {
	all, err := c.Stations(ctx)
	if err != nil {
		return nil, err
	}
	q = strings.ToLower(strings.TrimSpace(q))
	var prefix, other []connectors.Option
	for _, s := range all {
		name, icao := strings.ToLower(s.Name), strings.ToLower(s.ICAO)
		opt := connectors.Option{Value: s.ID, Label: s.Name, Description: strings.TrimSpace(strings.Join(nonEmpty(s.ICAO, s.Province, s.ID), " · "))}
		switch {
		case q == "" || strings.HasPrefix(name, q) || icao == q || s.ID == q:
			prefix = append(prefix, opt)
		case strings.Contains(name, q) || strings.Contains(icao, q):
			other = append(other, opt)
		}
	}
	out := append(prefix, other...)
	if len(out) > maxStations {
		out = out[:maxStations]
	}
	return out, nil
}

// station resolves the station param (MSC id or ICAO code) or the station
// nearest lat/lon.
func (c *Connector) station(ctx context.Context, params map[string]string) (Station, error) {
	s := strings.ToUpper(strings.TrimSpace(params["station"]))
	lat, lon := strings.TrimSpace(params["lat"]), strings.TrimSpace(params["lon"])
	if s == "" && lat == "" && lon == "" {
		s = defaultStation
	}
	all, err := c.Stations(ctx)
	if s != "" {
		if err == nil {
			for _, st := range all {
				if st.ID == s || (st.ICAO != "" && (st.ICAO == s || st.ICAO == "C"+s)) {
					return st, nil
				}
			}
		}
		return Station{ID: s}, nil // not in the list (or it's unavailable): try it as an MSC id
	}
	la, err1 := strconv.ParseFloat(lat, 64)
	lo, err2 := strconv.ParseFloat(lon, 64)
	if err1 != nil || err2 != nil || la < -90 || la > 90 || lo < -180 || lo > 180 {
		return Station{}, fmt.Errorf("latitude %q and longitude %q must be decimal degrees", lat, lon)
	}
	if err != nil {
		return Station{}, err
	}
	best, bestD := Station{}, math.Inf(1)
	for _, st := range all {
		if d := distance(la, lo, st.Lat, st.Lon); d < bestD {
			best, bestD = st, d
		}
	}
	if best.ID == "" {
		return Station{}, fmt.Errorf("no ECCC stations found")
	}
	return best, nil
}

// distance is the great-circle distance in km.
func distance(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371
	rad := math.Pi / 180
	dLat, dLon := (lat2-lat1)*rad, (lon2-lon1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * r * math.Asin(math.Sqrt(a))
}

// --- observations ---

func (c *Connector) queryObservations(ctx context.Context, p connectors.QueryParams) ([]*data.Frame, error) {
	vars, err := pickVariables(p.Params["variables"])
	if err != nil {
		return nil, err
	}
	st, err := c.station(ctx, p.Params)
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
		return []*data.Frame{notice("Environment Canada keeps only the last 30 days of real-time observations; choose a more recent time range.")}, nil
	}

	props := []string{"obs_date_tm", "stn_nam-value"}
	for _, v := range vars {
		for _, el := range v.elements {
			props = append(props, el, el+"-uom")
		}
	}
	q := url.Values{
		"f":            {"json"},
		"msc_id-value": {st.ID},
		"datetime":     {from.Format(time.RFC3339) + "/" + to.Format(time.RFC3339)},
		"sortby":       {"obs_date_tm"},
		"properties":   {strings.Join(props, ",")},
		"skipGeometry": {"true"},
		"limit":        {strconv.Itoa(pageSize)},
	}
	records, capped, err := c.fetchObservations(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return []*data.Frame{notice(fmt.Sprintf("No observations from station %s in this range. Pick a station from the list or widen the range.", st.ID))}, nil
	}

	type point struct {
		t time.Time
		r map[string]json.RawMessage
	}
	pts := make([]point, 0, len(records))
	name := st.Name
	for _, r := range records {
		var ts string
		if json.Unmarshal(r["obs_date_tm"], &ts) != nil {
			continue
		}
		t, err := time.Parse(time.RFC3339, ts)
		if err != nil {
			continue
		}
		if name == "" {
			_ = json.Unmarshal(r["stn_nam-value"], &name)
		}
		pts = append(pts, point{t.UTC(), r})
	}
	sort.SliceStable(pts, func(i, j int) bool { return pts[i].t.Before(pts[j].t) })

	labels := map[string]string{"station": st.ID}
	if name != "" {
		labels["station_name"] = name
	}
	step := p.Interval.Duration // thin minute data to one point per Grafana interval
	var out []*data.Frame
	for _, v := range vars {
		lb := make(map[string]string, len(labels)+1)
		for k, val := range labels {
			lb[k] = val
		}
		lb["variable"] = v.Key
		b := frames.New(v.Label, lb)
		n := 0
		var last time.Time
		for _, pt := range pts {
			val, ok := value(pt.r, v)
			if !ok {
				continue
			}
			if step > 0 && n > 0 && pt.t.Sub(last) < step {
				continue
			}
			b.Append(pt.t, val)
			last = pt.t
			n++
		}
		if n == 0 {
			continue
		}
		out = append(out, b.Done(frames.FrameMeta{
			Semantics:   connectors.SemanticsGauge,
			Unit:        v.Unit,
			Source:      "Environment and Climate Change Canada",
			ConnectorID: ID,
			Parameter:   "station=" + st.ID,
			Frequency:   "hourly",
		}))
	}
	if len(out) == 0 {
		return []*data.Frame{notice(fmt.Sprintf("Station %s reported none of the chosen variables in this range.", st.ID))}, nil
	}
	if truncated {
		out[0].Meta.Notices = append(out[0].Meta.Notices, data.Notice{Severity: data.NoticeSeverityInfo,
			Text: "Environment Canada keeps only the last 30 days of real-time observations; older times are empty."})
	}
	if capped {
		out[0].Meta.Notices = append(out[0].Meta.Notices, data.Notice{Severity: data.NoticeSeverityInfo,
			Text: fmt.Sprintf("This station reports every minute; showing the first %d records. Narrow the time range to see the rest.", maxRecords)})
	}
	return out, nil
}

type obsPage struct {
	NumberMatched int `json:"numberMatched"`
	Features      []struct {
		Properties map[string]json.RawMessage `json:"properties"`
	} `json:"features"`
}

func (c *Connector) obsPage(ctx context.Context, q url.Values, offset int) (obsPage, error) {
	pq := url.Values{}
	for k, v := range q {
		pq[k] = v
	}
	pq.Set("offset", strconv.Itoa(offset))
	var page obsPage
	body, err := c.get(ctx, c.base+"/collections/swob-realtime/items?"+pq.Encode())
	if err != nil {
		return page, err
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return page, fmt.Errorf("decode ECCC observations: %w", err)
	}
	return page, nil
}

// fetchObservations reads every page of a SWOB query, up to maxRecords.
// The first page's numberMatched sizes the rest, which load in parallel;
// later pages don't report it reliably, so a short page also ends the read.
func (c *Connector) fetchObservations(ctx context.Context, q url.Values) ([]map[string]json.RawMessage, bool, error) {
	first, err := c.obsPage(ctx, q, 0)
	if err != nil {
		return nil, false, err
	}
	pages := []obsPage{first}
	capped := false
	if len(first.Features) == pageSize {
		total := first.NumberMatched
		if total > maxRecords {
			total, capped = maxRecords, true
		}
		n := (total + pageSize - 1) / pageSize
		rest := make([]obsPage, max(n-1, 0))
		errs := make([]error, len(rest))
		var wg sync.WaitGroup
		for i := range rest {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				rest[i], errs[i] = c.obsPage(ctx, q, (i+1)*pageSize)
			}(i)
		}
		wg.Wait()
		for i := range rest {
			if errs[i] != nil {
				return nil, false, errs[i]
			}
			pages = append(pages, rest[i])
			if len(rest[i].Features) < pageSize {
				break
			}
		}
	}
	var records []map[string]json.RawMessage
	for _, p := range pages {
		for _, f := range p.Features {
			records = append(records, f.Properties)
		}
	}
	return records, capped, nil
}

// value returns the first element of v the record carries, in v's unit.
func value(r map[string]json.RawMessage, v variable) (float64, bool) {
	for _, el := range v.elements {
		raw, ok := r[el]
		if !ok {
			continue
		}
		var f *float64
		if json.Unmarshal(raw, &f) != nil || f == nil {
			continue
		}
		var uom string
		_ = json.Unmarshal(r[el+"-uom"], &uom)
		if out, ok := convert(*f, uom, v.Unit); ok {
			return out, true
		}
	}
	return 0, false
}

func convert(v float64, uom, unit string) (float64, bool) {
	switch {
	case uom == unit || uom == "":
		return v, true
	case unit == "km/h" && uom == "m/s":
		return v * 3.6, true
	case unit == "km/h" && uom == "knots":
		return v * 1.852, true
	case unit == "hPa" && uom == "kPa":
		return v * 10, true
	case unit == "km" && uom == "m":
		return v / 1000, true
	case unit == "°" && uom == "deg":
		return v, true
	}
	return 0, false
}

func pickVariables(s string) ([]variable, error) {
	keys := splitList(s)
	if len(keys) == 0 {
		keys = []string{defaultVariables}
	}
	var out []variable
	for _, k := range keys {
		found := false
		for _, v := range variables {
			if v.Key == strings.ToLower(k) {
				out = append(out, v)
				found = true
				break
			}
		}
		if !found && sharedOnly(k) {
			continue // an NWS variable ECCC doesn't publish (e.g. wind_chill): no series
		}
		if !found {
			names := make([]string, len(variables))
			for i, v := range variables {
				names[i] = v.Key
			}
			return nil, fmt.Errorf("unknown variable %q (use %s)", k, strings.Join(names, ", "))
		}
	}
	return out, nil
}

// sharedOnly reports a shared variable key (nws.Variables) that SWOB lacks,
// so one query can serve both networks.
func sharedOnly(k string) bool {
	for _, v := range nws.Variables {
		if v.Key == strings.ToLower(k) {
			return true
		}
	}
	return false
}

// --- alerts ---

// TypeRank orders alert types for color mapping (warning = 3).
var TypeRank = map[string]int64{"warning": 3, "watch": 2, "advisory": 1, "statement": 0}

func (c *Connector) queryAlerts(ctx context.Context, p connectors.QueryParams) ([]*data.Frame, error) {
	lang := p.Params["lang"]
	if lang != "fr" {
		lang = "en"
	}
	q := url.Values{"f": {"json"}, "lang": {lang}, "limit": {"2000"}}
	if prov := strings.ToUpper(strings.TrimSpace(p.Params["province"])); !isAll(prov) {
		if !provinces[prov] {
			return nil, fmt.Errorf("unknown province %q (use a two-letter code such as ON, QC or BC, or all)", p.Params["province"])
		}
		q.Set("province", prov)
	}
	if lat, lon := strings.TrimSpace(p.Params["lat"]), strings.TrimSpace(p.Params["lon"]); lat != "" || lon != "" {
		la, err1 := strconv.ParseFloat(lat, 64)
		lo, err2 := strconv.ParseFloat(lon, 64)
		if err1 != nil || err2 != nil || la < -90 || la > 90 || lo < -180 || lo > 180 {
			return nil, fmt.Errorf("latitude %q and longitude %q must be decimal degrees", lat, lon)
		}
		// A tiny box: the API returns the regions that intersect it.
		const d = 0.01
		q.Set("bbox", fmt.Sprintf("%.4f,%.4f,%.4f,%.4f", lo-d, la-d, lo+d, la+d))
	}
	body, err := c.get(ctx, c.base+"/collections/weather-alerts/items?"+q.Encode())
	if err != nil {
		return nil, err
	}
	var resp struct {
		Features []struct {
			Geometry   json.RawMessage `json:"geometry"`
			Properties map[string]any  `json:"properties"`
		} `json:"features"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decode ECCC alerts: %w", err)
	}
	if len(resp.Features) == 0 {
		return []*data.Frame{notice("No Environment Canada alerts in effect for this area.")}, nil
	}

	str := func(m map[string]any, k string) string {
		s, _ := m[k].(string)
		return s
	}
	loc := func(m map[string]any, k string) string { return str(m, k+"_"+lang) }

	type row struct {
		t                                    time.Time
		validity, expires, ends              *time.Time
		alert, short, typ, code, colour      string
		confidence, impact, area, prov, stat string
		text, id                             string
		rank                                 int64
		lat, lon                             *float64
	}
	rows := make([]row, 0, len(resp.Features))
	for _, f := range resp.Features {
		pr := f.Properties
		t := parseTime(str(pr, "publication_datetime"))
		if t == nil {
			continue
		}
		r := row{
			t: *t, validity: parseTime(str(pr, "validity_datetime")), expires: parseTime(str(pr, "expiration_datetime")),
			ends:  parseTime(str(pr, "event_end_datetime")),
			alert: loc(pr, "alert_name"), short: loc(pr, "alert_short_name"), typ: str(pr, "alert_type"), code: str(pr, "alert_code"),
			colour: loc(pr, "risk_colour"), confidence: loc(pr, "confidence"), impact: loc(pr, "impact"),
			area: loc(pr, "feature_name"), prov: str(pr, "province"), stat: loc(pr, "status"),
			text: loc(pr, "alert_text"), id: str(pr, "feature_id"), rank: TypeRank[str(pr, "alert_type")],
		}
		if la, lo, ok := nws.Centroid(f.Geometry); ok {
			r.lat, r.lon = &la, &lo
		}
		rows = append(rows, r)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].rank > rows[j].rank })

	n := len(rows)
	col := func(get func(row) string) []string {
		out := make([]string, n)
		for i, r := range rows {
			out[i] = get(r)
		}
		return out
	}
	tcol := func(get func(row) *time.Time) []*time.Time {
		out := make([]*time.Time, n)
		for i, r := range rows {
			out[i] = get(r)
		}
		return out
	}
	fcol := func(get func(row) *float64) []*float64 {
		out := make([]*float64, n)
		for i, r := range rows {
			out[i] = get(r)
		}
		return out
	}
	times, ranks := make([]time.Time, n), make([]int64, n)
	for i, r := range rows {
		times[i], ranks[i] = r.t, r.rank
	}
	f := data.NewFrame("Environment Canada alerts",
		data.NewField("time", nil, times),
		data.NewField("alert", nil, col(func(r row) string { return r.alert })),
		data.NewField("short_name", nil, col(func(r row) string { return r.short })),
		data.NewField("type", nil, col(func(r row) string { return r.typ })),
		data.NewField("type_rank", nil, ranks),
		data.NewField("risk_colour", nil, col(func(r row) string { return r.colour })),
		data.NewField("confidence", nil, col(func(r row) string { return r.confidence })),
		data.NewField("impact", nil, col(func(r row) string { return r.impact })),
		data.NewField("area", nil, col(func(r row) string { return r.area })),
		data.NewField("province", nil, col(func(r row) string { return r.prov })),
		data.NewField("status", nil, col(func(r row) string { return r.stat })),
		data.NewField("valid_from", nil, tcol(func(r row) *time.Time { return r.validity })),
		data.NewField("expires", nil, tcol(func(r row) *time.Time { return r.expires })),
		data.NewField("event_end", nil, tcol(func(r row) *time.Time { return r.ends })),
		data.NewField("text", nil, col(func(r row) string { return r.text })),
		data.NewField("latitude", nil, fcol(func(r row) *float64 { return r.lat })),
		data.NewField("longitude", nil, fcol(func(r row) *float64 { return r.lon })),
		data.NewField("code", nil, col(func(r row) string { return r.code })),
		data.NewField("id", nil, col(func(r row) string { return r.id })),
	)
	f.SetMeta(&data.FrameMeta{PreferredVisualization: data.VisTypeTable})
	return []*data.Frame{f}, nil
}

// provinces are the codes the weather-alerts collection uses.
var provinces = map[string]bool{"AB": true, "BC": true, "MB": true, "NB": true, "NL": true, "NS": true, "NT": true,
	"NU": true, "ON": true, "PE": true, "QC": true, "SK": true, "YT": true}

// isAll reports a filter that means "everywhere": empty, "all" or "*"
// (dashboard variables can't carry an empty value reliably).
func isAll(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "" || s == "all" || s == "*"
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

func nonEmpty(ss ...string) []string {
	var out []string
	for _, s := range ss {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
