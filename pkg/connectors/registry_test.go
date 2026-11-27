package connectors

import (
	"context"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/require"
)

type fakeConnector struct {
	id string
}

func (m fakeConnector) ID() string { return m.id }
func (m fakeConnector) Metadata() ConnectorMetadata {
	return ConnectorMetadata{
		ID:        m.id,
		Name:      m.id,
		Semantics: SemanticsGauge,
		Frequency: "",
		CacheTTL:  0,
		RateLimit: 0,
		Timeout:   0,
	}
}
func (m fakeConnector) ValidateConfig(cfg ConnectorConfig) error { return nil }
func (m fakeConnector) HealthCheck(ctx context.Context) (Health, error) {
	return Health{}, nil
}
func (m fakeConnector) DiscoverParameters(ctx context.Context) []Parameter { return nil }
func (m fakeConnector) DiscoverSeries(ctx context.Context, p QueryParams) ([]SeriesInfo, error) {
	return nil, nil
}
func (m fakeConnector) Query(ctx context.Context, q QueryParams, cfg ConnectorConfig) ([]*data.Frame, error) {
	return nil, nil
}
func (m fakeConnector) RecommendPanels(frames []*data.Frame) []PanelHint { return nil }

func TestRegisterAndGet(t *testing.T) {
	Reset()
	Register(fakeConnector{id: "a"})
	c, ok := Get("a")
	require.True(t, ok)
	require.Equal(t, "a", c.ID())
	_, ok = Get("missing")
	require.False(t, ok)
}

func TestRegisterDuplicatePanics(t *testing.T) {
	Reset()
	Register(fakeConnector{id: "a"})
	require.PanicsWithError(t, "duplicate connector id \"a\" (already registered by \"a\")",
		func() { Register(fakeConnector{id: "a"}) })
}

func TestAllSorted(t *testing.T) {
	Reset()
	Register(fakeConnector{id: "b"})
	Register(fakeConnector{id: "a"})
	require.Equal(t, []string{"a", "b"}, idsOf(All()))
}

func idsOf(connectors []Connector) []string {
	ids := make([]string, len(connectors))
	for i, c := range connectors {
		ids[i] = c.ID()
	}
	return ids
}
