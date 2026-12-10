// Package geocode turns a typed address or place name into coordinates for
// the query editor's place picker. It asks Photon (OpenStreetMap data, built
// for search-as-you-type, addresses included: https://photon.komoot.io) and
// falls back to the Open-Meteo geocoder (GeoNames places only) when Photon
// fails. Neither needs a key.
package geocode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Public endpoints.
const (
	DefaultPhotonURL    = "https://photon.komoot.io"
	DefaultOpenMeteoURL = "https://geocoding-api.open-meteo.com"
	userAgent           = "open-observatory-grafana-datasource"
)

const (
	maxResults = 8
	ttl        = 24 * time.Hour
	maxEntries = 2000 // typeahead keys are many and short-lived; bound the cache
)

// Place is one search result.
type Place struct {
	Label   string  `json:"label"` // "111 Wellington Street, Ottawa, Ontario, Canada"
	Name    string  `json:"name"`
	City    string  `json:"city,omitempty"`
	County  string  `json:"county,omitempty"`
	State   string  `json:"state,omitempty"`
	Country string  `json:"country,omitempty"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	Kind    string  `json:"kind,omitempty"` // city, county, street, house, ...
}

// Client searches place names, caching answers for a day.
type Client struct {
	photon, openMeteo string
	client            *http.Client
	now               func() time.Time

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	places []Place
	at     time.Time
}

// New creates a client for the public APIs.
func New() *Client { return NewWithBaseURLs(DefaultPhotonURL, DefaultOpenMeteoURL) }

// NewWithBaseURLs creates a client against other base URLs (tests).
func NewWithBaseURLs(photon, openMeteo string) *Client {
	return &Client{
		photon:    strings.TrimRight(photon, "/"),
		openMeteo: strings.TrimRight(openMeteo, "/"),
		client:    &http.Client{Timeout: 10 * time.Second},
		now:       time.Now,
		cache:     map[string]cached{},
	}
}

// Search returns up to eight places or addresses matching q. Queries
// shorter than two characters return nothing (the API needs two).
func (c *Client) Search(ctx context.Context, q string) ([]Place, error) {
	key := strings.ToLower(strings.Join(strings.Fields(q), " "))
	if len([]rune(key)) < 2 {
		return []Place{}, nil
	}
	c.mu.Lock()
	e, ok := c.cache[key]
	c.mu.Unlock()
	if ok && c.now().Sub(e.at) < ttl {
		return e.places, nil
	}
	places, err := c.photonSearch(ctx, key)
	if err != nil {
		var err2 error
		if places, err2 = c.openMeteoSearch(ctx, key); err2 != nil {
			return nil, fmt.Errorf("%w; fallback: %v", err, err2)
		}
	}
	c.mu.Lock()
	if len(c.cache) >= maxEntries {
		c.cache = map[string]cached{}
	}
	c.cache[key] = cached{places, c.now()}
	c.mu.Unlock()
	return places, nil
}

func (c *Client) getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("place search: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("place search: HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf("place search: %w", err)
	}
	return nil
}

func (c *Client) photonSearch(ctx context.Context, q string) ([]Place, error) {
	v := url.Values{"q": {q}, "limit": {fmt.Sprint(maxResults)}, "lang": {"en"}}
	var doc struct {
		Features []struct {
			Properties struct {
				Name        string `json:"name"`
				HouseNumber string `json:"housenumber"`
				Street      string `json:"street"`
				City        string `json:"city"`
				County      string `json:"county"`
				State       string `json:"state"`
				Country     string `json:"country"`
				Type        string `json:"type"`
			} `json:"properties"`
			Geometry struct {
				Coordinates []float64 `json:"coordinates"` // lon, lat
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := c.getJSON(ctx, c.photon+"/api/?"+v.Encode(), &doc); err != nil {
		return nil, err
	}
	out := make([]Place, 0, len(doc.Features))
	for _, f := range doc.Features {
		p, g := f.Properties, f.Geometry.Coordinates
		if len(g) < 2 {
			continue
		}
		street := strings.TrimSpace(p.HouseNumber + " " + p.Street)
		name := p.Name
		if name == "" {
			name = street
			street = ""
		}
		parts := []string{name}
		for _, s := range []string{street, p.City, p.State, p.Country} {
			if s != "" && s != parts[len(parts)-1] {
				parts = append(parts, s)
			}
		}
		out = append(out, Place{
			Label: strings.Join(parts, ", "), Name: name, City: p.City, County: p.County,
			State: p.State, Country: p.Country, Lat: g[1], Lon: g[0], Kind: p.Type,
		})
	}
	return out, nil
}

func (c *Client) openMeteoSearch(ctx context.Context, q string) ([]Place, error) {
	v := url.Values{"name": {q}, "count": {fmt.Sprint(maxResults)}, "language": {"en"}, "format": {"json"}}
	var doc struct {
		Results []struct {
			Name        string  `json:"name"`
			Latitude    float64 `json:"latitude"`
			Longitude   float64 `json:"longitude"`
			FeatureCode string  `json:"feature_code"`
			Country     string  `json:"country"`
			Admin1      string  `json:"admin1"`
			Admin2      string  `json:"admin2"`
		} `json:"results"`
	}
	if err := c.getJSON(ctx, c.openMeteo+"/v1/search?"+v.Encode(), &doc); err != nil {
		return nil, err
	}
	out := make([]Place, 0, len(doc.Results))
	for _, r := range doc.Results {
		parts := []string{r.Name}
		for _, p := range []string{r.Admin1, r.Country} {
			if p != "" && p != parts[len(parts)-1] {
				parts = append(parts, p)
			}
		}
		out = append(out, Place{
			Label: strings.Join(parts, ", "), Name: r.Name, County: r.Admin2, State: r.Admin1,
			Country: r.Country, Lat: r.Latitude, Lon: r.Longitude, Kind: r.FeatureCode,
		})
	}
	return out, nil
}
