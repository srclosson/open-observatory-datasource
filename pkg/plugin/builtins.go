package plugin

import (
	"sync"

	"github.com/openobservatory/openobservatory/pkg/connectors"
	"github.com/openobservatory/openobservatory/pkg/connectors/datacommons"
	"github.com/openobservatory/openobservatory/pkg/connectors/generic"
	"github.com/openobservatory/openobservatory/pkg/connectors/usgs"
)

var registerOnce sync.Once

// RegisterBuiltins registers the code-based connectors compiled into the
// plugin. It is idempotent, so every datasource instance can call it.
func RegisterBuiltins() {
	registerOnce.Do(func() {
		connectors.Register(usgs.New())
		connectors.Register(generic.New())
		connectors.Register(datacommons.New())
	})
}
