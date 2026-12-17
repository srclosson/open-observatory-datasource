# Changelog

## 1.4.0 (2026-12-16)

First public release.

- Connectors: Google Data Commons, World Bank, NASA POWER, Statistics Canada, Bank of Canada, USGS earthquakes, NWS, Environment Canada, CWOP personal weather stations, a weather router by station id, CKAN open-data catalogs, and a generic JSON/CSV connector.
- Data Commons topic browser and measure search, with availability checks for the chosen place.
- Place picker with geocoder search and a map for location-based editors.
- Health check no longer requires an API key; it warns when the Data Commons key is missing.
- Weather Desk and Weather Station example dashboards, built from standard Grafana panels and provisioned by `docker compose up`. They use whichever Open Observatory datasource is installed.
- Requests from the generic and CKAN connectors to private and internal addresses are blocked unless `OPENOBSERVATORY_ALLOW_PRIVATE_NETWORKS=true`.
