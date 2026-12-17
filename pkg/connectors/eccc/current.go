package eccc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
	"github.com/srclosson/open-observatory-datasource/pkg/connectors/nws"
)

// DatasetCurrent is the latest observation of several stations, one row each.
const DatasetCurrent = nws.DatasetCurrent

const (
	maxCurrentStations = 60
	currentWorkers     = 8
	// Minute records omit hourly elements (pressure, dew point), so each
	// value comes from the newest record in this window that carries it.
	currentWindow = 3 * time.Hour
)

func (c *Connector) queryCurrent(ctx context.Context, p connectors.QueryParams) ([]*data.Frame, error) {
	ids, err := nws.StationList(p.Params["stations"], maxCurrentStations)
	if err != nil {
		return nil, err
	}
	rows, errs := nws.ForEach(ids, currentWorkers, func(id string) (nws.CurrentRow, error) {
		st, err := c.station(ctx, map[string]string{"station": id})
		if err != nil {
			return nws.CurrentRow{}, err
		}
		row, err := c.latest(ctx, st)
		row.Station = id // as asked for (CYOW), so links match the caller's station lists
		return row, err
	})
	var ok []nws.CurrentRow
	var failed []string
	for i, r := range rows {
		if errs[i] != nil || r.Time == nil {
			failed = append(failed, ids[i])
			continue
		}
		ok = append(ok, r)
	}
	if len(ok) == 0 {
		var cause error
		for _, e := range errs {
			if e != nil {
				cause = e
				break
			}
		}
		if cause == nil {
			cause = fmt.Errorf("none reported in the last %s", currentWindow)
		}
		return nil, fmt.Errorf("no current observations from %s: %w", strings.Join(ids, ", "), cause)
	}
	f := nws.CurrentFrame("Environment Canada current conditions", ok)
	if len(failed) > 0 {
		f.Meta.Notices = []data.Notice{{Severity: data.NoticeSeverityWarning,
			Text: "No current observation from " + strings.Join(failed, ", ")}}
	}
	return []*data.Frame{f}, nil
}

// latest reads a station's newest value of each current variable.
func (c *Connector) latest(ctx context.Context, st Station) (nws.CurrentRow, error) {
	byKey := map[string]variable{}
	props := []string{"obs_date_tm", "stn_nam-value"}
	for _, v := range variables {
		byKey[v.Key] = v
	}
	for _, k := range nws.CurrentKeys {
		for _, el := range byKey[k].elements {
			props = append(props, el, el+"-uom")
		}
	}
	now := c.now().UTC()
	q := url.Values{
		"f":            {"json"},
		"msc_id-value": {st.ID},
		"datetime":     {now.Add(-currentWindow).Format(time.RFC3339) + "/" + now.Format(time.RFC3339)},
		"sortby":       {"-obs_date_tm"},
		"properties":   {strings.Join(props, ",")},
		"skipGeometry": {"true"},
		"limit":        {strconv.Itoa(500)},
	}
	body, err := c.get(ctx, c.base+"/collections/swob-realtime/items?"+q.Encode())
	if err != nil {
		return nws.CurrentRow{}, err
	}
	var page obsPage
	if err := json.Unmarshal(body, &page); err != nil {
		return nws.CurrentRow{}, fmt.Errorf("decode ECCC observations: %w", err)
	}
	row := nws.CurrentRow{Source: ID, Station: st.ID, Name: st.Name, Values: map[string]*float64{}}
	if st.Lat != 0 || st.Lon != 0 {
		la, lo := st.Lat, st.Lon
		row.Lat, row.Lon = &la, &lo
	}
	for _, f := range page.Features { // newest first
		r := f.Properties
		if row.Name == "" {
			_ = json.Unmarshal(r["stn_nam-value"], &row.Name)
		}
		for _, k := range nws.CurrentKeys {
			if row.Values[k] != nil {
				continue
			}
			if v, ok := value(r, byKey[k]); ok {
				row.Values[k] = &v
				if k == "temperature" {
					var ts string
					if json.Unmarshal(r["obs_date_tm"], &ts) == nil {
						row.Time = parseTime(ts)
					}
				}
			}
		}
	}
	return row, nil
}

// Locate returns a station's position (MSC id or ICAO code).
func (c *Connector) Locate(ctx context.Context, id string) (lat, lon float64, err error) {
	st, err := c.station(ctx, map[string]string{"station": id})
	if err != nil {
		return 0, 0, err
	}
	if st.Lat == 0 && st.Lon == 0 {
		return 0, 0, fmt.Errorf("unknown Environment Canada station %q", id)
	}
	return st.Lat, st.Lon, nil
}
