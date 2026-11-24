package connectors

import (
	"context"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

type mockConnector struct {
	id string
}

func (m mockConnector) ID() string { return m.id }
func (m mockConnector) Metadata() ConnectorMetadata {
	return ConnectorMetadata{}
}
func (m mockConnector) ValidateConfig(cfg ConnectorConfig) error { return nil }
func (m mockConnector) HealthCheck(ctx context.Context) (Health, error) {
	return Health{}, nil
}
func (m mockConnector) DiscoverParameters(ctx context.Context) []Parameter { return nil }
func (m mockConnector) DiscoverSeries(ctx context.Context, p QueryParams) ([]SeriesInfo, error) {
	return nil, nil
}
func (m mockConnector) Query(ctx context.Context, q QueryParams) ([]*data.Frame, error) {
	return nil, nil
}
func (m mockConnector) RecommendPanels(frames []*data.Frame) []PanelHint { return nil }

func TestRegistry_RegisterAndGet(t *testing.T) {
	r := NewRegistry()

	c := mockConnector{id: "test-connector"}
	r.Register(c)

	got, err := r.Get("test-connector")
	if err != nil {
		t.Fatalf("unexpected error getting connector: %v", err)
	}
	if got.ID() != "test-connector" {
		t.Fatalf("expected connector ID 'test-connector', got '%s'", got.ID())
	}
}

func TestRegistry_GetNotFound(t *testing.T) {
	r := NewRegistry()
	_, err := r.Get("nonexistent")
	if err == nil {
		t.Fatal("expected ErrConnectorNotFound, got nil")
	}
	if err != ErrConnectorNotFound {
		t.Fatalf("expected ErrConnectorNotFound, got %v", err)
	}
}

func TestRegistry_All(t *testing.T) {
	r := NewRegistry()

	r.Register(mockConnector{id: "a"})
	r.Register(mockConnector{id: "b"})
	r.Register(mockConnector{id: "c"})

	all := r.All()
	if len(all) != 3 {
		t.Fatalf("expected 3 connectors, got %d", len(all))
	}
	ids := make(map[string]bool)
	for _, c := range all {
		ids[c.ID()] = true
	}
	if !ids["a"] || !ids["b"] || !ids["c"] {
		t.Fatal("missing expected connector IDs")
	}
}

func TestRegistry_DuplicateIDPanic(t *testing.T) {
	r := NewRegistry()

	r.Register(mockConnector{id: "dup"})
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("expected panic on duplicate ID")
			}
		}()
		r.Register(mockConnector{id: "dup"})
	}()
}

func TestConnectorManager_Interface(t *testing.T) {
	var _ ConnectorManager = (*registry)(nil)
}