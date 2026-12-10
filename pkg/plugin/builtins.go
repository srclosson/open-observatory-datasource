package plugin

import (
	"sync"

	"github.com/openobservatory/openobservatory/pkg/connectors"
	"github.com/openobservatory/openobservatory/pkg/connectors/boc"
	"github.com/openobservatory/openobservatory/pkg/connectors/ckan"
	"github.com/openobservatory/openobservatory/pkg/connectors/cwop"
	"github.com/openobservatory/openobservatory/pkg/connectors/datacommons"
	"github.com/openobservatory/openobservatory/pkg/connectors/eccc"
	"github.com/openobservatory/openobservatory/pkg/connectors/generic"
	"github.com/openobservatory/openobservatory/pkg/connectors/nasa"
	"github.com/openobservatory/openobservatory/pkg/connectors/nws"
	"github.com/openobservatory/openobservatory/pkg/connectors/statcan"
	"github.com/openobservatory/openobservatory/pkg/connectors/usgs"
	"github.com/openobservatory/openobservatory/pkg/connectors/weather"
	"github.com/openobservatory/openobservatory/pkg/connectors/worldbank"
	"github.com/openobservatory/openobservatory/pkg/geocode"
)

var (
	registerOnce sync.Once

	// Catalog connectors are shared by the registry (queries) and every
	// datasource instance (editor searches), so their caches are too.
	statcanConnector = statcan.New()
	bocConnector     = boc.New()
	ckanConnector    = ckan.New()
	worldbankConn    = worldbank.New()
	ecccConn         = eccc.New()
	dataCommonsConn  = datacommons.New()
	geocoder         = geocode.New() // editor place picker, not a connector
	nwsConn          = nws.New()
	cwopConn         = cwop.New()
)

// RegisterBuiltins registers the code-based connectors compiled into the
// plugin. It is idempotent, so every datasource instance can call it.
func RegisterBuiltins() {
	registerOnce.Do(func() {
		connectors.Register(usgs.New())
		connectors.Register(generic.New())
		connectors.Register(dataCommonsConn)
		connectors.Register(statcanConnector)
		connectors.Register(bocConnector)
		connectors.Register(ckanConnector)
		connectors.Register(worldbankConn)
		connectors.Register(nasa.New())
		connectors.Register(nwsConn)
		connectors.Register(ecccConn)
		connectors.Register(cwopConn)
		connectors.Register(weather.New(nwsConn, ecccConn, cwopConn))
	})
}
