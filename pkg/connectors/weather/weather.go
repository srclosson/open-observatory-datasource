// Package weather routes weather queries to the NWS, Environment Canada or
// CWOP connector from the station, so one dashboard variable can hold
// stations of every network: "eccc:CYOW", "nws:KSEA", "cwop:AS437". A bare
// id is routed by its shape (US ICAO ids start with K or P; Canadian ones
// with C, or are numeric MSC ids; CWOP ids are letters then digits). With a
// network and no id ("eccc:"), the lat/lon params pick the nearest station.
//
// The "nearby" dataset lists the CWOP personal stations around any station.
package weather

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
)

// ID is the registry id of the weather router.
const ID = "weather"

// Network is a weather connector that can also locate its stations.
type Network interface {
	connectors.Connector
	Locate(ctx context.Context, station string) (lat, lon float64, err error)
}

// alertsElsewhere is a network with no alerts of its own (CWOP): alerts at
// its stations come from the networks it names.
type alertsElsewhere interface {
	AlertNetworks() []string
}

// nearbyNetwork serves the "nearby" dataset: current conditions around a point.
const nearbyNetwork = "cwop"

// Connector routes to the network a station belongs to.
type Connector struct {
	networks map[string]Network
	order    []string
}

// New creates a router over the given networks, keyed by their ids.
func New(networks ...Network) *Connector {
	c := &Connector{networks: map[string]Network{}}
	for _, n := range networks {
		c.networks[n.ID()] = n
		c.order = append(c.order, n.ID())
	}
	return c
}

func (c *Connector) ID() string { return ID }

func (c *Connector) Metadata() connectors.ConnectorMetadata {
	return connectors.ConnectorMetadata{
		ID:          ID,
		Name:        "Weather (NWS + Environment Canada + CWOP)",
		Description: "Routes each query by station to the NWS, Environment Canada or CWOP personal stations, e.g. eccc:CYOW, nws:KSEA, cwop:AS437.",
		Semantics:   connectors.SemanticsGauge,
		Frequency:   "hourly",
	}
}

func (c *Connector) ValidateConfig(connectors.ConnectorConfig) error { return nil }

func (c *Connector) HealthCheck(ctx context.Context) (connectors.Health, error) {
	for _, id := range c.order {
		if h, err := c.networks[id].HealthCheck(ctx); err != nil {
			return h, fmt.Errorf("%s: %w", id, err)
		}
	}
	return connectors.Health{Status: "ok", Message: "weather networks are reachable"}, nil
}

func (c *Connector) DiscoverParameters(ctx context.Context) []connectors.Parameter {
	return []connectors.Parameter{
		{Name: "dataset", Type: "enum", Options: []string{"observations", "current", "alerts", "nearby"}, Default: "observations"},
		{Name: "station", Description: "network:station, e.g. eccc:CYOW or nws:KSEA; network: alone uses lat/lon", Type: "string", SupportsVariable: true},
		{Name: "stations", Description: "Current conditions: network:station list, comma-separated", Type: "string", SupportsVariable: true},
		{Name: "lat", Type: "number", SupportsVariable: true},
		{Name: "lon", Type: "number", SupportsVariable: true},
		{Name: "radius_km", Description: "Nearby: CWOP stations within this distance of the station", Type: "number", Default: "25", SupportsVariable: true},
		{Name: "variables", Type: "string", Default: "temperature"},
	}
}

func (c *Connector) DiscoverSeries(context.Context, connectors.QueryParams) ([]connectors.SeriesInfo, error) {
	return nil, fmt.Errorf("pick a station in the query editor")
}

func (c *Connector) RecommendPanels([]*data.Frame) []connectors.PanelHint {
	return []connectors.PanelHint{{PanelID: "timeseries", Reason: "observations are time series"}}
}

// Split parses "network:station" (or a bare station id) into its network
// and id.
func (c *Connector) Split(s string) (network, id string, err error) {
	s = strings.TrimSpace(s)
	if n, rest, ok := strings.Cut(s, ":"); ok {
		network, id = strings.ToLower(strings.TrimSpace(n)), strings.ToUpper(strings.TrimSpace(rest))
	} else {
		id = strings.ToUpper(s)
		network = guess(id)
	}
	if _, ok := c.networks[network]; !ok {
		return "", "", fmt.Errorf("unknown weather network %q in station %q (use %s)", network, s, strings.Join(c.order, " or "))
	}
	return network, id, nil
}

// guess routes a bare id: numeric MSC ids and C??? are Canadian; one or
// two letters then digits (AS437, CW1234) are CWOP.
func guess(id string) string {
	if _, err := strconv.Atoi(id); err == nil || (len(id) == 4 && id[0] == 'C') {
		return "eccc"
	}
	if cwopID.MatchString(id) {
		return "cwop"
	}
	return "nws"
}

var cwopID = regexp.MustCompile(`^[A-Z]{1,2}[0-9]{3,5}$`)

// Query delegates to the station's network. Current conditions may mix
// networks; each network's rows come back as their own frame.
func (c *Connector) Query(ctx context.Context, p connectors.QueryParams, cfg connectors.ConnectorConfig) ([]*data.Frame, error) {
	switch p.Params["dataset"] {
	case "current":
		return c.current(ctx, p, cfg)
	case "nearby":
		return c.nearby(ctx, p, cfg)
	}
	network, id, err := c.Split(p.Params["station"])
	if err != nil {
		return nil, err
	}
	params := make(map[string]string, len(p.Params))
	for k, v := range p.Params {
		params[k] = v
	}
	params["station"] = id
	if params["dataset"] == "alerts" && id != "" {
		// Alerts are by place: use the station's, not a stale lat/lon.
		lat, lon, err := c.networks[network].Locate(ctx, id)
		if err != nil {
			return nil, err
		}
		params["lat"], params["lon"] = strconv.FormatFloat(lat, 'f', 4, 64), strconv.FormatFloat(lon, 'f', 4, 64)
	}
	p.Params = params
	if via, ok := c.networks[network].(alertsElsewhere); ok && params["dataset"] == "alerts" {
		return c.alertsVia(ctx, via.AlertNetworks(), p, cfg)
	}
	return c.networks[network].Query(ctx, p, cfg)
}

// alertsVia asks each alerting network about the point: a point outside a
// network's country is an error or an empty list there, so failures are
// dropped while at least one network answers.
func (c *Connector) alertsVia(ctx context.Context, networks []string, p connectors.QueryParams, cfg connectors.ConnectorConfig) ([]*data.Frame, error) {
	if p.Params["lat"] == "" {
		return nil, fmt.Errorf("alerts need a station or a latitude and longitude")
	}
	var out []*data.Frame
	var errs []string
	for _, id := range networks {
		n, ok := c.networks[id]
		if !ok {
			continue
		}
		q := p
		q.Params = map[string]string{"dataset": "alerts", "lat": p.Params["lat"], "lon": p.Params["lon"]}
		frames, err := n.Query(ctx, q, cfg)
		if err != nil {
			errs = append(errs, id+": "+err.Error())
			continue
		}
		out = append(out, frames...)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no alerts source answered: %s", strings.Join(errs, "; "))
	}
	return out, nil
}

// nearby returns CWOP current conditions around a station (or lat/lon).
func (c *Connector) nearby(ctx context.Context, p connectors.QueryParams, cfg connectors.ConnectorConfig) ([]*data.Frame, error) {
	cw, ok := c.networks[nearbyNetwork]
	if !ok {
		return nil, fmt.Errorf("nearby stations need the %s network", nearbyNetwork)
	}
	lat, lon := p.Params["lat"], p.Params["lon"]
	if strings.TrimRight(strings.TrimSpace(p.Params["station"]), ":") != "" {
		network, id, err := c.Split(p.Params["station"])
		if err != nil {
			return nil, err
		}
		if id != "" {
			la, lo, err := c.networks[network].Locate(ctx, id)
			if err != nil {
				return nil, err
			}
			lat, lon = strconv.FormatFloat(la, 'f', 4, 64), strconv.FormatFloat(lo, 'f', 4, 64)
		}
	}
	q := p
	q.Params = map[string]string{"dataset": "current", "lat": lat, "lon": lon, "radius_km": p.Params["radius_km"]}
	return cw.Query(ctx, q, cfg)
}

func (c *Connector) current(ctx context.Context, p connectors.QueryParams, cfg connectors.ConnectorConfig) ([]*data.Frame, error) {
	byNetwork := map[string][]string{}
	for _, s := range strings.Split(p.Params["stations"], ",") {
		if strings.TrimSpace(s) == "" {
			continue
		}
		network, id, err := c.Split(s)
		if err != nil {
			return nil, err
		}
		byNetwork[network] = append(byNetwork[network], id)
	}
	if len(byNetwork) == 0 {
		return nil, fmt.Errorf("list one or more stations, e.g. eccc:CYOW, nws:KSEA")
	}
	var out []*data.Frame
	var errs []string
	for _, network := range c.order {
		ids := byNetwork[network]
		if len(ids) == 0 {
			continue
		}
		q := p
		q.Params = map[string]string{"dataset": "current", "stations": strings.Join(ids, ",")}
		frames, err := c.networks[network].Query(ctx, q, cfg)
		if err != nil {
			errs = append(errs, network+": "+err.Error())
			continue
		}
		out = append(out, frames...)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	if len(errs) > 0 && out[0].Meta != nil {
		out[0].Meta.Notices = append(out[0].Meta.Notices, data.Notice{Severity: data.NoticeSeverityWarning, Text: strings.Join(errs, "; ")})
	}
	return out, nil
}
