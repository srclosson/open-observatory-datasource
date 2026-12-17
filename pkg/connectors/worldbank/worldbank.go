// Package worldbank implements a connector for the World Bank Indicators API
// (https://datahelpdesk.worldbank.org/knowledgebase/articles/889392): about
// 29,000 indicators (World Development Indicators, education, debt, health,
// ...) for 217 economies and 79 regional and income groups.
package worldbank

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

// ID is the registry id of the World Bank connector.
const ID = "worldbank"

// DefaultBaseURL is the public Indicators API.
const DefaultBaseURL = "https://api.worldbank.org/v2"

const (
	defaultIndicator = "NY.GDP.PCAP.CD"
	defaultCountries = "CAN;USA;MEX"
	maxIndicators    = 5
	maxPages         = 10
	perPage          = 20000
	searchLimit      = 50
	wdiSource        = "2" // World Development Indicators
)

// popular are offered before the user types a search.
var popular = []string{
	"SP.POP.TOTL", "NY.GDP.MKTP.CD", "NY.GDP.PCAP.CD", "SP.DYN.LE00.IN", "FP.CPI.TOTL.ZG",
	"SL.UEM.TOTL.ZS", "SH.DYN.MORT", "EG.ELC.ACCS.ZS", "IT.NET.USER.ZS", "EN.GHG.ALL.MT.CE.AR5",
}

// Connector implements connectors.Connector for the World Bank.
type Connector struct {
	baseURL string
	client  *http.Client

	indicators *memo.Cache[string, *catalog]
	countries  *memo.Cache[string, []connectors.Option]
}

type catalog struct {
	items  []connectors.SearchItem
	source map[string]string // indicator id -> source id
}

// New creates a connector for the public API.
func New() *Connector { return NewWithBaseURL(DefaultBaseURL) }

// NewWithBaseURL creates a connector against another base URL (tests).
func NewWithBaseURL(baseURL string) *Connector {
	return &Connector{
		baseURL:    strings.TrimRight(baseURL, "/"),
		client:     &http.Client{Timeout: 60 * time.Second},
		indicators: memo.New[string, *catalog](24 * time.Hour),
		countries:  memo.New[string, []connectors.Option](24 * time.Hour),
	}
}

func (c *Connector) ID() string { return ID }

func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{
		ID:              ID,
		Name:            "World Bank",
		Description:     "World Bank indicators (GDP, population, health, education, energy, ...) for every country and region.",
		DocsURL:         "https://datahelpdesk.worldbank.org/knowledgebase/articles/889392",
		Semantics:       connectors.SemanticsGauge,
		CuriosityPrompt: "How does your country compare with its neighbours over the last 50 years?",
		Timeout:         60 * time.Second,
	}
}

func (c *Connector) ValidateConfig(connectors.ConnectorConfig) error { return nil }

func (c *Connector) HealthCheck(ctx context.Context) (connectors.Health, error) {
	var out json.RawMessage
	if err := c.get(ctx, "/country/CAN?format=json", &out); err != nil {
		return connectors.Health{Status: "error"}, err
	}
	return connectors.Health{Status: "ok", Message: "World Bank API is reachable"}, nil
}

func (c *Connector) DiscoverParameters(context.Context) []connectors.Parameter {
	return []connectors.Parameter{
		{Name: "indicator", Description: "Indicator code(s), comma-separated (max 5), e.g. SP.POP.TOTL.", Type: "string", Default: defaultIndicator, SupportsVariable: true},
		{Name: "countries", Description: "ISO3 country or group codes separated by ; or , (e.g. CAN;USA;WLD), or all.", Type: "string", Default: defaultCountries, SupportsVariable: true},
	}
}

func (c *Connector) DiscoverSeries(context.Context, connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	return nil, fmt.Errorf("use the indicator search in the query editor")
}

func (c *Connector) RecommendPanels([]*data.Frame) []connectors.PanelHint {
	return []connectors.PanelHint{
		{PanelID: "timeseries", Reason: "Compare countries over time"},
		{PanelID: "bargauge", Reason: "Rank countries on the latest value"},
	}
}

// get fetches a JSON API path. The API reports errors as HTTP 200 with a
// body like [{"message":[{"key":"Invalid value","value":"..."}]}].
func (c *Connector) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "open-observatory-grafana-datasource")
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("world bank: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("world bank: %w", err)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("world bank: HTTP %d", resp.StatusCode)
	}
	var apiErr []struct {
		Message []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		} `json:"message"`
	}
	if json.Unmarshal(body, &apiErr) == nil && len(apiErr) > 0 && len(apiErr[0].Message) > 0 {
		m := apiErr[0].Message[0]
		return fmt.Errorf("world bank: %s: %s", m.Key, m.Value)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode world bank response: %w", err)
	}
	return nil
}

type page struct {
	Page  int `json:"page"`
	Pages int `json:"pages"`
	Total int `json:"total"`
}

type observation struct {
	Indicator struct {
		ID    string `json:"id"`
		Value string `json:"value"`
	} `json:"indicator"`
	Country struct {
		ID    string `json:"id"`
		Value string `json:"value"`
	} `json:"country"`
	ISO3  string   `json:"countryiso3code"`
	Date  string   `json:"date"`
	Value *float64 `json:"value"`
	Unit  string   `json:"unit"`
}

// Query fetches each indicator for the countries over the time range's
// years, one frame per (indicator, country).
func (c *Connector) Query(ctx context.Context, p connectors.QueryParams, _ connectors.ConnectorConfig) ([]*data.Frame, error) {
	indicators := splitList(p.Params["indicator"], ",")
	if len(indicators) == 0 {
		indicators = []string{defaultIndicator}
	}
	if len(indicators) > maxIndicators {
		return nil, fmt.Errorf("at most %d indicators per query, got %d", maxIndicators, len(indicators))
	}
	countries := splitList(strings.ReplaceAll(p.Params["countries"], ",", ";"), ";")
	if len(countries) == 0 {
		countries = splitList(defaultCountries, ";")
	}
	for i, cc := range countries {
		countries[i] = strings.ToUpper(cc)
		if strings.EqualFold(cc, "all") {
			countries = []string{"all"}
			break
		}
	}

	from, to := 1960, time.Now().Year()
	if !p.TimeRange.From.IsZero() {
		from = p.TimeRange.From.Year()
	}
	if !p.TimeRange.To.IsZero() {
		to = p.TimeRange.To.Year()
	}

	sources := map[string]string{}
	if cat, err := c.catalog(ctx); err == nil {
		sources = cat.source
	}

	var out []*data.Frame
	var earliest, latest string
	matched := false
	for _, ind := range indicators {
		obs, err := c.observations(ctx, ind, countries, sources[ind], from, to)
		if err != nil {
			return nil, err
		}
		byCountry := map[string][]observation{}
		var order []string
		for _, o := range obs {
			if o.Value == nil {
				continue
			}
			matched = true
			if earliest == "" || o.Date < earliest {
				earliest = o.Date
			}
			if o.Date > latest {
				latest = o.Date
			}
			key := firstNonEmpty(o.ISO3, o.Country.ID)
			if _, ok := byCountry[key]; !ok {
				order = append(order, key)
			}
			byCountry[key] = append(byCountry[key], o)
		}
		sort.Strings(order)
		for _, key := range order {
			rows := byCountry[key]
			name := rows[0].Country.Value
			if len(indicators) > 1 {
				name += " · " + rows[0].Indicator.Value
			}
			b := frames.New(name, map[string]string{
				"country":   rows[0].Country.Value,
				"iso3":      key,
				"indicator": rows[0].Indicator.Value,
			})
			sort.Slice(rows, func(i, j int) bool { return rows[i].Date < rows[j].Date })
			n := 0
			for _, o := range rows {
				t, err := ParseDate(o.Date)
				if err != nil {
					continue
				}
				if (!p.TimeRange.From.IsZero() && t.Before(yearStart(p.TimeRange.From))) || (!p.TimeRange.To.IsZero() && t.After(p.TimeRange.To)) {
					continue
				}
				b.Append(t, *o.Value)
				n++
			}
			if n == 0 {
				continue
			}
			out = append(out, b.Done(frames.FrameMeta{
				Semantics:   connectors.SemanticsGauge,
				Unit:        rows[0].Unit,
				Source:      "World Bank",
				ConnectorID: ID,
				Parameter:   "indicator=" + ind,
			}))
		}
	}
	if len(out) == 0 {
		text := "No values for these countries in the selected years. Most indicators are yearly and lag a year or two; widen the range (e.g. Last 30 years)."
		if !matched {
			text = "The World Bank has no values for this indicator and these countries in the selected years. Most indicators are yearly and lag a year or two; try a wider range (e.g. Last 30 years) or other countries."
		}
		f := data.NewFrame("")
		f.SetMeta(&data.FrameMeta{Notices: []data.Notice{{Severity: data.NoticeSeverityInfo, Text: text}}})
		out = append(out, f)
	}
	return out, nil
}

// yearStart lets a range starting mid-year include that year's annual value.
func yearStart(t time.Time) time.Time { return time.Date(t.Year(), 1, 1, 0, 0, 0, 0, time.UTC) }

func (c *Connector) observations(ctx context.Context, indicator string, countries []string, source string, from, to int) ([]observation, error) {
	if source == "" || source == wdiSource {
		return c.fetch(ctx, indicator, countries, "", fmt.Sprintf("%d:%d", from, to))
	}
	// Other sources may be monthly or quarterly, and the API only returns
	// those rows for a range written the same way (2023M01:2026M12); try
	// months, then quarters, then years, keeping the first with values.
	var lastErr error
	for _, dates := range []string{
		fmt.Sprintf("%dM01:%dM12", from, to),
		fmt.Sprintf("%dQ1:%dQ4", from, to),
		fmt.Sprintf("%d:%d", from, to),
	} {
		obs, err := c.fetch(ctx, indicator, countries, source, dates)
		if err != nil {
			lastErr = err
			continue
		}
		for _, o := range obs {
			if o.Value != nil {
				return obs, nil
			}
		}
	}
	return nil, lastErr
}

func (c *Connector) fetch(ctx context.Context, indicator string, countries []string, source, dates string) ([]observation, error) {
	q := url.Values{"format": {"json"}, "per_page": {strconv.Itoa(perPage)}, "date": {dates}}
	if source != "" {
		q.Set("source", source)
	}
	escaped := make([]string, len(countries))
	for i, cc := range countries {
		escaped[i] = url.PathEscape(cc)
	}
	base := "/country/" + strings.Join(escaped, ";") + "/indicator/" + url.PathEscape(indicator) + "?"
	var all []observation
	for pg := 1; pg <= maxPages; pg++ {
		q.Set("page", strconv.Itoa(pg))
		var resp []json.RawMessage
		if err := c.get(ctx, base+q.Encode(), &resp); err != nil {
			return nil, err
		}
		if len(resp) < 2 {
			return all, nil // no data: the API omits the rows array
		}
		var meta page
		var rows []observation
		if err := json.Unmarshal(resp[0], &meta); err != nil {
			return nil, fmt.Errorf("decode world bank paging: %w", err)
		}
		if err := json.Unmarshal(resp[1], &rows); err != nil {
			return nil, fmt.Errorf("decode world bank rows: %w", err)
		}
		all = append(all, rows...)
		if meta.Page >= meta.Pages {
			return all, nil
		}
	}
	return all, nil
}

// ParseDate parses World Bank dates: 2024, 2024M03, 2024Q1.
func ParseDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if len(s) == 4 {
		y, err := strconv.Atoi(s)
		if err == nil {
			return time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC), nil
		}
	}
	if len(s) >= 6 && (s[4] == 'M' || s[4] == 'Q') {
		y, err1 := strconv.Atoi(s[:4])
		n, err2 := strconv.Atoi(s[5:])
		if err1 == nil && err2 == nil {
			if s[4] == 'Q' && n >= 1 && n <= 4 {
				return time.Date(y, time.Month(3*(n-1)+1), 1, 0, 0, 0, 0, time.UTC), nil
			}
			if s[4] == 'M' && n >= 1 && n <= 12 {
				return time.Date(y, time.Month(n), 1, 0, 0, 0, 0, time.UTC), nil
			}
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized world bank date %q", s)
}

func (c *Connector) catalog(ctx context.Context) (*catalog, error) {
	return c.indicators.Get("", func() (*catalog, error) {
		var resp []json.RawMessage
		if err := c.get(ctx, "/indicator?format=json&per_page=40000", &resp); err != nil {
			return nil, err
		}
		if len(resp) < 2 {
			return nil, fmt.Errorf("world bank returned no indicator list")
		}
		var rows []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Source struct {
				ID    string `json:"id"`
				Value string `json:"value"`
			} `json:"source"`
		}
		if err := json.Unmarshal(resp[1], &rows); err != nil {
			return nil, fmt.Errorf("decode world bank indicators: %w", err)
		}
		cat := &catalog{source: make(map[string]string, len(rows))}
		for _, r := range rows {
			cat.source[r.ID] = r.Source.ID
			rank := 0
			if r.Source.ID == wdiSource {
				rank = 1000 // the headline World Development Indicators first
			}
			rank -= len(r.Name)
			cat.items = append(cat.items, connectors.SearchItem{
				Option: connectors.Option{Value: r.ID, Label: r.Name, Description: r.ID + " · " + strings.TrimSpace(r.Source.Value)},
				Text:   r.ID + " " + r.Name + " " + r.Source.Value,
				Rank:   rank,
			})
		}
		return cat, nil
	})
}

// SearchIndicators finds indicators whose code, name or source contains
// every word of q. An empty q returns popular indicators.
func (c *Connector) SearchIndicators(ctx context.Context, q string) ([]connectors.Option, error) {
	cat, err := c.catalog(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(q) == "" {
		byID := make(map[string]connectors.Option, len(cat.items))
		for _, it := range cat.items {
			byID[it.Value] = it.Option
		}
		var out []connectors.Option
		for _, id := range popular {
			if o, ok := byID[id]; ok {
				out = append(out, o)
			}
		}
		return out, nil
	}
	return connectors.Search(cat.items, q, searchLimit), nil
}

// Countries lists economies and groups as picker options; groups (regions,
// income levels, the world) carry Description "group".
func (c *Connector) Countries(ctx context.Context) ([]connectors.Option, error) {
	return c.countries.Get("", func() ([]connectors.Option, error) {
		var resp []json.RawMessage
		if err := c.get(ctx, "/country?format=json&per_page=400", &resp); err != nil {
			return nil, err
		}
		if len(resp) < 2 {
			return nil, fmt.Errorf("world bank returned no country list")
		}
		var rows []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Region struct {
				Value string `json:"value"`
			} `json:"region"`
		}
		if err := json.Unmarshal(resp[1], &rows); err != nil {
			return nil, fmt.Errorf("decode world bank countries: %w", err)
		}
		out := make([]connectors.Option, 0, len(rows))
		for _, r := range rows {
			desc := strings.TrimSpace(r.Region.Value)
			if desc == "Aggregates" {
				desc = "group"
			}
			out = append(out, connectors.Option{Value: r.ID, Label: r.Name, Description: desc})
		}
		sort.SliceStable(out, func(i, j int) bool {
			gi, gj := out[i].Description == "group", out[j].Description == "group"
			if gi != gj {
				return !gi
			}
			return out[i].Label < out[j].Label
		})
		return out, nil
	})
}

func splitList(s, sep string) []string {
	var out []string
	for _, part := range strings.Split(s, sep) {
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
