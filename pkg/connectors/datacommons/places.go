package datacommons

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// Place is a Data Commons place containing a point.
type Place struct {
	DCID string `json:"dcid"`
	Type string `json:"type"` // dominant type, e.g. Country, AdministrativeArea1, City
	Name string `json:"name,omitempty"`
}

// PlacesAt lists the Data Commons places that contain lat/lon, smallest
// first. Resolving coordinates needs no key; names come from Names (the
// official API with a key, else the website), and are blank if both fail.
func (c *Connector) PlacesAt(ctx context.Context, lat, lon float64, key string) ([]Place, error) {
	if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return nil, fmt.Errorf("lat/lon out of range")
	}
	node := strconv.FormatFloat(lat, 'f', 4, 64) + "#" + strconv.FormatFloat(lon, 'f', 4, 64)
	var res struct {
		Entities []struct {
			Candidates []struct {
				DCID         string `json:"dcid"`
				DominantType string `json:"dominantType"`
			} `json:"candidates"`
		} `json:"entities"`
	}
	q := url.Values{"nodes": {node}, "property": {"<-geoCoordinate->dcid"}}
	if err := c.getJSON(ctx, "/v2/resolve?"+q.Encode(), "", &res); err != nil {
		return nil, err
	}
	out := []Place{}
	for _, e := range res.Entities {
		for _, cd := range e.Candidates {
			out = append(out, Place{DCID: cd.DCID, Type: cd.DominantType})
		}
	}
	ids := make([]string, len(out))
	for i, p := range out {
		ids[i] = p.DCID
	}
	names := c.Names(ctx, ids, key) // the website names places when there is no key
	for i, p := range out {
		out[i].Name = names[p.DCID]
	}
	return out, nil
}

func (c *Connector) getJSON(ctx context.Context, path, key string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	if key != "" {
		req.Header.Set("X-API-Key", key)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("data commons request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("data commons: HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}
