package geocode

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

const photonDoc = `{"features":[
 {"properties":{"housenumber":"111","street":"Wellington Street","city":"Ottawa","state":"Ontario","country":"Canada","type":"house"},"geometry":{"coordinates":[-75.708,45.4205]}},
 {"properties":{"name":"Ottawa","state":"Ontario","country":"Canada","type":"city"},"geometry":{"coordinates":[-75.69,45.42]}},
 {"properties":{"name":"Singapore","country":"Singapore","type":"country"},"geometry":{"coordinates":[103.8,1.3]}},
 {"properties":{"name":"broken"},"geometry":{"coordinates":[]}}]}`

func TestPhotonLabelsAndCaches(t *testing.T) {
	var hits atomic.Int32
	photon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if got := r.URL.Query().Get("q"); got != "111 wellington st" {
			t.Errorf("q = %q", got)
		}
		if r.Header.Get("User-Agent") != userAgent {
			t.Errorf("user agent %q", r.Header.Get("User-Agent"))
		}
		w.Write([]byte(photonDoc))
	}))
	defer photon.Close()
	c := NewWithBaseURLs(photon.URL, "http://127.0.0.1:1")
	for i := 0; i < 2; i++ {
		got, err := c.Search(context.Background(), "  111 Wellington   St ")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 3 {
			t.Fatalf("got %+v", got)
		}
		if got[0].Label != "111 Wellington Street, Ottawa, Ontario, Canada" || got[0].Lat != 45.4205 || got[0].Lon != -75.708 {
			t.Errorf("address: %+v", got[0])
		}
		if got[1].Label != "Ottawa, Ontario, Canada" || got[2].Label != "Singapore" {
			t.Errorf("labels: %q %q", got[1].Label, got[2].Label)
		}
	}
	if hits.Load() != 1 {
		t.Errorf("upstream hits = %d, want 1 (cached)", hits.Load())
	}
}

func TestFallsBackToOpenMeteo(t *testing.T) {
	photon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer photon.Close()
	om := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"results":[{"name":"Ottawa","latitude":45.41,"longitude":-75.7,"feature_code":"PPLC","country":"Canada","admin1":"Ontario"}]}`))
	}))
	defer om.Close()
	got, err := NewWithBaseURLs(photon.URL, om.URL).Search(context.Background(), "ottawa")
	if err != nil || len(got) != 1 || got[0].Label != "Ottawa, Ontario, Canada" || got[0].State != "Ontario" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestShortQueriesSkipUpstream(t *testing.T) {
	got, err := NewWithBaseURLs("http://127.0.0.1:1", "http://127.0.0.1:1").Search(context.Background(), " o ")
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestBothDownIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer srv.Close()
	if _, err := NewWithBaseURLs(srv.URL, srv.URL).Search(context.Background(), "ottawa"); err == nil {
		t.Fatal("want error")
	}
}
