package nws

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
)

// DatasetCurrent is the latest observation of several stations, one row each.
const DatasetCurrent = "current"

const (
	maxCurrentStations = 60
	currentWorkers     = 8
)

// CurrentKeys are the variables a current-conditions row carries, in column
// order; the ECCC connector emits the same columns so the two can share a map.
var CurrentKeys = []string{"temperature", "dewpoint", "humidity", "wind_speed", "wind_gust", "wind_direction", "mslp"}

// CurrentRow is one station's latest observation.
type CurrentRow struct {
	Source, Station, Name string
	Lat, Lon              *float64
	Time                  *time.Time
	Values                map[string]*float64 // by CurrentKeys
}

// CurrentFrame builds the shared current-conditions table.
func CurrentFrame(name string, rows []CurrentRow) *data.Frame {
	n := len(rows)
	src, st, nm, wind := make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	lat, lon := make([]*float64, n), make([]*float64, n)
	ts := make([]*time.Time, n)
	cols := make(map[string][]*float64, len(CurrentKeys))
	for _, k := range CurrentKeys {
		cols[k] = make([]*float64, n)
	}
	for i, r := range rows {
		src[i], st[i], nm[i], lat[i], lon[i], ts[i] = r.Source, r.Station, r.Name, r.Lat, r.Lon, r.Time
		for _, k := range CurrentKeys {
			cols[k][i] = r.Values[k]
		}
		wind[i] = WindText(r.Values["wind_speed"], r.Values["wind_direction"])
	}
	f := data.NewFrame(name,
		data.NewField("station_name", nil, nm),
		data.NewField("station", nil, st),
		data.NewField("source", nil, src),
		data.NewField("time", nil, ts),
	)
	units := map[string]string{"temperature": "celsius", "dewpoint": "celsius", "humidity": "humidity",
		"wind_speed": "velocitykmh", "wind_gust": "velocitykmh", "wind_direction": "degree", "mslp": "pressurehpa"}
	for _, k := range CurrentKeys {
		fd := data.NewField(k, nil, cols[k])
		fd.Config = &data.FieldConfig{Unit: units[k]}
		f.Fields = append(f.Fields, fd)
	}
	f.Fields = append(f.Fields,
		data.NewField("wind", nil, wind),
		data.NewField("latitude", nil, lat),
		data.NewField("longitude", nil, lon),
	)
	f.SetMeta(&data.FrameMeta{PreferredVisualization: data.VisTypeTable})
	return f
}

// WindText is "SW 14 km/h", "Calm", or "" when the speed is unknown.
func WindText(speed, dir *float64) string {
	if speed == nil {
		return ""
	}
	if *speed < 1 {
		return "Calm"
	}
	s := fmt.Sprintf("%.0f km/h", *speed)
	if dir != nil {
		s = Compass(*dir) + " " + s
	}
	return s
}

// Compass names a direction in degrees on the 16-point rose.
func Compass(deg float64) string {
	pts := []string{"N", "NNE", "NE", "ENE", "E", "ESE", "SE", "SSE", "S", "SSW", "SW", "WSW", "W", "WNW", "NW", "NNW"}
	i := int(math.Round(math.Mod(math.Mod(deg, 360)+360, 360)/22.5)) % 16
	return pts[i]
}

// ForEach runs fn for each item with a few workers, keeping input order in
// the results. Failed items are reported by index.
func ForEach[T, R any](items []T, workers int, fn func(T) (R, error)) ([]R, []error) {
	out, errs := make([]R, len(items)), make([]error, len(items))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				out[i], errs[i] = fn(items[i])
			}
		}()
	}
	for i := range items {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return out, errs
}

// StationList splits a stations param, capped at limit.
func StationList(s string, limit int) ([]string, error) {
	ids := splitList(strings.ToUpper(s))
	if len(ids) == 0 {
		return nil, fmt.Errorf("list one or more stations, comma-separated")
	}
	if len(ids) > limit {
		return nil, fmt.Errorf("at most %d stations per query, got %d", limit, len(ids))
	}
	return ids, nil
}

func (c *Connector) queryCurrent(ctx context.Context, p connectors.QueryParams) ([]*data.Frame, error) {
	ids, err := StationList(p.Params["stations"], maxCurrentStations)
	if err != nil {
		return nil, err
	}
	rows, errs := ForEach(ids, currentWorkers, func(id string) (CurrentRow, error) {
		return c.latest(ctx, id)
	})
	var ok []CurrentRow
	var failed []string
	for i, r := range rows {
		if errs[i] != nil {
			failed = append(failed, ids[i])
			continue
		}
		ok = append(ok, r)
	}
	if len(ok) == 0 {
		return nil, fmt.Errorf("no current observations from %s: %w", strings.Join(ids, ", "), firstErr(errs))
	}
	f := CurrentFrame("NWS current conditions", ok)
	if len(failed) > 0 {
		f.Meta.Notices = []data.Notice{{Severity: data.NoticeSeverityWarning,
			Text: "No current observation from " + strings.Join(failed, ", ")}}
	}
	return []*data.Frame{f}, nil
}

// latest reads a station's most recent observation.
func (c *Connector) latest(ctx context.Context, id string) (CurrentRow, error) {
	body, err := c.get(ctx, c.base+"/stations/"+url.PathEscape(id)+"/observations/latest")
	if err != nil {
		return CurrentRow{}, err
	}
	var f struct {
		Geometry   json.RawMessage            `json:"geometry"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(body, &f); err != nil {
		return CurrentRow{}, fmt.Errorf("decode NWS observation: %w", err)
	}
	row := CurrentRow{Source: ID, Station: id, Values: map[string]*float64{}}
	_ = json.Unmarshal(f.Properties["stationName"], &row.Name)
	var ts string
	if json.Unmarshal(f.Properties["timestamp"], &ts) == nil {
		row.Time = parseTime(ts)
	}
	if la, lo, ok := Centroid(f.Geometry); ok {
		row.Lat, row.Lon = &la, &lo
	}
	for _, key := range CurrentKeys {
		for _, v := range Variables {
			if v.Key != key {
				continue
			}
			var qv quantity
			if json.Unmarshal(f.Properties[v.field], &qv) == nil && qv.Value != nil {
				if val, ok := convert(*qv.Value, qv.UnitCode, v.Unit); ok {
					row.Values[key] = &val
				}
			}
		}
	}
	return row, nil
}

func firstErr(errs []error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// Locate returns a station's position.
func (c *Connector) Locate(ctx context.Context, id string) (lat, lon float64, err error) {
	id = strings.ToUpper(strings.TrimSpace(id))
	pos, err := c.places.Get(id, func() ([2]float64, error) {
		body, err := c.get(ctx, c.base+"/stations/"+url.PathEscape(id))
		if err != nil {
			return [2]float64{}, err
		}
		var f struct {
			Geometry json.RawMessage `json:"geometry"`
		}
		if err := json.Unmarshal(body, &f); err != nil {
			return [2]float64{}, fmt.Errorf("decode NWS station: %w", err)
		}
		la, lo, ok := Centroid(f.Geometry)
		if !ok {
			return [2]float64{}, fmt.Errorf("NWS station %s has no location", id)
		}
		return [2]float64{la, lo}, nil
	})
	return pos[0], pos[1], err
}
