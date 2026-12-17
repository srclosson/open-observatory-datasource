# Open Observatory

Public data in Grafana, without writing glue code. Open Observatory is a backend data source that turns public statistics, science and weather APIs into Grafana data frames, with a query editor for each source.

## Connectors

| Connector                       | What you get                                                                                             | Key needed                                                               |
| ------------------------------- | -------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------ |
| **Google Data Commons**         | Browse the topic tree or search measures for any place, with place picker and per-child-place breakdowns | Free key from [apikeys.datacommons.org](https://apikeys.datacommons.org) |
| **World Bank**                  | World Development Indicators by country or region                                                        | No                                                                       |
| **NASA**                        | POWER daily climate and solar data for any point on Earth                                                | No                                                                       |
| **Statistics Canada**           | Any StatCan table (Web Data Service)                                                                     | No                                                                       |
| **Bank of Canada**              | Valet series: exchange rates, policy rate, bond yields                                                   | No                                                                       |
| **USGS Earthquakes**            | Earthquake catalog with magnitude filters                                                                | No                                                                       |
| **Weather: NWS**                | US station observations and active alerts                                                                | No                                                                       |
| **Weather: Environment Canada** | Canadian station observations and public weather alerts (MSC GeoMet)                                     | No                                                                       |
| **Weather: CWOP**               | Thousands of personal weather stations (Citizen Weather Observer Program via NOAA MADIS)                 | No                                                                       |
| **Weather (any network)**       | One query by station id: `eccc:CYOW`, `nws:KSEA`, `cwop:AS437`                                           | No                                                                       |
| **Open data catalogs (CKAN)**   | Datasets from government CKAN portals (open.canada.ca, data.gov and others)                              | No                                                                       |
| **Generic JSON / CSV**          | Any JSON or CSV URL, described with a small form; "Fetch sample" shows what you will get                 | Optional, for specs that use `${apiKey}`                                 |

Requests to private and loopback addresses are blocked, so the generic connector cannot be used to reach internal services. To allow them (for an API on your own network), set `OPENOBSERVATORY_ALLOW_PRIVATE_NETWORKS=true` in the Grafana server environment.

## Requirements

- Grafana 13.2 or later.

## Getting started

1. Install the plugin and add a new **Open Observatory** data source.
2. Optional: paste a Google Data Commons **Key** (not the Secret) if you want Data Commons queries. Everything else works without a key.
3. Click **Save & test**.
4. In a panel, pick a connector from the **Connector** list. Each connector has its own editor: search boxes for indicators, tables and stations; a place picker with a map for location-based sources.

### Provisioning

```yaml
apiVersion: 1
datasources:
  - name: Open Observatory
    type: stephclosson-openobservatory-datasource
    access: proxy
    secureJsonData:
      dataCommonsApiKey: ${DATACOMMONS_API_KEY}
```

### Example dashboards

The [`provisioning/dashboards/`](https://github.com/srclosson/open-observatory-datasource/tree/main/provisioning/dashboards) folder has a Weather Desk overview and a Weather Station view (Grafana dashboard v2 JSON). `docker compose up` loads them into an **Open Observatory** folder, next to a provisioned datasource.

## Data sources and licences

Data comes from the public APIs above and stays under each provider's terms, for example Open Government Licence – Canada (Statistics Canada, Environment Canada, Bank of Canada), CC BY 4.0 (World Bank, Data Commons), and public domain (NASA, USGS, NWS). Cite the source when you publish charts.

## Contributing and issues

Report bugs and request connectors at [GitHub issues](https://github.com/srclosson/open-observatory-datasource/issues).

## Development

```bash
npm install
npm run build        # frontend, webpack via .config/
mage -v buildAll     # backend binaries
npm run test:ci      # frontend tests
go test ./pkg/...    # backend tests
npm run server       # Grafana in Docker with the plugin loaded
npm run e2e          # Playwright end-to-end tests
```
