// Package boc implements a connector for the Bank of Canada Valet API
// (https://www.bankofcanada.ca/valet/docs): about 16,000 series of exchange
// rates, interest rates, bond yields, money supply, commodity prices and
// survey results, plus named groups of related series.
package boc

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

// ID is the registry id of the Bank of Canada connector.
const ID = "bankofcanada"

// DefaultBaseURL is the public Valet API.
const DefaultBaseURL = "https://www.bankofcanada.ca/valet"

// GroupPrefix marks a group of series in the series parameter, e.g. group:FX_RATES_DAILY.
const GroupPrefix = "group:"

const (
	defaultSeries = "FXUSDCAD"
	maxSeries     = 50
	maxFrames     = 200
	searchLimit   = 50
)

// popular are offered before the user types a search.
var popular = []string{"FXUSDCAD", "FXEURCAD", "V39079", "V122530", GroupPrefix + "FX_RATES_DAILY", GroupPrefix + "BOND_YIELDS_BENCHMARK"}

// Connector implements connectors.Connector for the Bank of Canada.
type Connector struct {
	baseURL string
	client  *http.Client
	lists   *memo.Cache[string, []connectors.SearchItem]
}

// New creates a connector for the public Valet API.
func New() *Connector { return NewWithBaseURL(DefaultBaseURL) }

// NewWithBaseURL creates a connector against another base URL (tests).
func NewWithBaseURL(baseURL string) *Connector {
	return &Connector{
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 20 * time.Second},
		lists:   memo.New[string, []connectors.SearchItem](12 * time.Hour),
	}
}

func (c *Connector) ID() string { return ID }

func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{
		ID:              ID,
		Name:            "Bank of Canada",
		Description:     "Exchange rates, interest rates, bond yields, money supply and commodity prices from the Bank of Canada.",
		DocsURL:         "https://www.bankofcanada.ca/valet/docs",
		Semantics:       connectors.SemanticsGauge,
		CuriosityPrompt: "What has the loonie done since the last rate decision?",
		Timeout:         20 * time.Second,
	}
}

func (c *Connector) ValidateConfig(connectors.ConnectorConfig) error { return nil }

func (c *Connector) HealthCheck(ctx context.Context) (connectors.Health, error) {
	var out valetResponse
	if err := c.get(ctx, "/observations/"+defaultSeries+"/json?recent=1", &out); err != nil {
		return connectors.Health{Status: "error"}, err
	}
	return connectors.Health{Status: "ok", Message: "Bank of Canada Valet is reachable"}, nil
}

func (c *Connector) DiscoverParameters(context.Context) []connectors.Parameter {
	return []connectors.Parameter{{
		Name:             "series",
		Description:      "Series names, comma-separated (e.g. FXUSDCAD, V39079), or a group as group:FX_RATES_DAILY.",
		Type:             "string",
		Default:          defaultSeries,
		SupportsVariable: true,
	}}
}

func (c *Connector) DiscoverSeries(context.Context, connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	return nil, fmt.Errorf("use the series search in the query editor")
}

func (c *Connector) RecommendPanels([]*data.Frame) []connectors.PanelHint {
	return []connectors.PanelHint{
		{PanelID: "timeseries", Reason: "Follow rates over time"},
		{PanelID: "stat", Reason: "Show the latest rate"},
	}
}

type seriesDetail struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Metadata    struct {
		Unit      string `json:"unit"`
		Frequency string `json:"frequency"`
	} `json:"metadata"`
}

type valetResponse struct {
	SeriesDetail map[string]seriesDetail      `json:"seriesDetail"`
	Observations []map[string]json.RawMessage `json:"observations"`
}

func (c *Connector) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "open-observatory-grafana-datasource")
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("bank of canada: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(body, &e) == nil && e.Message != "" {
			return fmt.Errorf("bank of canada: %s", e.Message)
		}
		return fmt.Errorf("bank of canada: HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Query fetches the series (and groups) for the time range, one frame per series.
func (c *Connector) Query(ctx context.Context, p connectors.QueryParams, _ connectors.ConnectorConfig) ([]*data.Frame, error) {
	var plain, groups []string
	for _, s := range splitList(p.Params["series"]) {
		if strings.HasPrefix(s, GroupPrefix) {
			groups = append(groups, strings.TrimPrefix(s, GroupPrefix))
		} else {
			plain = append(plain, s)
		}
	}
	if len(plain)+len(groups) == 0 {
		plain = []string{defaultSeries}
	}
	if len(plain) > maxSeries {
		return nil, fmt.Errorf("at most %d series per query, got %d", maxSeries, len(plain))
	}

	q := url.Values{}
	if !p.TimeRange.From.IsZero() {
		q.Set("start_date", p.TimeRange.From.UTC().Format("2006-01-02"))
	}
	if !p.TimeRange.To.IsZero() {
		q.Set("end_date", p.TimeRange.To.UTC().Format("2006-01-02"))
	}
	suffix := "/json"
	if len(q) > 0 {
		suffix += "?" + q.Encode()
	}

	var out []*data.Frame
	if len(plain) > 0 {
		escaped := make([]string, len(plain))
		for i, s := range plain {
			escaped[i] = url.PathEscape(s)
		}
		var resp valetResponse
		if err := c.get(ctx, "/observations/"+strings.Join(escaped, ",")+suffix, &resp); err != nil {
			return nil, err
		}
		out = append(out, buildFrames(resp, plain)...)
	}
	for _, g := range groups {
		var resp valetResponse
		if err := c.get(ctx, "/observations/group/"+url.PathEscape(g)+suffix, &resp); err != nil {
			return nil, err
		}
		names := make([]string, 0, len(resp.SeriesDetail))
		for n := range resp.SeriesDetail {
			names = append(names, n)
		}
		sort.Strings(names)
		out = append(out, buildFrames(resp, names)...)
	}
	if len(out) > maxFrames {
		return nil, fmt.Errorf("query returned %d series; the limit is %d", len(out), maxFrames)
	}
	if len(out) == 0 {
		f := data.NewFrame("")
		f.SetMeta(&data.FrameMeta{Notices: []data.Notice{{
			Severity: data.NoticeSeverityInfo,
			Text:     "No observations in the selected time range. Most Bank of Canada series are daily or monthly; widen the range (e.g. Last 1 year).",
		}}})
		out = append(out, f)
	}
	return out, nil
}

func buildFrames(resp valetResponse, names []string) []*data.Frame {
	var out []*data.Frame
	for _, name := range names {
		detail, ok := resp.SeriesDetail[name]
		if !ok {
			continue
		}
		b := frames.New(firstNonEmpty(detail.Label, name), map[string]string{"series": name})
		n := 0
		for _, obs := range resp.Observations {
			var d string
			if json.Unmarshal(obs["d"], &d) != nil {
				continue
			}
			t, err := ParseDate(d)
			if err != nil {
				continue
			}
			var cell struct {
				V string `json:"v"`
			}
			if raw, ok := obs[name]; !ok || json.Unmarshal(raw, &cell) != nil || cell.V == "" {
				continue
			}
			v, err := strconv.ParseFloat(cell.V, 64)
			if err != nil {
				continue
			}
			b.Append(t, v)
			n++
		}
		if n == 0 {
			continue
		}
		out = append(out, b.Done(frames.FrameMeta{
			Semantics:   connectors.SemanticsGauge,
			Unit:        detail.Metadata.Unit,
			Source:      "Bank of Canada",
			ConnectorID: ID,
			Parameter:   "series=" + name,
			Frequency:   detail.Metadata.Frequency,
		}))
	}
	return out
}

// ParseDate parses Valet dates: YYYY-MM-DD, YYYY-MM, YYYY and quarters (YYYYQn or YYYY-Qn).
func ParseDate(s string) (time.Time, error) {
	if i := strings.IndexAny(s, "Qq"); i >= 4 {
		y, err1 := strconv.Atoi(strings.TrimSuffix(s[:i], "-"))
		q, err2 := strconv.Atoi(s[i+1:])
		if err1 == nil && err2 == nil && q >= 1 && q <= 4 {
			return time.Date(y, time.Month(3*(q-1)+1), 1, 0, 0, 0, 0, time.UTC), nil
		}
	}
	for _, layout := range []string{"2006-01-02", "2006-01", "2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized date %q", s)
}

// Search finds series and groups whose name, label or description contains
// every word of q. An empty q returns a few popular series.
func (c *Connector) Search(ctx context.Context, q string) ([]connectors.Option, error) {
	items, err := c.lists.Get("", func() ([]connectors.SearchItem, error) { return c.loadLists(ctx) })
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(q) == "" {
		byValue := make(map[string]connectors.Option, len(items))
		for _, it := range items {
			byValue[it.Value] = it.Option
		}
		var out []connectors.Option
		for _, v := range popular {
			if o, ok := byValue[v]; ok {
				out = append(out, o)
			}
		}
		return out, nil
	}
	return connectors.Search(items, q, searchLimit), nil
}

func (c *Connector) loadLists(ctx context.Context) ([]connectors.SearchItem, error) {
	type entry struct {
		Label       string `json:"label"`
		Description string `json:"description"`
	}
	var series struct {
		Series map[string]entry `json:"series"`
	}
	var groups struct {
		Groups map[string]entry `json:"groups"`
	}
	if err := c.get(ctx, "/lists/series/json", &series); err != nil {
		return nil, err
	}
	if err := c.get(ctx, "/lists/groups/json", &groups); err != nil {
		return nil, err
	}
	items := make([]connectors.SearchItem, 0, len(series.Series)+len(groups.Groups))
	for name, g := range groups.Groups {
		items = append(items, connectors.SearchItem{
			Option: connectors.Option{Value: GroupPrefix + name, Label: "Group: " + g.Label, Description: name + " · " + g.Description},
			Text:   name + " " + g.Label + " " + g.Description + " group",
			Rank:   -len(g.Label), // shorter titles are the headline series
		})
	}
	for name, s := range series.Series {
		items = append(items, connectors.SearchItem{
			Option: connectors.Option{Value: name, Label: s.Label, Description: name + " · " + s.Description},
			Text:   name + " " + s.Label + " " + s.Description,
			Rank:   -len(s.Label),
		})
	}
	// Map iteration is random; keep results stable.
	sort.Slice(items, func(i, j int) bool { return items[i].Value < items[j].Value })
	return items, nil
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
