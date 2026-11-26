package generic_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/openobservatory/openobservatory/pkg/connectors"
	"github.com/openobservatory/openobservatory/pkg/connectors/generic"
)

func TestGenericRunsUserSpec(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"values": [[1767225600, 7], [1767312000, 8]]}`)
	}))
	defer srv.Close()

	userSpec := "base_url: " + srv.URL + "\nrequest: {path: /data}\n" +
		"response: {format: json, list: 'values[*]', timestamp: {path: '[0]', format: epoch}, value: {path: '[1]'}}\n"

	c := generic.New()
	frames, err := c.Query(context.Background(), connectors.QueryParams{
		Params: map[string]string{"spec": userSpec},
	}, connectors.ConnectorConfig{})
	require.NoError(t, err)
	require.Len(t, frames, 1)
	v0, err := frames[0].Fields[1].FloatAt(0)
	require.NoError(t, err)
	require.Equal(t, float64(7), v0)
	v1, err := frames[0].Fields[1].FloatAt(1)
	require.NoError(t, err)
	require.Equal(t, float64(8), v1)
}

func TestGenericRejectsSpecUrl(t *testing.T) {
	_, err := generic.New().Query(context.Background(), connectors.QueryParams{
		Params: map[string]string{"specUrl": "http://169.254.169.254/latest/meta-data"},
	}, connectors.ConnectorConfig{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "spec")
}
