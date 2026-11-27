package netguard

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAllowed(t *testing.T) {
	for ip, want := range map[string]bool{
		"8.8.8.8":          true,
		"2606:4700::1111":  true,
		"127.0.0.1":        false,
		"10.1.2.3":         false,
		"172.16.0.1":       false,
		"192.168.1.1":      false,
		"169.254.169.254":  false, // cloud metadata
		"100.64.0.1":       false,
		"0.0.0.0":          false,
		"::1":              false,
		"fd00::1":          false,
		"fe80::1":          false,
		"::ffff:127.0.0.1": false,
	} {
		assert.Equal(t, want, Allowed(net.ParseIP(ip)), ip)
	}
}

func TestClientBlocksLoopbackUnlessAllowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") }))
	defer srv.Close()

	_, err := NewClient(5 * time.Second).Get(srv.URL)
	require.Error(t, err)
	var blocked *BlockedError
	assert.ErrorAs(t, err, &blocked)
	assert.Contains(t, err.Error(), "refusing to connect to 127.0.0.1")

	t.Setenv(AllowPrivateEnv, "true")
	resp, err := NewClient(5 * time.Second).Get(srv.URL)
	require.NoError(t, err)
	resp.Body.Close()
}
