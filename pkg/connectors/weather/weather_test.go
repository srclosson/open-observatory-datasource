package weather

import (
	"context"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
)

// fakeNet records the params it was queried with.
type fakeNet struct {
	connectors.Connector
	id     string
	got    []map[string]string
	lat    float64
	failed bool
}

func (f *fakeNet) ID() string { return f.id }
func (f *fakeNet) Locate(_ context.Context, id string) (float64, float64, error) {
	return f.lat, -75.5, nil
}
func (f *fakeNet) Query(_ context.Context, p connectors.QueryParams, _ connectors.ConnectorConfig) ([]*data.Frame, error) {
	f.got = append(f.got, p.Params)
	if f.failed {
		return nil, assert.AnError
	}
	fr := data.NewFrame(f.id)
	fr.SetMeta(&data.FrameMeta{})
	return []*data.Frame{fr}, nil
}

func setup() (*Connector, *fakeNet, *fakeNet) {
	n, e := &fakeNet{id: "nws", lat: 40}, &fakeNet{id: "eccc", lat: 45.3}
	return New(n, e), n, e
}

func q(params map[string]string) connectors.QueryParams {
	return connectors.QueryParams{Params: params}
}

func TestRoutesByNetworkPrefixOrShape(t *testing.T) {
	c, n, e := setup()
	for station, want := range map[string]*fakeNet{"eccc:cyow": e, "nws:KSEA": n, "CYOW": e, "6106001": e, "KNYC": n, "PANC": n} {
		before := len(want.got)
		_, err := c.Query(context.Background(), q(map[string]string{"station": station}), connectors.ConnectorConfig{})
		require.NoError(t, err, station)
		require.Len(t, want.got, before+1, station)
	}
	for _, got := range e.got {
		assert.Contains(t, []string{"CYOW", "6106001"}, got["station"], "prefix stripped and upper-cased")
	}
	_, err := c.Query(context.Background(), q(map[string]string{"station": "metoffice:EGLL"}), connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, `unknown weather network "metoffice"`)
}

func TestNetworkOnlyKeepsLatLon(t *testing.T) {
	c, _, e := setup()
	_, err := c.Query(context.Background(), q(map[string]string{"station": "eccc:", "lat": "49.2", "lon": "-123.1"}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"station": "", "lat": "49.2", "lon": "-123.1"}, e.got[0])
}

func TestAlertsUseTheStationsLocation(t *testing.T) {
	c, _, e := setup()
	_, err := c.Query(context.Background(), q(map[string]string{"dataset": "alerts", "station": "eccc:CYOW", "lat": "10", "lon": "10"}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, "45.3000", e.got[0]["lat"], "stale lat/lon replaced")
	assert.Equal(t, "-75.5000", e.got[0]["lon"])
}

func TestCurrentSplitsByNetwork(t *testing.T) {
	c, n, e := setup()
	frames, err := c.Query(context.Background(), q(map[string]string{"dataset": "current", "stations": "eccc:CYOW, nws:KSEA, CYYZ, KNYC"}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Len(t, frames, 2)
	assert.Equal(t, "CYOW,CYYZ", e.got[0]["stations"])
	assert.Equal(t, "KSEA,KNYC", n.got[0]["stations"])

	n.failed = true
	frames, err = c.Query(context.Background(), q(map[string]string{"dataset": "current", "stations": "eccc:CYOW,nws:KSEA"}), connectors.ConnectorConfig{})
	require.NoError(t, err, "one network failing still shows the other")
	require.Len(t, frames, 1)
	assert.Contains(t, frames[0].Meta.Notices[0].Text, "nws:")
}

// fakeCwop has no alerts of its own, like the CWOP connector.
type fakeCwop struct{ *fakeNet }

func (fakeCwop) AlertNetworks() []string { return []string{"nws", "eccc"} }

func setupCwop() (*Connector, *fakeNet, *fakeNet, *fakeNet) {
	n, e, w := &fakeNet{id: "nws", lat: 40}, &fakeNet{id: "eccc", lat: 45.3}, &fakeNet{id: "cwop", lat: 47.6}
	return New(n, e, fakeCwop{w}), n, e, w
}

func TestCwopIdsRouteByShape(t *testing.T) {
	c, n, _, w := setupCwop()
	for _, s := range []string{"AS437", "cw1234", "cwop:AS437"} {
		_, err := c.Query(context.Background(), q(map[string]string{"station": s}), connectors.ConnectorConfig{})
		require.NoError(t, err, s)
	}
	assert.Len(t, w.got, 3)
	_, err := c.Query(context.Background(), q(map[string]string{"station": "KSEA"}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Len(t, n.got, 1, "ICAO ids still go to the NWS")
}

func TestCwopAlertsComeFromNwsAndEccc(t *testing.T) {
	c, n, e, w := setupCwop()
	n.failed = true // a Canadian point, say
	frames, err := c.Query(context.Background(), q(map[string]string{"dataset": "alerts", "station": "cwop:AS437"}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Len(t, frames, 1)
	assert.Empty(t, w.got, "CWOP itself is not asked")
	want := map[string]string{"dataset": "alerts", "lat": "47.6000", "lon": "-75.5000"}
	assert.Equal(t, want, n.got[0])
	assert.Equal(t, want, e.got[0])

	e.failed = true
	_, err = c.Query(context.Background(), q(map[string]string{"dataset": "alerts", "station": "cwop:AS437"}), connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, "no alerts source answered")
}

func TestNearbyAsksCwopAroundTheStation(t *testing.T) {
	c, _, _, w := setupCwop()
	_, err := c.Query(context.Background(), q(map[string]string{"dataset": "nearby", "station": "eccc:CYOW", "radius_km": "30"}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"dataset": "current", "lat": "45.3000", "lon": "-75.5000", "radius_km": "30"}, w.got[0])

	_, err = c.Query(context.Background(), q(map[string]string{"dataset": "nearby", "station": "eccc:", "lat": "49.2", "lon": "-123.1"}), connectors.ConnectorConfig{})
	require.NoError(t, err)
	assert.Equal(t, "49.2", w.got[1]["lat"], "no id: the given point")

	c2, _, _ := setup()
	_, err = c2.Query(context.Background(), q(map[string]string{"dataset": "nearby", "station": "eccc:CYOW"}), connectors.ConnectorConfig{})
	assert.ErrorContains(t, err, "need the cwop network")
}
