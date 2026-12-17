// Package statcan implements a connector for Statistics Canada's Web Data
// Service (https://www.statcan.gc.ca/en/developers/wds): every table ("cube")
// StatCan publishes, about 8,000 of them, each a grid of dimensions (geography,
// characteristic, sex, age, ...) whose every combination is a time series.
package statcan

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/frames"
	"github.com/srclosson/open-observatory-datasource/pkg/memo"
)

// ID is the registry id of the Statistics Canada connector.
const ID = "statcan"

// DefaultBaseURL is the public Web Data Service.
const DefaultBaseURL = "https://www150.statcan.gc.ca/t1/wds/rest"

const (
	// DefaultTable is the Labour Force Survey (14-10-0287-01).
	DefaultTable = "14100287"
	maxSeries    = 60
	maxPeriods   = 10000
	maxDims      = 10
	searchLimit  = 50
)

// popularTables are offered before the user types a search.
var popularTables = []int64{
	14100287, // Labour force characteristics, monthly
	18100004, // Consumer Price Index, monthly
	17100009, // Population estimates, quarterly
	36100434, // GDP at basic prices, by industry, monthly
	20100008, // Retail trade sales
	34100158, // Canada Mortgage and Housing Corporation, housing starts
	12100011, // International merchandise trade
	14100355, // Employment by industry
}

// Connector implements connectors.Connector for Statistics Canada.
type Connector struct {
	baseURL string
	client  *http.Client
	now     func() time.Time

	cubes  *memo.Cache[string, []cube]
	tables *memo.Cache[int64, *Table]
	codes  *memo.Cache[string, *codeSets]
}

// New creates a connector for the public Web Data Service.
func New() *Connector { return NewWithBaseURL(DefaultBaseURL) }

// NewWithBaseURL creates a connector against another base URL (tests).
func NewWithBaseURL(baseURL string) *Connector {
	return &Connector{
		baseURL: strings.TrimRight(baseURL, "/"),
		// WDS is usually fast but sometimes stalls for tens of seconds.
		client: &http.Client{Timeout: 45 * time.Second},
		now:    time.Now,
		cubes:  memo.New[string, []cube](12 * time.Hour),
		tables: memo.New[int64, *Table](6 * time.Hour),
		codes:  memo.New[string, *codeSets](24 * time.Hour),
	}
}

func (c *Connector) ID() string { return ID }

func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{
		ID:              ID,
		Name:            "Statistics Canada",
		Description:     "Every Statistics Canada data table: labour, prices, population, GDP, trade, housing, health and more.",
		DocsURL:         "https://www.statcan.gc.ca/en/developers/wds",
		Semantics:       connectors.SemanticsGauge,
		CuriosityPrompt: "How is your province doing compared with the rest of Canada?",
		Timeout:         45 * time.Second,
	}
}

func (c *Connector) ValidateConfig(connectors.ConnectorConfig) error { return nil }

func (c *Connector) HealthCheck(ctx context.Context) (connectors.Health, error) {
	if _, err := c.codeSets(ctx); err != nil {
		return connectors.Health{Status: "error"}, err
	}
	return connectors.Health{Status: "ok", Message: "Statistics Canada is reachable"}, nil
}

func (c *Connector) DiscoverParameters(context.Context) []connectors.Parameter {
	return []connectors.Parameter{
		{Name: "table", Description: "Table product ID, e.g. 14100287 or 14-10-0287-01.", Type: "string", Default: DefaultTable},
		{Name: "d1..d10", Description: "Member IDs to chart for each dimension position, comma-separated; defaults to the first member.", Type: "string", SupportsVariable: true},
		{Name: "vectors", Description: "Instead of a table: StatCan vector IDs, e.g. v2062815, v2062816.", Type: "string", SupportsVariable: true},
	}
}

func (c *Connector) DiscoverSeries(context.Context, connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	return nil, fmt.Errorf("statistics canada series depend on the chosen table and members; run a query instead")
}

func (c *Connector) RecommendPanels([]*data.Frame) []connectors.PanelHint {
	return []connectors.PanelHint{
		{PanelID: "timeseries", Reason: "Follow a statistic over time"},
		{PanelID: "bargauge", Reason: "Compare provinces or groups on their latest value"},
	}
}

// --- wire types ---

// productID accepts the JSON number or string StatCan uses in different calls.
type productID int64

func (p *productID) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return fmt.Errorf("product id %s: %w", b, err)
	}
	*p = productID(n)
	return nil
}

type cube struct {
	ProductID productID `json:"productId"`
	Title     string    `json:"cubeTitleEn"`
	Start     string    `json:"cubeStartDate"`
	End       string    `json:"cubeEndDate"`
	Archived  string    `json:"archived"` // "1" archived, "2" current
	Frequency int       `json:"frequencyCode"`
}

type wireMember struct {
	ID       int    `json:"memberId"`
	ParentID *int   `json:"parentMemberId"`
	Name     string `json:"memberNameEn"`
	UOM      *int   `json:"memberUomCode"`
}

type wireMeta struct {
	ProductID productID `json:"productId"`
	Title     string    `json:"cubeTitleEn"`
	Start     string    `json:"cubeStartDate"`
	End       string    `json:"cubeEndDate"`
	Frequency int       `json:"frequencyCode"`
	Dimension []struct {
		Position int          `json:"dimensionPositionId"`
		Name     string       `json:"dimensionNameEn"`
		Member   []wireMember `json:"member"`
	} `json:"dimension"`
}

type dataPoint struct {
	RefPer      string   `json:"refPer"`
	Value       *float64 `json:"value"`
	ScalarCode  int      `json:"scalarFactorCode"`
	ReleaseTime string   `json:"releaseTime"`
}

type seriesData struct {
	ProductID  productID   `json:"productId"`
	Coordinate string      `json:"coordinate"`
	VectorID   int64       `json:"vectorId"`
	Points     []dataPoint `json:"vectorDataPoint"`
}

// result is one entry of a WDS batch response. On failure the object is an
// error message rather than T, so it is only decoded on success.
type result[T any] struct {
	Status string
	Object T
}

func (r *result[T]) UnmarshalJSON(b []byte) error {
	var raw struct {
		Status string          `json:"status"`
		Object json.RawMessage `json:"object"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	r.Status = raw.Status
	if raw.Status != "SUCCESS" {
		return nil
	}
	return json.Unmarshal(raw.Object, &r.Object)
}

type codeSets struct {
	uom       map[int]string
	scalar    map[int]string
	frequency map[int]string
}

// --- table metadata served to the editor ---

// Table is a cube's dimensions and members, for the query editor's pickers.
type Table struct {
	ProductID  string      `json:"productId"`
	Number     string      `json:"number"` // 14-10-0287-01
	Title      string      `json:"title"`
	Frequency  string      `json:"frequency"`
	Start      string      `json:"start"`
	End        string      `json:"end"`
	Dimensions []Dimension `json:"dimensions"`

	freqCode int
}

// Dimension is one axis of a cube.
type Dimension struct {
	Position int      `json:"position"`
	Name     string   `json:"name"`
	Members  []Member `json:"members"`
}

// Member is one value of a dimension.
type Member struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Parent string `json:"parent,omitempty"` // parent member's name, for context
	uom    *int
}

// --- HTTP ---

func (c *Connector) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/"+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "open-observatory-grafana-datasource")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("statistics canada %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("statistics canada %s: HTTP %d", path, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode statistics canada %s: %w", path, err)
	}
	return nil
}

func (c *Connector) allCubes(ctx context.Context) ([]cube, error) {
	return c.cubes.Get("", func() ([]cube, error) {
		var out []cube
		err := c.do(ctx, http.MethodGet, "getAllCubesListLite", nil, &out)
		return out, err
	})
}

func (c *Connector) codeSets(ctx context.Context) (*codeSets, error) {
	return c.codes.Get("", func() (*codeSets, error) {
		var raw result[struct {
			UOM []struct {
				Code int    `json:"memberUomCode"`
				En   string `json:"memberUomEn"`
			} `json:"uom"`
			Scalar []struct {
				Code int    `json:"scalarFactorCode"`
				En   string `json:"scalarFactorDescEn"`
			} `json:"scalar"`
			Frequency []struct {
				Code int    `json:"frequencyCode"`
				En   string `json:"frequencyDescEn"`
			} `json:"frequency"`
		}]
		if err := c.do(ctx, http.MethodGet, "getCodeSets", nil, &raw); err != nil {
			return nil, err
		}
		cs := &codeSets{uom: map[int]string{}, scalar: map[int]string{}, frequency: map[int]string{}}
		for _, u := range raw.Object.UOM {
			cs.uom[u.Code] = u.En
		}
		for _, s := range raw.Object.Scalar {
			cs.scalar[s.Code] = s.En
		}
		for _, f := range raw.Object.Frequency {
			cs.frequency[f.Code] = f.En
		}
		return cs, nil
	})
}

// TableMeta returns the dimensions and members of a table.
func (c *Connector) TableMeta(ctx context.Context, table string) (*Table, error) {
	pid, err := ParseProductID(table)
	if err != nil {
		return nil, err
	}
	return c.tables.Get(pid, func() (*Table, error) {
		var raw []result[wireMeta]
		if err := c.do(ctx, http.MethodPost, "getCubeMetadata", []map[string]int64{{"productId": pid}}, &raw); err != nil {
			return nil, err
		}
		if len(raw) == 0 || raw[0].Status != "SUCCESS" {
			return nil, fmt.Errorf("statistics canada has no table %s", FormatNumber(pid))
		}
		m := raw[0].Object
		t := &Table{
			ProductID: strconv.FormatInt(pid, 10),
			Number:    FormatNumber(pid),
			Title:     m.Title,
			Start:     m.Start,
			End:       m.End,
			freqCode:  m.Frequency,
		}
		if cs, err := c.codeSets(ctx); err == nil {
			t.Frequency = cs.frequency[m.Frequency]
		}
		for _, d := range m.Dimension {
			names := make(map[int]string, len(d.Member))
			for _, mb := range d.Member {
				names[mb.ID] = mb.Name
			}
			dim := Dimension{Position: d.Position, Name: d.Name}
			for _, mb := range d.Member {
				out := Member{ID: mb.ID, Name: mb.Name, uom: mb.UOM}
				if mb.ParentID != nil {
					out.Parent = names[*mb.ParentID]
				}
				dim.Members = append(dim.Members, out)
			}
			if len(dim.Members) > 0 {
				t.Dimensions = append(t.Dimensions, dim)
			}
		}
		sort.Slice(t.Dimensions, func(i, j int) bool { return t.Dimensions[i].Position < t.Dimensions[j].Position })
		if len(t.Dimensions) > maxDims {
			return nil, fmt.Errorf("table %s has %d dimensions; at most %d are supported", t.Number, len(t.Dimensions), maxDims)
		}
		return t, nil
	})
}

// SearchTables finds tables whose title or number contains every word of q.
// An empty q returns a list of popular tables.
func (c *Connector) SearchTables(ctx context.Context, q string) ([]connectors.Option, error) {
	cubes, err := c.allCubes(ctx)
	if err != nil {
		return nil, err
	}
	freq := map[int]string{}
	if cs, err := c.codeSets(ctx); err == nil {
		freq = cs.frequency
	}
	option := func(cb cube) connectors.Option {
		pid := int64(cb.ProductID)
		desc := FormatNumber(pid)
		if f := freq[cb.Frequency]; f != "" {
			desc += " · " + f
		}
		if len(cb.Start) >= 4 && len(cb.End) >= 4 {
			desc += " · " + cb.Start[:4] + "–" + cb.End[:4]
		}
		if cb.Archived == "1" {
			desc += " · archived"
		}
		return connectors.Option{Value: strconv.FormatInt(pid, 10), Label: cb.Title, Description: desc}
	}

	if strings.TrimSpace(q) == "" {
		byID := make(map[int64]cube, len(cubes))
		for _, cb := range cubes {
			byID[int64(cb.ProductID)] = cb
		}
		var out []connectors.Option
		for _, pid := range popularTables {
			if cb, ok := byID[pid]; ok {
				out = append(out, option(cb))
			}
		}
		return out, nil
	}

	// "14-10-0287-01" and "14100287" both find the table by number.
	digits := onlyDigits(q)
	items := make([]connectors.SearchItem, 0, len(cubes))
	for _, cb := range cubes {
		o := option(cb)
		rank := len(cb.End) // prefer current tables with recent data
		if cb.Archived != "1" {
			rank += 1000
		}
		text := cb.Title + " " + o.Value + " " + o.Description
		if len(digits) >= 8 && strings.HasPrefix(digits, o.Value) {
			text += " " + q
		}
		items = append(items, connectors.SearchItem{Option: o, Text: text, Rank: rank})
	}
	return connectors.Search(items, q, searchLimit), nil
}

// --- query ---

// Query charts either the chosen members of a table (params table, d1..d10)
// or a list of vectors (params vectors).
func (c *Connector) Query(ctx context.Context, p connectors.QueryParams, _ connectors.ConnectorConfig) ([]*data.Frame, error) {
	if v := strings.TrimSpace(p.Params["vectors"]); v != "" {
		return c.queryVectors(ctx, v, p.TimeRange)
	}
	table := p.Params["table"]
	if strings.TrimSpace(table) == "" {
		table = DefaultTable
	}
	t, err := c.TableMeta(ctx, table)
	if err != nil {
		return nil, err
	}

	// Each dimension's selected members (default: its first member).
	sel := make([][]Member, len(t.Dimensions))
	combos := 1
	for i, d := range t.Dimensions {
		ids, err := splitInts(p.Params[fmt.Sprintf("d%d", d.Position)])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d.Name, err)
		}
		if len(ids) == 0 {
			sel[i] = []Member{d.Members[0]}
		}
		for _, id := range ids {
			m, ok := d.member(id)
			if !ok {
				return nil, fmt.Errorf("%s has no member %d in table %s", d.Name, id, t.Number)
			}
			sel[i] = append(sel[i], m)
		}
		combos *= len(sel[i])
		if combos > maxSeries {
			return nil, fmt.Errorf("that selection is more than %d series; choose fewer members", maxSeries)
		}
	}

	type series struct {
		members []Member
	}
	byCoord := map[string]series{}
	var reqs []map[string]any
	latestN := c.periods(p.TimeRange.From, t.freqCode)
	var walk func(i int, picked []Member)
	walk = func(i int, picked []Member) {
		if i == len(sel) {
			ms := append([]Member(nil), picked...)
			coord := coordinate(ms)
			byCoord[coord] = series{ms}
			reqs = append(reqs, map[string]any{"productId": mustPID(t.ProductID), "coordinate": coord, "latestN": latestN})
			return
		}
		for _, m := range sel[i] {
			walk(i+1, append(picked, m))
		}
	}
	walk(0, nil)

	var raw []result[seriesData]
	if err := c.do(ctx, http.MethodPost, "getDataFromCubePidCoordAndLatestNPeriods", reqs, &raw); err != nil {
		return nil, err
	}
	cs, _ := c.codeSets(ctx) // units are optional

	b := newBuilder(p.TimeRange)
	for _, r := range raw {
		s, ok := byCoord[r.Object.Coordinate]
		if r.Status != "SUCCESS" || !ok {
			b.missing++
			continue
		}
		labels := map[string]string{"vector": fmt.Sprintf("v%d", r.Object.VectorID), "table": t.Number}
		var uom *int
		for i, m := range s.members {
			labels[t.Dimensions[i].Name] = m.Name
			if m.uom != nil {
				uom = m.uom
			}
		}
		b.add(seriesName(t, sel, s.members), labels, r.Object.Points, unitName(cs, uom, r.Object.Points), t.Number)
	}
	return b.done(fmt.Sprintf("this selection has no data in table %s; try other members", t.Number))
}

func (c *Connector) queryVectors(ctx context.Context, list string, tr data.TimeRange) ([]*data.Frame, error) {
	var ids []int64
	for _, part := range strings.Split(list, ",") {
		part = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(strings.ToLower(part)), "v"))
		if part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%q is not a vector ID (expected e.g. v2062815)", part)
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("enter one or more vector IDs, e.g. v2062815")
	}
	if len(ids) > maxSeries {
		return nil, fmt.Errorf("at most %d vectors per query, got %d", maxSeries, len(ids))
	}

	infoReq := make([]map[string]int64, len(ids))
	for i, id := range ids {
		infoReq[i] = map[string]int64{"vectorId": id}
	}
	var info []result[struct {
		ProductID productID `json:"productId"`
		VectorID  int64     `json:"vectorId"`
		Frequency int       `json:"frequencyCode"`
		Title     string    `json:"SeriesTitleEn"`
		UOM       *int      `json:"memberUomCode"`
	}]
	if err := c.do(ctx, http.MethodPost, "getSeriesInfoFromVector", infoReq, &info); err != nil {
		return nil, err
	}
	type meta struct {
		title, table string
		uom          *int
	}
	metas := map[int64]meta{}
	var dataReq []map[string]int64
	for _, in := range info {
		if in.Status != "SUCCESS" {
			continue
		}
		o := in.Object
		metas[o.VectorID] = meta{strings.ReplaceAll(o.Title, ";", " · "), FormatNumber(int64(o.ProductID)), o.UOM}
		dataReq = append(dataReq, map[string]int64{"vectorId": o.VectorID, "latestN": int64(c.periods(tr.From, o.Frequency))})
	}
	if len(dataReq) == 0 {
		return nil, fmt.Errorf("statistics canada knows none of these vectors: %s", list)
	}
	var raw []result[seriesData]
	if err := c.do(ctx, http.MethodPost, "getDataFromVectorsAndLatestNPeriods", dataReq, &raw); err != nil {
		return nil, err
	}
	cs, _ := c.codeSets(ctx)
	b := newBuilder(tr)
	b.missing = len(ids) - len(dataReq)
	for _, r := range raw {
		m, ok := metas[r.Object.VectorID]
		if r.Status != "SUCCESS" || !ok {
			b.missing++
			continue
		}
		labels := map[string]string{"vector": fmt.Sprintf("v%d", r.Object.VectorID), "table": m.table}
		b.add(m.title, labels, r.Object.Points, unitName(cs, m.uom, r.Object.Points), m.table)
	}
	return b.done("these vectors have no data")
}

// frameBuilder turns series into frames and explains empty results.
type frameBuilder struct {
	tr              data.TimeRange
	out             []*data.Frame
	series, missing int
	earliest        string
	latest          string
}

func newBuilder(tr data.TimeRange) *frameBuilder { return &frameBuilder{tr: tr} }

func (b *frameBuilder) add(name string, labels map[string]string, points []dataPoint, unit, table string) {
	b.series++
	fb := frames.New(name, labels)
	n := 0
	for _, pt := range points {
		t, err := time.Parse("2006-01-02", pt.RefPer)
		if err != nil || pt.Value == nil {
			continue
		}
		if b.earliest == "" || pt.RefPer < b.earliest {
			b.earliest = pt.RefPer
		}
		if pt.RefPer > b.latest {
			b.latest = pt.RefPer
		}
		if (!b.tr.From.IsZero() && t.Before(b.tr.From)) || (!b.tr.To.IsZero() && t.After(b.tr.To)) {
			continue
		}
		fb.Append(t, *pt.Value)
		n++
	}
	if n == 0 {
		return
	}
	b.out = append(b.out, fb.Done(frames.FrameMeta{
		Semantics:   connectors.SemanticsGauge,
		Unit:        unit,
		Source:      "Statistics Canada, table " + table,
		ConnectorID: ID,
		Parameter:   "table=" + table,
	}))
}

func (b *frameBuilder) done(noSeries string) ([]*data.Frame, error) {
	var notices []data.Notice
	switch {
	case b.series == 0:
		return nil, fmt.Errorf("%s", noSeries)
	case len(b.out) == 0:
		notices = append(notices, data.Notice{Severity: data.NoticeSeverityInfo, Text: fmt.Sprintf(
			"No observations in the selected time range; this data runs from %s to %s. Widen the range (e.g. Last 10 years).", b.earliest, b.latest)})
	}
	if b.missing > 0 {
		notices = append(notices, data.Notice{Severity: data.NoticeSeverityInfo, Text: fmt.Sprintf(
			"%d of the selected combinations don't exist in this table and were skipped.", b.missing)})
	}
	if len(notices) > 0 {
		if len(b.out) == 0 {
			b.out = append(b.out, data.NewFrame(""))
		}
		meta := b.out[0].Meta
		if meta == nil {
			meta = &data.FrameMeta{}
		}
		meta.Notices = append(meta.Notices, notices...)
		b.out[0].SetMeta(meta)
	}
	return b.out, nil
}

// --- helpers ---

func (d Dimension) member(id int) (Member, bool) {
	for _, m := range d.Members {
		if m.ID == id {
			return m, true
		}
	}
	return Member{}, false
}

// coordinate is StatCan's 10-position member path, e.g. "1.7.1.1.1.1.0.0.0.0".
func coordinate(ms []Member) string {
	parts := make([]string, maxDims)
	for i := range parts {
		parts[i] = "0"
	}
	for i, m := range ms {
		parts[i] = strconv.Itoa(m.ID)
	}
	return strings.Join(parts, ".")
}

// seriesName names a series by the members that distinguish it: those of
// dimensions with several selections, plus any member that isn't its
// dimension's default. With neither, the table title.
func seriesName(t *Table, sel [][]Member, ms []Member) string {
	var parts []string
	for i, m := range ms {
		if len(sel[i]) > 1 || m.ID != t.Dimensions[i].Members[0].ID {
			parts = append(parts, m.Name)
		}
	}
	if len(parts) == 0 {
		return t.Title
	}
	return strings.Join(parts, " · ")
}

// unitName is e.g. "Persons (thousands)"; "" when StatCan gives none.
func unitName(cs *codeSets, uom *int, points []dataPoint) string {
	if cs == nil {
		return ""
	}
	unit := ""
	if uom != nil {
		unit = cs.uom[*uom]
	}
	if len(points) > 0 && points[0].ScalarCode > 0 {
		if s := cs.scalar[points[0].ScalarCode]; s != "" {
			if unit == "" {
				return s
			}
			unit += " (" + s + ")"
		}
	}
	return unit
}

// periodDays approximates each StatCan frequency code's period. Shorter
// guesses only fetch a little extra, which the time filter drops.
var periodDays = map[int]float64{1: 1, 2: 7, 4: 14, 5: 15, 6: 28, 7: 59, 9: 89, 10: 120, 11: 181, 12: 365, 13: 730, 14: 1095, 15: 1461, 16: 1826, 17: 3652}

// periods is how many latest periods cover the time since from.
func (c *Connector) periods(from time.Time, freq int) int {
	if from.IsZero() {
		return maxPeriods
	}
	days, ok := periodDays[freq]
	if !ok {
		days = 28
	}
	n := int(c.now().Sub(from).Hours()/24/days) + 3
	if n > maxPeriods {
		return maxPeriods
	}
	if n < 1 {
		return 1
	}
	return n
}

// ParseProductID accepts 14100287, 14-10-0287-01 or 1410028701.
func ParseProductID(s string) (int64, error) {
	d := onlyDigits(s)
	if len(d) < 8 {
		return 0, fmt.Errorf("%q is not a Statistics Canada table number (expected e.g. 14-10-0287-01)", s)
	}
	return strconv.ParseInt(d[:8], 10, 64)
}

// FormatNumber renders a product ID the way StatCan prints table numbers.
func FormatNumber(pid int64) string {
	s := strconv.FormatInt(pid, 10)
	if len(s) != 8 {
		return s
	}
	return s[:2] + "-" + s[2:4] + "-" + s[4:] + "-01"
}

func mustPID(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

func onlyDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func splitInts(s string) ([]int, error) {
	var out []int
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, fmt.Errorf("%q is not a member ID", part)
		}
		out = append(out, n)
	}
	return out, nil
}
