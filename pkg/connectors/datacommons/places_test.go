package datacommons

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPlacesAtResolvesAndNames(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/resolve":
			if got := r.URL.Query().Get("nodes"); got != "45.4112#-75.6981" {
				t.Errorf("nodes = %q", got)
			}
			if r.Header.Get("X-API-Key") != "" {
				t.Error("resolve should not send the key")
			}
			w.Write([]byte(`{"entities":[{"node":"x","candidates":[{"dcid":"wikidataId/Q1904","dominantType":"AdministrativeArea1"},{"dcid":"country/CAN","dominantType":"Country"}]}]}`))
		case "/v2/node":
			if r.Header.Get("X-API-Key") != "k" {
				t.Error("node needs the key")
			}
			w.Write([]byte(`{"data":{"country/CAN":{"arcs":{"name":{"nodes":[{"value":"Canada"}]}}}}}`))
		}
	}))
	defer srv.Close()
	c := NewWithBaseURL(srv.URL)
	got, err := c.PlacesAt(context.Background(), 45.41117, -75.69812, "k")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Type != "AdministrativeArea1" || got[1].Name != "Canada" || got[0].Name != "" {
		t.Fatalf("got %+v", got)
	}
	got, err = NewWithURLs(srv.URL, srv.URL).PlacesAt(context.Background(), 45.41117, -75.69812, "") // fresh name cache
	if err != nil || len(got) != 2 || got[1].Name != "" {
		t.Fatalf("without key: %+v %v", got, err)
	}
	if _, err := c.PlacesAt(context.Background(), 95, 0, ""); err == nil {
		t.Error("want range error")
	}
}
