package memo

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCacheReloadsAfterTTLAndSkipsErrors(t *testing.T) {
	now := time.Unix(0, 0)
	c := New[string, int](time.Minute)
	c.now = func() time.Time { return now }
	calls := 0
	load := func() (int, error) { calls++; return calls, nil }

	_, err := c.Get("k", func() (int, error) { return 0, errors.New("down") })
	require.Error(t, err)
	v, _ := c.Get("k", load)
	require.Equal(t, 1, v)
	v, _ = c.Get("k", load)
	require.Equal(t, 1, v, "fresh entry is reused")
	now = now.Add(2 * time.Minute)
	v, _ = c.Get("k", load)
	require.Equal(t, 2, v, "stale entry is reloaded")
}
