// Package datacommons implements a connector for Google Data Commons
// (datacommons.org): public statistics from many sources, normalized into
// one schema of statistical variables observed for places, served by the
// REST v2 observation API (https://docs.datacommons.org/api/rest/v2/observation).
package datacommons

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
)

// ID is the registry id of the Data Commons connector.
const ID = "datacommons"

// DefaultBaseURL is the public Data Commons API.
const DefaultBaseURL = "https://api.datacommons.org"

// SecureKey is the secureJsonData field holding the Data Commons API key.
const SecureKey = "dataCommonsApiKey"

const (
	defaultVariable = "Count_Person"
	defaultPlaces   = "country/USA"
	maxVariables    = 5
	maxSeries       = 100
	maxSeriesEach   = 500 // one measure across every place of a type ("each")
)

// Connector implements connectors.Connector for Data Commons.
type Connector struct {
	baseURL string // api.datacommons.org (keyed)
	site    string // datacommons.org website backend (keyless browse calls)
	client  *http.Client
	browse  *browseCaches
}

// New creates a connector for the public Data Commons API.
func New() *Connector { return NewWithBaseURL(DefaultBaseURL) }

// NewWithBaseURL creates a connector against another base URL (tests, or a
// custom Data Commons instance).
func NewWithBaseURL(baseURL string) *Connector { return NewWithURLs(baseURL, DefaultSiteURL) }

// NewWithURLs creates a connector against other API and website base URLs (tests).
func NewWithURLs(apiURL, siteURL string) *Connector {
	return &Connector{
		baseURL: strings.TrimRight(apiURL, "/"),
		site:    strings.TrimRight(siteURL, "/"),
		client:  &http.Client{Timeout: 15 * time.Second},
		browse:  newBrowseCaches(),
	}
}

func (c *Connector) ID() string { return ID }

func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{
		ID:              ID,
		Name:            "Google Data Commons",
		Description:     "Public statistics (population, economy, health, climate, ...) from datacommons.org, by variable and place.",
		DocsURL:         "https://docs.datacommons.org/api/rest/v2/observation",
		Semantics:       connectors.SemanticsGauge,
		CuriosityPrompt: "How does your place compare with the rest of the world?",
		Timeout:         15 * time.Second,
	}
}

// ValidateConfig requires the Data Commons API key.
func (c *Connector) ValidateConfig(cfg connectors.ConnectorConfig) error {
	if cfg.SecureJSONData[SecureKey] == "" {
		return errMissingKey
	}
	return nil
}

var errMissingKey = fmt.Errorf("the Data Commons API key is not set; get a free key at apikeys.datacommons.org and add it on the datasource config page")

// HealthCheck checks the API is reachable. It has no access to the API key,
// so a 401/403 still counts as reachable.
func (c *Connector) HealthCheck(ctx context.Context) (connectors.Health, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v2/observation?date=LATEST&variable.dcids=Count_Person&entity.dcids=country/USA", nil)
	if err != nil {
		return connectors.Health{Status: "error"}, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return connectors.Health{Status: "error"}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return connectors.Health{Status: "error"}, fmt.Errorf("data commons: HTTP %d", resp.StatusCode)
	}
	return connectors.Health{Status: "ok", Message: "Data Commons is reachable; queries need an API key"}, nil
}

func (c *Connector) DiscoverParameters(context.Context) []connectors.Parameter {
	return []connectors.Parameter{
		{
			Name:             "variable",
			Description:      "Statistical variable DCID(s), comma-separated (max 5), e.g. Count_Person, UnemploymentRate_Person.",
			Type:             "string",
			Default:          defaultVariable,
			SupportsVariable: true,
		},
		{
			Name: "places",
			Description: "Place DCIDs, comma-separated (e.g. country/USA, geoId/06), or a relation expression " +
				"such as geoId/06<-containedInPlace+{typeOf:County}.",
			Type:             "string",
			Default:          defaultPlaces,
			SupportsVariable: true,
		},
	}
}

func (c *Connector) DiscoverSeries(ctx context.Context, p connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	return nil, fmt.Errorf("data commons series depend on the chosen variable and places; run a query instead")
}

func (c *Connector) RecommendPanels([]*data.Frame) []connectors.PanelHint {
	return []connectors.PanelHint{
		{PanelID: "timeseries", Reason: "Compare a statistic across places over time"},
		{PanelID: "bargauge", Reason: "Rank places by their latest value"},
		{PanelID: "table", Reason: "Inspect values with their source dataset"},
	}
}

// observationResponse is the subset of the v2 observation response we use.
type observationResponse struct {
	ByVariable map[string]struct {
		ByEntity map[string]struct {
			OrderedFacets []struct {
				FacetID      string `json:"facetId"`
				EarliestDate string `json:"earliestDate"`
				LatestDate   string `json:"latestDate"`
				Observations []struct {
					Date  string    `json:"date"`
					Value flexFloat `json:"value"`
				} `json:"observations"`
			} `json:"orderedFacets"`
		} `json:"byEntity"`
	} `json:"byVariable"`
	Facets map[string]facetInfo `json:"facets"`
}

// facetInfo describes one source (facet). The live API sends provenanceId
// rather than the importName the docs show, so sourceName handles both.
type facetInfo struct {
	ImportName        string `json:"importName"`
	ProvenanceID      string `json:"provenanceId"`
	ProvenanceURL     string `json:"provenanceUrl"`
	ObservationPeriod string `json:"observationPeriod"`
	Unit              string `json:"unit"`
}

// sourceName is a short human name for the facet's dataset.
func (f facetInfo) sourceName() string {
	switch {
	case f.ImportName != "":
		return f.ImportName
	case f.ProvenanceID != "":
		return strings.TrimPrefix(f.ProvenanceID, "dc/base/")
	case f.ProvenanceURL != "":
		if u, err := url.Parse(f.ProvenanceURL); err == nil && u.Host != "" {
			return u.Host
		}
	}
	return ""
}

// flexFloat accepts a JSON number or a numeric string.
type flexFloat float64

func (f *flexFloat) UnmarshalJSON(b []byte) error {
	var n float64
	if err := json.Unmarshal(b, &n); err == nil {
		*f = flexFloat(n)
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("observation value %s is neither a number nor a string", b)
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("observation value %q is not numeric", s)
	}
	*f = flexFloat(n)
	return nil
}

// Query fetches every observation for the variables and places, keeps the
// top-ranked source (facet) per series, and returns one frame per
// (variable, place) limited to the query's time range.
func (c *Connector) Query(ctx context.Context, p connectors.QueryParams, cfg connectors.ConnectorConfig) ([]*data.Frame, error) {
	key := cfg.SecureJSONData[SecureKey]
	if key == "" {
		return nil, errMissingKey
	}

	variables := splitList(p.Params["variable"])
	if len(variables) == 0 {
		variables = []string{defaultVariable}
	}
	if len(variables) > maxVariables {
		return nil, fmt.Errorf("at most %d variables per query, got %d", maxVariables, len(variables))
	}
	limit := maxSeries
	if strings.TrimSpace(p.Params["each"]) != "" && len(variables) == 1 {
		limit = maxSeriesEach
	}

	q := url.Values{}
	q.Set("date", "") // all dates; filtered to the time range below
	for _, v := range variables {
		q.Add("variable.dcids", v)
	}
	dcids, expression := entitiesFor(p.Params)
	if expression != "" {
		q.Set("entity.expression", expression)
	} else {
		if len(dcids)*len(variables) > limit {
			return nil, fmt.Errorf("too many series (%d places x %d variables); the limit is %d", len(dcids), len(variables), limit)
		}
		for _, e := range dcids {
			q.Add("entity.dcids", e)
		}
	}
	for _, s := range []string{"date", "value", "variable", "entity", "facet"} {
		q.Add("select", s)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v2/observation?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-API-Key", key)
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("data commons request: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("data commons rejected the API key (HTTP %d); check the Data Commons key on the datasource config page: check you pasted the Key, not the Secret", resp.StatusCode)
	case resp.StatusCode >= 400:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("data commons: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	var doc observationResponse
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode data commons response: %w", err)
	}
	return buildFrames(doc, variables, p.TimeRange, c.Names(ctx, frameDCIDs(doc, variables), key), limit)
}

// entitiesFor turns the query's places into DCIDs or an entity expression.
// The tree editor's place (+ each child type) supersedes the legacy places
// list, which may itself be an expression.
func entitiesFor(p map[string]string) (dcids []string, expression string) {
	if place := strings.TrimSpace(p["place"]); place != "" {
		if each := strings.TrimSpace(p["each"]); each != "" {
			return nil, place + "<-containedInPlace+{typeOf:" + each + "}"
		}
		return []string{place}, ""
	}
	places := strings.TrimSpace(p["places"])
	if places == "" {
		places = defaultPlaces
	}
	if isExpression(places) {
		return nil, places
	}
	return splitList(places), ""
}

// frameDCIDs lists the variables and places in a response, for naming.
func frameDCIDs(doc observationResponse, variables []string) []string {
	out := append([]string(nil), variables...)
	seen := map[string]bool{}
	for _, v := range variables {
		for e := range doc.ByVariable[v].ByEntity {
			if !seen[e] {
				seen[e] = true
				out = append(out, e)
			}
		}
	}
	return out
}

func buildFrames(doc observationResponse, variables []string, tr data.TimeRange, names map[string]string, limit int) ([]*data.Frame, error) {
	name := func(dcid string) string {
		if n := names[dcid]; n != "" {
			return n
		}
		return dcid
	}
	var out []*data.Frame
	series := 0
	var earliest, latest string // data span across all series, for the no-data notice

	for _, variable := range variables {
		byEntity := doc.ByVariable[variable].ByEntity
		entities := make([]string, 0, len(byEntity))
		for e := range byEntity {
			entities = append(entities, e)
		}
		sort.Strings(entities)

		for _, entity := range entities {
			facets := byEntity[entity].OrderedFacets
			if len(facets) == 0 {
				continue
			}
			series++
			if series > limit {
				return nil, fmt.Errorf("query matched more than %d series; narrow the places or variables", limit)
			}
			// Data Commons orders facets best-first; use the top-ranked source.
			top := facets[0]
			facet := doc.Facets[top.FacetID]
			if earliest == "" || (top.EarliestDate != "" && top.EarliestDate < earliest) {
				earliest = top.EarliestDate
			}
			if top.LatestDate > latest {
				latest = top.LatestDate
			}

			type point struct {
				t time.Time
				v float64
			}
			points := make([]point, 0, len(top.Observations))
			for _, o := range top.Observations {
				t, err := parseDate(o.Date)
				if err != nil {
					return nil, fmt.Errorf("%s for %s: %w", variable, entity, err)
				}
				if (!tr.From.IsZero() && t.Before(tr.From)) || (!tr.To.IsZero() && t.After(tr.To)) {
					continue
				}
				points = append(points, point{t, float64(o.Value)})
			}
			if len(points) == 0 {
				continue
			}
			sort.Slice(points, func(i, j int) bool { return points[i].t.Before(points[j].t) })

			labels := map[string]string{
				"variable": name(variable), "place": name(entity),
				"variable_dcid": variable, "place_dcid": entity,
			}
			// Sources differ in cadence (e.g. monthly vs yearly deaths); say which.
			if facet.ObservationPeriod != "" {
				labels["period"] = facet.ObservationPeriod
			}
			b := frames.New(name(entity)+" · "+name(variable), labels)
			for _, pt := range points {
				b.Append(pt.t, pt.v)
			}
			out = append(out, b.Done(frames.FrameMeta{
				Semantics:   connectors.SemanticsGauge,
				Unit:        facet.Unit,
				Source:      facet.sourceName(),
				ConnectorID: ID,
				Parameter:   "variable=" + variable,
			}))
		}
	}

	if len(out) == 0 && series > 0 {
		// The data exists but not in this range: most series are yearly, so
		// Grafana's default "Last 6 hours" shows nothing. Say so.
		f := data.NewFrame("")
		f.SetMeta(&data.FrameMeta{Notices: []data.Notice{{
			Severity: data.NoticeSeverityInfo,
			Text:     fmt.Sprintf("No observations in the selected time range; this data runs from %s to %s. Widen the range (e.g. Last 30 years).", earliest, latest),
		}}})
		out = append(out, f)
	}
	return out, nil
}

// parseDate parses the ISO-8601 dates Data Commons uses: YYYY, YYYY-MM,
// YYYY-MM-DD, or a full date-time.
func parseDate(s string) (time.Time, error) {
	for _, layout := range []string{"2006", "2006-01", "2006-01-02", time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized observation date %q", s)
}

func isExpression(s string) bool {
	return strings.Contains(s, "<-") || strings.Contains(s, "->")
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
