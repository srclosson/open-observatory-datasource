// Package ckan browses open-data catalogs that run CKAN (the Government of
// Canada, Alberta, BC, Ontario, Québec, Toronto, Montréal, data.gov and many
// more). It finds datasets and their CSV/JSON files; the chosen file is then
// read with the generic connector's detection, so queries carry a generic
// spec and are run by the generic connector.
package ckan

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/generic"
	"github.com/srclosson/open-observatory-datasource/pkg/netguard"
)

// ID is the registry id of the CKAN catalog connector.
const ID = "ckan"

const (
	searchRows = 25
	// DatastoreLimit caps rows read through CKAN's datastore API (CKAN's own
	// maximum is 32,000); the newest rows are read, see Resource.URL.
	DatastoreLimit = 10000
)

// usableFormats are the file formats the generic connector can read.
var usableFormats = map[string]bool{"CSV": true, "JSON": true, "GEOJSON": true}

// Connector implements connectors.Connector for CKAN catalogs.
type Connector struct {
	client  *http.Client
	generic *generic.Connector
}

// New creates a connector whose requests are guarded against internal addresses,
// since the catalog URL can be any CKAN site the user types.
func New() *Connector {
	return NewWithClient(netguard.NewClient(45*time.Second), generic.New()) // some catalogs take ~30s to search
}

// NewWithClient creates a connector with a given HTTP client and generic connector (tests).
func NewWithClient(client *http.Client, g *generic.Connector) *Connector {
	return &Connector{client: client, generic: g}
}

func (c *Connector) ID() string { return ID }

func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{
		ID:          ID,
		Name:        "Open data catalogs (CKAN)",
		Description: "Search government open-data catalogs (Canada, provinces, cities, data.gov, ...) and chart a CSV or JSON file.",
		DocsURL:     "https://docs.ckan.org/en/latest/api/",
		Semantics:   connectors.SemanticsGauge,
		Timeout:     20 * time.Second,
	}
}

func (c *Connector) ValidateConfig(connectors.ConnectorConfig) error { return nil }

func (c *Connector) HealthCheck(context.Context) (connectors.Health, error) {
	return connectors.Health{Status: "ok", Message: "Catalogs are checked when searched"}, nil
}

func (c *Connector) DiscoverParameters(context.Context) []connectors.Parameter {
	return []connectors.Parameter{
		{Name: "portal", Description: "CKAN catalog base URL, e.g. https://open.canada.ca/data", Type: "string"},
		{Name: "dataset", Description: "Dataset id (display only; the file is in the spec)", Type: "string"},
	}
}

func (c *Connector) DiscoverSeries(context.Context, connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	return nil, fmt.Errorf("pick a dataset in the query editor")
}

func (c *Connector) RecommendPanels([]*data.Frame) []connectors.PanelHint {
	return []connectors.PanelHint{{PanelID: "timeseries", Reason: "Chart the dataset's values over time"}}
}

// Query runs the file chosen in the editor, described by its generic spec.
func (c *Connector) Query(ctx context.Context, p connectors.QueryParams, cfg connectors.ConnectorConfig) ([]*data.Frame, error) {
	if strings.TrimSpace(p.Params["spec"]) == "" {
		return nil, fmt.Errorf("pick a catalog, dataset and file in the query editor")
	}
	return c.generic.Query(ctx, p, cfg)
}

// Dataset is a search hit with the files the generic connector can read.
type Dataset struct {
	ID           string     `json:"id"`
	Title        string     `json:"title"`
	Organization string     `json:"organization,omitempty"`
	Resources    []Resource `json:"resources"`
}

// Resource is one readable file of a dataset.
type Resource struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Format string `json:"format"`
	// URL is what the generic connector fetches: the CKAN datastore API when
	// the file is loaded into it (queryable JSON), otherwise the file itself.
	URL       string `json:"url"`
	Datastore bool   `json:"datastore"`
}

type wireResource struct {
	ID             string          `json:"id"`
	Name           json.RawMessage `json:"name"`
	NameTranslated json.RawMessage `json:"name_translated"`
	Format         string          `json:"format"`
	URL            string          `json:"url"`
	Datastore      flexBool        `json:"datastore_active"`
	Language       json.RawMessage `json:"language"`
}

// flexBool accepts true/false and the "true"/"False" strings some catalogs send.
type flexBool bool

func (b *flexBool) UnmarshalJSON(raw []byte) error {
	*b = flexBool(strings.EqualFold(strings.Trim(string(raw), `"`), "true"))
	return nil
}

type wirePackage struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Title           json.RawMessage `json:"title"`
	TitleTranslated json.RawMessage `json:"title_translated"`
	Organization    *struct {
		Title json.RawMessage `json:"title"`
	} `json:"organization"`
	Resources []wireResource `json:"resources"`
}

// formatFilter asks CKAN (Solr) for datasets with a CSV or JSON file, so the
// first page isn't mostly PDFs and web pages.
const formatFilter = "res_format:(CSV OR csv OR JSON OR json OR GeoJSON OR GEOJSON OR geojson)"

// Search runs a CKAN package_search on the portal and keeps datasets that
// have at least one readable file. Catalogs that reject the format filter
// are searched without it.
func (c *Connector) Search(ctx context.Context, portal, q string) ([]Dataset, error) {
	base, err := portalURL(portal)
	if err != nil {
		return nil, err
	}
	ds, err := c.search(ctx, base, q, formatFilter)
	if err != nil || len(ds) == 0 {
		// Some catalogs reject the filter, or name formats so it never
		// matches (EU file-type URIs); filter the plain results instead.
		if plain, err2 := c.search(ctx, base, q, ""); err2 == nil {
			return plain, nil
		}
	}
	return ds, err
}

func (c *Connector) search(ctx context.Context, base, q, fq string) ([]Dataset, error) {
	v := url.Values{"q": {q}, "rows": {fmt.Sprint(searchRows)}}
	if fq != "" {
		v.Set("fq", fq)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/3/action/package_search?"+v.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "open-observatory-grafana-datasource")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("search %s: %w", base, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return nil, fmt.Errorf("search %s: %w", base, err)
	}
	var out struct {
		Success bool `json:"success"`
		Result  struct {
			Results []wirePackage `json:"results"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil || (!out.Success && out.Error == nil) {
		detail := ""
		if err != nil {
			detail = ": " + err.Error()
		}
		return nil, fmt.Errorf("%s doesn't look like a CKAN catalog (HTTP %d%s); expected a URL whose /api/3/action/package_search works", base, resp.StatusCode, detail)
	}
	if !out.Success {
		return nil, fmt.Errorf("catalog search failed: %s", out.Error.Message)
	}

	datasets := make([]Dataset, 0, len(out.Result.Results))
	for _, p := range out.Result.Results {
		d := Dataset{ID: p.ID, Title: firstNonEmpty(text(p.TitleTranslated), text(p.Title), p.Name)}
		if p.Organization != nil {
			d.Organization = text(p.Organization.Title)
		}
		d.Resources = usableResources(base, p.Resources)
		if len(d.Resources) > 0 {
			datasets = append(datasets, d)
		}
	}
	return datasets, nil
}

func usableResources(base string, rs []wireResource) []Resource {
	// Bilingual catalogs list each file twice; drop French-only copies when
	// the dataset also has English ones (French-only catalogs keep theirs).
	hasEnglish := false
	for _, r := range rs {
		if hasLang(r.Language, "en") {
			hasEnglish = true
		}
	}
	var out []Resource
	for _, r := range rs {
		format := normalizeFormat(r.Format)
		if !bool(r.Datastore) && !usableFormats[format] {
			continue
		}
		if hasEnglish && !hasLang(r.Language, "en") && len(r.Language) > 0 && string(r.Language) != "null" {
			continue
		}
		res := Resource{
			ID:        r.ID,
			Name:      firstNonEmpty(text(r.NameTranslated), text(r.Name), r.ID),
			Format:    format,
			Datastore: bool(r.Datastore),
		}
		if res.Datastore {
			res.URL = fmt.Sprintf("%s/api/3/action/datastore_search?resource_id=%s&limit=%d&sort=_id%%20desc", base, url.QueryEscape(r.ID), DatastoreLimit)
		} else if u, err := url.Parse(r.URL); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
			res.URL = r.URL
		} else {
			continue
		}
		out = append(out, res)
	}
	return out
}

// normalizeFormat reads "CSV", "csv", ".csv" and EU vocabulary URIs such as
// http://publications.europa.eu/resource/authority/file-type/CSV alike.
func normalizeFormat(f string) string {
	f = strings.TrimSpace(f)
	if i := strings.LastIndex(f, "/"); i >= 0 {
		f = f[i+1:]
	}
	return strings.ToUpper(strings.TrimPrefix(f, "."))
}

func portalURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	raw = strings.TrimSuffix(raw, "/api/3/action")
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("catalog URL %q must be an absolute http(s) URL, e.g. https://open.canada.ca/data", raw)
	}
	return raw, nil
}

// text reads a CKAN text field: a plain string or a translation map
// ({"en": ..., "fr": ...}), preferring English.
func text(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var m map[string]string
	if json.Unmarshal(raw, &m) == nil {
		if m["en"] != "" {
			return m["en"]
		}
		for _, k := range []string{"fr", "fr-t-en"} {
			if m[k] != "" {
				return m[k]
			}
		}
		for _, v := range m {
			return v
		}
	}
	return ""
}

// hasLang reports whether a CKAN language field (string or list) includes lang.
func hasLang(raw json.RawMessage, lang string) bool {
	var list []string
	if json.Unmarshal(raw, &list) != nil {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return false
		}
		list = []string{s}
	}
	for _, l := range list {
		if strings.EqualFold(l, lang) {
			return true
		}
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
