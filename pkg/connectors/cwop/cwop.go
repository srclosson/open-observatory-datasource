// Package cwop implements a connector for the Citizen Weather Observer
// Program: thousands of personal weather stations run by hobbyists, quality
// controlled and redistributed by NOAA's MADIS. It reads the public MADIS
// surface dump (no key) restricted to the APRSWXNET (CWOP) provider.
//
// MADIS returns at most ~3 hours per request and one station name per
// request, and slows down under parallel load (~9 s per request alone, ~30 s
// four at a time). So observations come in 3-hour chunks on a fixed UTC grid:
// finished chunks never change and are cached for a day, and only the newest
// is refetched. History is capped at 12 hours. Current conditions for a list
// of stations take one request per station; an area (lat/lon + radius, or
// bbox) is a single request.
package cwop

import (
	"bufio"
	"context"
	"encoding/xml"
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

// ID is the registry id of the CWOP connector.
const ID = "cwop"

// DefaultBaseURL is the public MADIS surface-data CGI.
const DefaultBaseURL = "https://madis-data.ncep.noaa.gov/madisPublic1/cgi-bin/madisXmlPublicDir"

const (
	DatasetObservations = nws.DatasetObservations
	DatasetCurrent      = nws.DatasetCurrent

	provider      = "APRSWXNET"
	chunk         = 3 * time.Hour // MADIS serves at most ~3 h per request
	maxRange      = 12 * time.Hour
	retention     = 7 * 24 * time.Hour
	chunkWorkers  = 2
	stationWorker = 6
	maxStations   = 30 // per stations list: one request each
	defaultRadius = 25.0
	maxRadius     = 1500.0
	userAgent     = "open-observatory-grafana-datasource"
)

// variable maps a shared key (nws.Variables) to its MADIS variable.
type variable struct {
	Key, madis string
	convert    func(float64) float64
}

var variables = []variable{
	{"temperature", "V-T", kelvin},
	{"dewpoint", "V-TD", kelvin},
	{"humidity", "V-RH", same},
	{"wind_speed", "V-FF", ms},
	{"wind_gust", "V-FFGUST", ms},
	{"wind_direction", "V-DD", same},
	// Altimeter setting: reduced to sea level, so it sits with MSLP.
	{"mslp", "V-ALTSE", func(pa float64) float64 { return pa / 100 }},
}

func kelvin(k float64) float64 { return k - 273.15 }
func ms(v float64) float64     { return v * 3.6 }
func same(v float64) float64   { return v }

// record is one MADIS observation of one variable.
type record struct {
	Var     string  `xml:"var,attr"`
	Station string  `xml:"shef_id,attr"`
	Lat     float64 `xml:"lat,attr"`
	Lon     float64 `xml:"lon,attr"`
	ObTime  string  `xml:"ObTime,attr"`
	Value   float64 `xml:"data_value,attr"`
	QCD     string  `xml:"QCD,attr"`
}

// Connector implements connectors.Connector for CWOP via MADIS.
type Connector struct {
	base   string
	client *http.Client
	now    func() time.Time
	pages  *memo.Cache[string, []record] // live queries
	done   *memo.Cache[string, []record] // finished observation chunks

	slots chan struct{} // MADIS requests in flight, across all queries

	mu       sync.Mutex
	pos      map[string][2]float64 // every station seen, for Locate
	inflight map[string]*call      // one download per URL at a time
}

type call struct {
	done chan struct{}
	recs []record
	err  error
}

// maxInFlight caps concurrent MADIS requests: the server slows down for
// everyone when asked in parallel, and a dashboard opens many panels at once.
const maxInFlight = 2

// New creates a connector for the public MADIS endpoint.
func New() *Connector { return NewWithBaseURL(DefaultBaseURL) }

// NewWithBaseURL creates a connector against another base URL (tests).
func NewWithBaseURL(base string) *Connector {
	return &Connector{
		base:     base,
		client:   &http.Client{Timeout: 90 * time.Second},
		now:      time.Now,
		pages:    memo.New[string, []record](5 * time.Minute),
		done:     memo.New[string, []record](24 * time.Hour),
		pos:      map[string][2]float64{},
		inflight: map[string]*call{},
		slots:    make(chan struct{}, maxInFlight),
	}
}

func (c *Connector) ID() string { return ID }

func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{
		ID:              ID,
		Name:            "CWOP personal weather stations",
		Description:     "Hobbyist weather stations of the Citizen Weather Observer Program, quality controlled by NOAA MADIS.",
		DocsURL:         "https://madis.ncep.noaa.gov/madis_cwop.shtml",
		Semantics:       connectors.SemanticsGauge,
		Frequency:       "5-15 minutes",
		CuriosityPrompt: "How much warmer is downtown than the backyards around it?",
		CacheTTL:        5 * time.Minute,
		Timeout:         90 * time.Second,
	}
}

func (c *Connector) ValidateConfig(connectors.ConnectorConfig) error { return nil }

func (c *Connector) HealthCheck(ctx context.Context) (connectors.Health, error) {
	if _, err := c.fetch(ctx, c.area(45, -76, 46, -75, "0", 59, 3)); err != nil {
		return connectors.Health{Status: "error"}, err
	}
	return connectors.Health{Status: "ok", Message: "MADIS public CWOP data is reachable"}, nil
}

func (c *Connector) DiscoverParameters(context.Context) []connectors.Parameter {
	keys := make([]string, len(variables))
	for i, v := range variables {
		keys[i] = v.Key
	}
	return []connectors.Parameter{
		{Name: "dataset", Type: "enum", Options: []string{DatasetObservations, DatasetCurrent}, Default: DatasetCurrent},
		{Name: "station", Description: "Observations: a MADIS CWOP id, e.g. AS437", Type: "string", SupportsVariable: true},
		{Name: "stations", Description: "Current: station ids, comma-separated (empty = every station near lat/lon)", Type: "string", SupportsVariable: true},
		{Name: "lat", Description: "Current: centre of the area", Type: "number", SupportsVariable: true},
		{Name: "lon", Type: "number", SupportsVariable: true},
		{Name: "radius_km", Description: "Current: area radius in km", Type: "number", Default: "25", SupportsVariable: true},
		{Name: "bbox", Description: "Current: south,west,north,east instead of a radius", Type: "string", SupportsVariable: true},
		{Name: "variables", Description: "Comma-separated: " + strings.Join(keys, ", "), Type: "string", Default: "temperature"},
	}
}

func (c *Connector) DiscoverSeries(context.Context, connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	return nil, fmt.Errorf("pick a station or an area in the query editor")
}

func (c *Connector) RecommendPanels([]*data.Frame) []connectors.PanelHint {
	return []connectors.PanelHint{
		{PanelID: "geomap", Reason: "current conditions carry station positions"},
		{PanelID: "timeseries", Reason: "observations are time series"},
	}
}

// AlertNetworks tells the weather router that CWOP has no alerts of its
// own: alerts at a CWOP station come from these networks.
func (c *Connector) AlertNetworks() []string { return []string{"nws", "eccc"} }

func (c *Connector) Query(ctx context.Context, p connectors.QueryParams, _ connectors.ConnectorConfig) ([]*data.Frame, error) {
	switch ds := p.Params["dataset"]; ds {
	case "", DatasetCurrent:
		return c.queryCurrent(ctx, p)
	case DatasetObservations:
		return c.queryObservations(ctx, p)
	default:
		return nil, fmt.Errorf("unknown CWOP dataset %q (use observations or current)", ds)
	}
}

// --- MADIS requests ---

// params builds a MADIS query. at is "0" (now) or YYYYMMDD_HHMM (UTC);
// back is minutes before it; recwin 3 = latest per station, 4 = all.
func (c *Connector) params(at string, back, recwin int) url.Values {
	return url.Values{
		"rdr": {""}, "time": {at}, "minbck": {strconv.Itoa(-back)}, "minfwd": {"0"},
		"recwin": {strconv.Itoa(recwin)}, "pvdrsel": {"1"}, "pvd": {provider},
		"varsel": {"2"}, "qcsel": {"2"}, "xml": {"1"}, "csvmiss": {"0"},
	}
}

func (c *Connector) area(s, w, n, e float64, at string, back, recwin int) string {
	q := c.params(at, back, recwin)
	q.Set("dfltrsel", "1")
	q.Set("stasel", "0")
	q.Set("stanam", "")
	for k, v := range map[string]float64{"latll": s, "lonll": w, "latur": n, "lonur": e} {
		q.Set(k, strconv.FormatFloat(v, 'f', 4, 64))
	}
	return c.base + "?" + q.Encode()
}

func (c *Connector) named(id, at string, back, recwin int) string {
	q := c.params(at, back, recwin)
	q.Set("dfltrsel", "0")
	q.Set("stasel", "1")
	q.Set("stanam", id)
	return c.base + "?" + q.Encode()
}

// fetch returns the good records of a MADIS query (cached briefly).
func (c *Connector) fetch(ctx context.Context, u string) ([]record, error) {
	return c.fetchIn(ctx, c.pages, u)
}

func (c *Connector) fetchIn(ctx context.Context, cache *memo.Cache[string, []record], u string) ([]record, error) {
	recs, err := cache.Get(u, func() ([]record, error) { return c.shared(ctx, u) })
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	for _, r := range recs {
		c.pos[r.Station] = [2]float64{r.Lat, r.Lon}
	}
	c.mu.Unlock()
	return recs, nil
}

// shared joins a download of the same URL already in flight, so panels
// opened together cost one MADIS request each, not one per panel.
func (c *Connector) shared(ctx context.Context, u string) ([]record, error) {
	c.mu.Lock()
	if cl, ok := c.inflight[u]; ok {
		c.mu.Unlock()
		select {
		case <-cl.done:
			return cl.recs, cl.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	cl := &call{done: make(chan struct{})}
	c.inflight[u] = cl
	c.mu.Unlock()

	cl.recs, cl.err = c.download(ctx, u)
	c.mu.Lock()
	delete(c.inflight, u)
	c.mu.Unlock()
	close(cl.done)
	return cl.recs, cl.err
}

func (c *Connector) download(ctx context.Context, u string) ([]record, error) {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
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
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return nil, fmt.Errorf("MADIS HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	// "No matching data" is an HTML page, not XML: no records.
	br := bufio.NewReader(resp.Body)
	head, _ := br.Peek(256)
	if !strings.Contains(string(head), "<?xml") {
		return nil, nil
	}
	return decode(br)
}

// decode streams <record> elements, dropping missing and QC-failed values.
func decode(r io.Reader) ([]record, error) {
	dec := xml.NewDecoder(io.LimitReader(r, 256<<20))
	var out []record
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("decode MADIS response: %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "record" {
			continue
		}
		var rec record
		if err := dec.DecodeElement(&rec, &se); err != nil {
			return nil, fmt.Errorf("decode MADIS record: %w", err)
		}
		if good(rec) {
			out = append(out, rec)
		}
	}
}

// good drops missing values and those MADIS QC failed (X), questioned (Q)
// or judged bad (B).
func good(r record) bool {
	if r.Value <= -9999 || r.Station == "" {
		return false
	}
	switch r.QCD {
	case "X", "Q", "B":
		return false
	}
	return true
}

func obTime(s string) (time.Time, bool) {
	t, err := time.ParseInLocation("2006-01-02T15:04", s, time.UTC)
	return t, err == nil
}

func stamp(t time.Time) string { return t.UTC().Format("20060102_1504") }

// --- current conditions ---

func (c *Connector) queryCurrent(ctx context.Context, p connectors.QueryParams) ([]*data.Frame, error) {
	if strings.TrimSpace(p.Params["stations"]) != "" {
		return c.currentStations(ctx, p.Params["stations"])
	}
	return c.currentArea(ctx, p.Params)
}

func (c *Connector) currentStations(ctx context.Context, list string) ([]*data.Frame, error) {
	ids, err := nws.StationList(list, maxStations)
	if err != nil {
		return nil, err
	}
	rows, errs := nws.ForEach(ids, stationWorker, func(id string) (nws.CurrentRow, error) {
		recs, err := c.fetch(ctx, c.named(id, "0", 179, 4))
		if err != nil {
			return nws.CurrentRow{}, err
		}
		got := latest(recs)
		if len(got) == 0 {
			return nws.CurrentRow{}, fmt.Errorf("CWOP station %s reported nothing in the last 3 hours", id)
		}
		return got[0], nil
	})
	var ok []nws.CurrentRow
	var failed []string
	for i, r := range rows {
		if errs[i] != nil {
			failed = append(failed, ids[i])
			continue
		}
		ok = append(ok, r)
	}
	if len(ok) == 0 {
		return nil, fmt.Errorf("no current observations from %s: %w", strings.Join(ids, ", "), errs[0])
	}
	f := nws.CurrentFrame("CWOP current conditions", ok)
	if len(failed) > 0 {
		f.Meta.Notices = []data.Notice{{Severity: data.NoticeSeverityWarning,
			Text: "No recent observation from " + strings.Join(failed, ", ")}}
	}
	return []*data.Frame{f}, nil
}

func (c *Connector) currentArea(ctx context.Context, params map[string]string) ([]*data.Frame, error) {
	var s, w, n, e float64
	var centre *[2]float64
	if b := strings.TrimSpace(params["bbox"]); b != "" {
		parts := strings.Split(b, ",")
		var v [4]float64
		if len(parts) != 4 {
			return nil, fmt.Errorf("bbox is south,west,north,east, got %q", b)
		}
		for i, s := range parts {
			f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
			if err != nil {
				return nil, fmt.Errorf("bbox: %q is not a number", s)
			}
			v[i] = f
		}
		s, w, n, e = v[0], v[1], v[2], v[3]
		if s >= n || w >= e {
			return nil, fmt.Errorf("bbox %q: south must be below north and west left of east", b)
		}
	} else {
		lat, err1 := strconv.ParseFloat(strings.TrimSpace(params["lat"]), 64)
		lon, err2 := strconv.ParseFloat(strings.TrimSpace(params["lon"]), 64)
		if err1 != nil || err2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
			return nil, fmt.Errorf("give station ids, a latitude and longitude, or a bbox")
		}
		radius := defaultRadius
		if r := strings.TrimSpace(params["radius_km"]); r != "" {
			v, err := strconv.ParseFloat(r, 64)
			if err != nil || v <= 0 || v > maxRadius {
				return nil, fmt.Errorf("radius_km must be between 0 and %.0f, got %q", maxRadius, r)
			}
			radius = v
		}
		centre = &[2]float64{lat, lon}
		dLat := radius / 111.0
		dLon := radius / (111.0 * math.Max(math.Cos(lat*math.Pi/180), 0.01))
		s, n, w, e = lat-dLat, lat+dLat, lon-dLon, lon+dLon
		params = map[string]string{"radius_km": strconv.FormatFloat(radius, 'f', -1, 64)}
	}
	recs, err := c.fetch(ctx, c.area(s, w, n, e, "0", 59, 3))
	if err != nil {
		return nil, err
	}
	rows := latest(recs)
	var dist []*float64
	if centre != nil {
		radius, _ := strconv.ParseFloat(params["radius_km"], 64)
		kept := rows[:0]
		for _, r := range rows {
			if d := haversine(centre[0], centre[1], *r.Lat, *r.Lon); d <= radius {
				kept = append(kept, r)
				dd := math.Round(d*10) / 10
				dist = append(dist, &dd)
			}
		}
		rows = kept
		sort.Sort(byDist{rows, dist})
	}
	f := nws.CurrentFrame("CWOP current conditions", rows)
	if dist != nil {
		fd := data.NewField("distance_km", nil, dist)
		fd.Config = &data.FieldConfig{Unit: "lengthkm"}
		f.Fields = append(f.Fields, fd)
	}
	if len(rows) == 0 {
		f.Meta.Notices = []data.Notice{{Severity: data.NoticeSeverityInfo,
			Text: "No CWOP station reported in this area in the last hour; widen the radius."}}
	}
	return []*data.Frame{f}, nil
}

type byDist struct {
	rows []nws.CurrentRow
	d    []*float64
}

func (b byDist) Len() int           { return len(b.rows) }
func (b byDist) Less(i, j int) bool { return *b.d[i] < *b.d[j] }
func (b byDist) Swap(i, j int) {
	b.rows[i], b.rows[j] = b.rows[j], b.rows[i]
	b.d[i], b.d[j] = b.d[j], b.d[i]
}

// latest folds records into one row per station: each variable's newest
// value; the row's time is its newest temperature (else newest anything).
func latest(recs []record) []nws.CurrentRow {
	type acc struct {
		row  nws.CurrentRow
		at   map[string]time.Time
		last time.Time
	}
	byVar := map[string]variable{}
	for _, v := range variables {
		byVar[v.madis] = v
	}
	stations := map[string]*acc{}
	var order []string
	for _, r := range recs {
		v, ok := byVar[r.Var]
		if !ok {
			continue
		}
		t, ok := obTime(r.ObTime)
		if !ok {
			continue
		}
		a := stations[r.Station]
		if a == nil {
			la, lo := r.Lat, r.Lon
			a = &acc{row: nws.CurrentRow{Source: ID, Station: r.Station, Name: "CWOP " + r.Station,
				Lat: &la, Lon: &lo, Values: map[string]*float64{}}, at: map[string]time.Time{}}
			stations[r.Station] = a
			order = append(order, r.Station)
		}
		if prev, seen := a.at[v.Key]; seen && !t.After(prev) {
			continue
		}
		val := v.convert(r.Value)
		a.row.Values[v.Key], a.at[v.Key] = &val, t
		if v.Key == "temperature" || (a.row.Time == nil && t.After(a.last)) {
			tt := t
			a.row.Time = &tt
		}
		if t.After(a.last) {
			a.last = t
		}
	}
	sort.Strings(order)
	out := make([]nws.CurrentRow, len(order))
	for i, id := range order {
		out[i] = stations[id].row
	}
	return out
}

func haversine(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371.0
	rad := math.Pi / 180
	dLat, dLon := (lat2-lat1)*rad, (lon2-lon1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * r * math.Asin(math.Sqrt(a))
}

// --- observations ---

func (c *Connector) queryObservations(ctx context.Context, p connectors.QueryParams) ([]*data.Frame, error) {
	id := strings.ToUpper(strings.TrimSpace(p.Params["station"]))
	if id == "" {
		return nil, fmt.Errorf("give a CWOP station id, e.g. AS437 (find one on a current-conditions map)")
	}
	vars, err := pick(p.Params["variables"])
	if err != nil {
		return nil, err
	}
	now := c.now().UTC().Truncate(time.Minute)
	from, to := p.TimeRange.From.UTC(), p.TimeRange.To.UTC()
	if to.IsZero() || to.After(now) {
		to = now
	}
	if from.IsZero() {
		from = to.Add(-24 * time.Hour)
	}
	var notes []string
	if oldest := now.Add(-retention); from.Before(oldest) {
		from = oldest
		notes = append(notes, "MADIS keeps about a week of CWOP data; older times are empty.")
	}
	if from.Before(to.Add(-maxRange)) {
		from = to.Add(-maxRange)
		notes = append(notes, "CWOP history is limited to the last 12 hours of the range (MADIS serves it slowly).")
	}
	if !from.Before(to) {
		return []*data.Frame{notice("Choose a time range within the last week.")}, nil
	}

	// (grid-3h, grid] chunks, plus the partial one from the grid to `to`.
	type span struct {
		end  time.Time
		back int // minutes
	}
	to = to.Truncate(time.Minute)
	grid := to.Truncate(chunk)
	var spans []span
	if to.After(grid) {
		spans = append(spans, span{to, int(to.Sub(grid)/time.Minute) - 1})
	}
	for t := grid; t.After(from); t = t.Add(-chunk) {
		spans = append(spans, span{t, int(chunk/time.Minute) - 1})
	}
	pages, errs := nws.ForEach(spans, chunkWorkers, func(sp span) ([]record, error) {
		if sp.end.Equal(now) {
			return c.fetch(ctx, c.named(id, "0", sp.back, 4))
		}
		cache := c.done
		if now.Sub(sp.end) < time.Hour { // late reports may still arrive
			cache = c.pages
		}
		return c.fetchIn(ctx, cache, c.named(id, stamp(sp.end), sp.back, 4))
	})
	type key struct {
		v string
		t int64
	}
	seen := map[key]bool{}
	type pt struct {
		t time.Time
		v float64
	}
	points := map[string][]pt{}
	failed := 0
	for i, recs := range pages {
		if errs[i] != nil {
			failed++
			continue
		}
		for _, r := range recs {
			t, ok := obTime(r.ObTime)
			if !ok || r.Station != id || t.Before(from) || t.After(to) || seen[key{r.Var, t.Unix()}] {
				continue
			}
			seen[key{r.Var, t.Unix()}] = true
			points[r.Var] = append(points[r.Var], pt{t, r.Value})
		}
	}
	if failed == len(pages) {
		return nil, fmt.Errorf("CWOP observations for %s: %w", id, errs[0])
	}
	var out []*data.Frame
	for _, v := range vars {
		pts := points[v.madis]
		if len(pts) == 0 {
			continue
		}
		sort.Slice(pts, func(i, j int) bool { return pts[i].t.Before(pts[j].t) })
		label, unit := v.Key, ""
		for _, nv := range nws.Variables {
			if nv.Key == v.Key {
				label, unit = nv.Label, nv.Unit
			}
		}
		b := frames.New(label, map[string]string{"station": id, "station_name": "CWOP " + id, "variable": v.Key})
		for _, p := range pts {
			b.Append(p.t, v.convert(p.v))
		}
		out = append(out, b.Done(frames.FrameMeta{
			Semantics:   connectors.SemanticsGauge,
			Unit:        unit,
			Source:      "CWOP via NOAA MADIS",
			ConnectorID: ID,
			Parameter:   "station=" + id,
			Frequency:   "5-15 minutes",
		}))
	}
	if len(out) == 0 {
		return []*data.Frame{notice(fmt.Sprintf("CWOP station %s reported none of the chosen variables in this range.", id))}, nil
	}
	if failed > 0 {
		notes = append(notes, fmt.Sprintf("%d of %d MADIS requests failed; the series has gaps.", failed, len(pages)))
	}
	for _, n := range notes {
		out[0].Meta.Notices = append(out[0].Meta.Notices, data.Notice{Severity: data.NoticeSeverityInfo, Text: n})
	}
	return out, nil
}

// pick resolves variable keys; NWS/ECCC-only keys are skipped so a shared
// dashboard query works on every network.
func pick(s string) ([]variable, error) {
	if strings.TrimSpace(s) == "" {
		s = "temperature"
	}
	var out []variable
	for _, k := range strings.Split(s, ",") {
		k = strings.TrimSpace(strings.ToLower(k))
		if k == "" {
			continue
		}
		found, shared := false, false
		for _, v := range variables {
			if v.Key == k {
				out, found = append(out, v), true
			}
		}
		for _, v := range nws.Variables {
			shared = shared || v.Key == k
		}
		if !found && !shared {
			return nil, fmt.Errorf("unknown variable %q", k)
		}
	}
	return out, nil
}

// Locate returns a station's position, from any response that carried it,
// else from its latest report.
func (c *Connector) Locate(ctx context.Context, id string) (lat, lon float64, err error) {
	id = strings.ToUpper(strings.TrimSpace(id))
	c.mu.Lock()
	p, ok := c.pos[id]
	c.mu.Unlock()
	if ok {
		return p[0], p[1], nil
	}
	recs, err := c.fetch(ctx, c.named(id, "0", 179, 3))
	if err != nil {
		return 0, 0, err
	}
	if len(recs) == 0 {
		return 0, 0, fmt.Errorf("CWOP station %s reported nothing in the last 3 hours", id)
	}
	return recs[0].Lat, recs[0].Lon, nil
}

func notice(text string) *data.Frame {
	f := data.NewFrame("notice")
	f.SetMeta(&data.FrameMeta{Notices: []data.Notice{{Severity: data.NoticeSeverityInfo, Text: text}}})
	return f
}
