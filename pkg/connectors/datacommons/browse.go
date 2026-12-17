package datacommons

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/srclosson/open-observatory-datasource/pkg/memo"
)

// DefaultSiteURL is the datacommons.org website. Its backend serves the
// topic tree with per-place availability, place children and names, and
// measure search, without a key. It is undocumented, so every use has a
// fallback or degrades gracefully; the API key is never sent to it.
const DefaultSiteURL = "https://datacommons.org"

const (
	rootGroup   = "dc/g/Root"
	browseTTL   = 24 * time.Hour
	searchLimit = 20
)

// TopicNode is a group or a measure (statistical variable) in the topic tree.
type TopicNode struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"` // measures underneath; -1 = unknown (fallback)
}

// TopicLevel is one level of the tree: a group's child groups and measures.
type TopicLevel struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Groups   []TopicNode `json:"groups"`
	Measures []TopicNode `json:"measures"`
	Filtered bool        `json:"filtered"` // availability for the places was applied
}

// ChildType is a kind of place found inside another (e.g. State in a country).
type ChildType struct {
	Type  string `json:"value"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

// Candidate child types, probed in order.
var (
	worldChildTypes = []ChildType{{Type: "Continent", Label: "Continent"}, {Type: "Country", Label: "Country"}}
	placeChildTypes = []ChildType{
		{Type: "State", Label: "State"},
		{Type: "AdministrativeArea1", Label: "State / province"},
		{Type: "County", Label: "County"},
		{Type: "AdministrativeArea2", Label: "County / district"},
		{Type: "City", Label: "City"},
	}
)

// browseCaches hold the website/fallback answers; all change at most daily.
type browseCaches struct {
	topics   *memo.Cache[string, TopicLevel]
	children *memo.Cache[string, []string]
	searches *memo.Cache[string, []TopicNode]

	mu    sync.Mutex
	names map[string]cachedName
}

type cachedName struct {
	name string
	at   time.Time
}

func newBrowseCaches() *browseCaches {
	return &browseCaches{
		topics:   memo.New[string, TopicLevel](browseTTL),
		children: memo.New[string, []string](browseTTL),
		searches: memo.New[string, []TopicNode](browseTTL),
		names:    map[string]cachedName{},
	}
}

// Topic returns one level of the topic tree under group (empty = the root),
// keeping only branches with data for places when the website can tell.
// When the website fails and key is set, the official API's tree is used,
// unfiltered and without counts.
func (c *Connector) Topic(ctx context.Context, group string, places []string, key string) (TopicLevel, error) {
	if group == "" {
		group = rootGroup
	}
	sorted := append([]string(nil), places...)
	sort.Strings(sorted)
	return c.browse.topics.Get(group+"|"+strings.Join(sorted, ","), func() (TopicLevel, error) {
		level, err := c.siteTopic(ctx, group, places)
		if err == nil {
			return level, nil
		}
		if key == "" {
			return TopicLevel{}, fmt.Errorf("the topic list is unavailable (%v); add the Data Commons key in the datasource settings to use the official one", err)
		}
		return c.apiTopic(ctx, group, key)
	})
}

func (c *Connector) siteTopic(ctx context.Context, group string, places []string) (TopicLevel, error) {
	if len(places) == 0 {
		places = []string{"Earth"}
	}
	body := map[string]any{"dcid": group, "entities": places, "numEntitiesExistence": 1}
	var doc struct {
		AbsoluteName       *string `json:"absoluteName"`
		ChildStatVarGroups []struct {
			ID    string `json:"id"`
			Name  string `json:"displayName"`
			Count *int   `json:"descendentStatVarCount"`
		} `json:"childStatVarGroups"`
		ChildStatVars []struct {
			ID   string `json:"id"`
			Name string `json:"displayName"`
		} `json:"childStatVars"`
	}
	if err := c.sitePost(ctx, "/api/variable-group/info", body, &doc); err != nil {
		return TopicLevel{}, err
	}
	if doc.AbsoluteName == nil && doc.ChildStatVarGroups == nil && doc.ChildStatVars == nil {
		return TopicLevel{}, fmt.Errorf("unexpected topic response")
	}
	level := TopicLevel{ID: group, Filtered: true, Groups: []TopicNode{}, Measures: []TopicNode{}}
	if doc.AbsoluteName != nil {
		level.Name = *doc.AbsoluteName
	}
	for _, g := range doc.ChildStatVarGroups {
		if g.Count != nil && *g.Count > 0 {
			level.Groups = append(level.Groups, TopicNode{ID: g.ID, Name: g.Name, Count: *g.Count})
		}
	}
	for _, v := range doc.ChildStatVars {
		level.Measures = append(level.Measures, TopicNode{ID: v.ID, Name: v.Name})
	}
	level.Measures = c.withData(ctx, level.Measures, places)
	sortNodes(level.Groups)
	sortNodes(level.Measures)
	return level, nil
}

// withData keeps the measures with observations for at least one of places.
// If the website cannot say, all are kept: unknown is not "no data".
func (c *Connector) withData(ctx context.Context, measures []TopicNode, places []string) []TopicNode {
	if len(measures) == 0 {
		return measures
	}
	ids := make([]string, len(measures))
	for i, m := range measures {
		ids[i] = m.ID
	}
	var has map[string]map[string]bool
	if err := c.sitePost(ctx, "/api/observation/existence", map[string]any{"entities": places, "variables": ids}, &has); err != nil {
		return measures
	}
	out := make([]TopicNode, 0, len(measures))
	for _, m := range measures {
		for _, ok := range has[m.ID] {
			if ok {
				out = append(out, m)
				break
			}
		}
	}
	return out
}

func (c *Connector) apiTopic(ctx context.Context, group, key string) (TopicLevel, error) {
	level := TopicLevel{ID: group, Groups: []TopicNode{}, Measures: []TopicNode{}}
	var err error
	if level.Groups, err = c.arcNodes(ctx, group, "<-specializationOf", key); err != nil {
		return TopicLevel{}, err
	}
	if level.Measures, err = c.arcNodes(ctx, group, "<-memberOf", key); err != nil {
		return TopicLevel{}, err
	}
	level.Name = c.Names(ctx, []string{group}, key)[group]
	return level, nil
}

// arcNodes lists the nodes on one arc of node via the official v2 node API.
func (c *Connector) arcNodes(ctx context.Context, node, property, key string) ([]TopicNode, error) {
	var doc struct {
		Data map[string]struct {
			Arcs map[string]struct {
				Nodes []struct {
					DCID string `json:"dcid"`
					Name string `json:"name"`
				} `json:"nodes"`
			} `json:"arcs"`
		} `json:"data"`
	}
	q := url.Values{"nodes": {node}, "property": {property}}
	if err := c.getJSON(ctx, "/v2/node?"+q.Encode(), key, &doc); err != nil {
		return nil, err
	}
	out := []TopicNode{}
	for _, arc := range doc.Data[node].Arcs {
		for _, n := range arc.Nodes {
			name := n.Name
			if name == "" {
				name = n.DCID
			}
			out = append(out, TopicNode{ID: n.DCID, Name: name, Count: -1})
		}
	}
	sortNodes(out)
	return out, nil
}

// Children lists the places of placeType inside place.
func (c *Connector) Children(ctx context.Context, place, placeType string) ([]string, error) {
	return c.browse.children.Get(place+"|"+placeType, func() ([]string, error) {
		var doc map[string][]string
		q := url.Values{"dcids": {place}, "descendentType": {placeType}}
		if err := c.siteGet(ctx, "/api/place/descendent?"+q.Encode(), &doc); err != nil {
			return nil, err
		}
		out := doc[place]
		if out == nil {
			out = []string{}
		}
		return out, nil
	})
}

// ChildTypes lists the kinds of place inside place that have members.
func (c *Connector) ChildTypes(ctx context.Context, place string) ([]ChildType, error) {
	candidates := placeChildTypes
	if place == "Earth" {
		candidates = worldChildTypes
	}
	out := []ChildType{}
	var firstErr error
	for _, ct := range candidates {
		kids, err := c.Children(ctx, place, ct.Type)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if len(kids) > 0 {
			ct.Count = len(kids)
			out = append(out, ct)
		}
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// Names maps DCIDs (places or variables) to display names: the official API
// when key is set, else the website (places only). Missing names are left
// out; failures return what is known, never an error.
func (c *Connector) Names(ctx context.Context, dcids []string, key string) map[string]string {
	out := map[string]string{}
	var missing []string
	now := time.Now()
	c.browse.mu.Lock()
	for _, d := range dcids {
		if e, ok := c.browse.names[d]; ok && now.Sub(e.at) < browseTTL {
			out[d] = e.name
		} else if d != "" {
			missing = append(missing, d)
		}
	}
	c.browse.mu.Unlock()
	if len(missing) == 0 {
		return out
	}
	found := map[string]string{}
	if key != "" {
		var doc struct {
			Data map[string]struct {
				Arcs map[string]struct {
					Nodes []struct {
						Value string `json:"value"`
					} `json:"nodes"`
				} `json:"arcs"`
			} `json:"data"`
		}
		q := url.Values{"property": {"->name"}}
		for _, d := range missing {
			q.Add("nodes", d)
		}
		if err := c.getJSON(ctx, "/v2/node?"+q.Encode(), key, &doc); err == nil {
			for d, n := range doc.Data {
				if v := n.Arcs["name"].Nodes; len(v) > 0 && v[0].Value != "" {
					found[d] = v[0].Value
				}
			}
		}
	} else {
		q := url.Values{}
		for _, d := range missing {
			q.Add("dcids", d)
		}
		var doc map[string]string
		if err := c.siteGet(ctx, "/api/place/name?"+q.Encode(), &doc); err == nil {
			for d, n := range doc {
				if n != "" {
					found[d] = n
				}
			}
		}
	}
	c.browse.mu.Lock()
	for d, n := range found {
		out[d] = n
		c.browse.names[d] = cachedName{n, now}
	}
	c.browse.mu.Unlock()
	return out
}

// SearchMeasures finds measures by name, ranked for places.
func (c *Connector) SearchMeasures(ctx context.Context, q string, places []string) ([]TopicNode, error) {
	q = strings.TrimSpace(q)
	if len([]rune(q)) < 2 {
		return []TopicNode{}, nil
	}
	return c.browse.searches.Get(strings.ToLower(q)+"|"+strings.Join(places, ","), func() ([]TopicNode, error) {
		v := url.Values{"query": {q}, "limit": {fmt.Sprint(searchLimit)}}
		if len(places) > 0 {
			v.Set("places", strings.Join(places, ","))
		}
		var doc struct {
			StatVars []struct {
				Name string `json:"name"`
				DCID string `json:"dcid"`
			} `json:"statVars"`
		}
		if err := c.siteGet(ctx, "/api/stats/stat-var-search?"+v.Encode(), &doc); err != nil {
			return nil, err
		}
		out := make([]TopicNode, 0, len(doc.StatVars))
		for _, s := range doc.StatVars {
			out = append(out, TopicNode{ID: s.DCID, Name: s.Name})
		}
		return out, nil
	})
}

func sortNodes(n []TopicNode) {
	sort.SliceStable(n, func(i, j int) bool { return strings.ToLower(n[i].Name) < strings.ToLower(n[j].Name) })
}

// siteGet and sitePost call the website backend, never with the API key.
func (c *Connector) siteGet(ctx context.Context, path string, v any) error {
	return c.siteDo(ctx, http.MethodGet, path, nil, v)
}

func (c *Connector) sitePost(ctx context.Context, path string, body, v any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.siteDo(ctx, http.MethodPost, path, b, v)
}

func (c *Connector) siteDo(ctx context.Context, method, path string, body []byte, v any) error {
	var rd *bytes.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	var req *http.Request
	var err error
	if rd != nil {
		req, err = http.NewRequestWithContext(ctx, method, c.site+path, rd)
	} else {
		req, err = http.NewRequestWithContext(ctx, method, c.site+path, nil)
	}
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("datacommons.org: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("datacommons.org: HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf("datacommons.org: unexpected response: %w", err)
	}
	return nil
}
