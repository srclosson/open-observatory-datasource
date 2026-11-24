Build **OpenObservatory**, an extensible Grafana backend datasource plugin (Go + TypeScript/React) that unifies free public time series data sources into standard Grafana data frames (`Time`, `Value`, and key-value label fields), provides panel-suitability metadata for visual exploration, and makes it straightforward for open-source contributors to add new online data connectors.

### Core Requirements

1. **Extensible Connector Architecture (Plugin-First for Contributors):**
   - Define a clear `Connector` interface in Go (e.g., `ID()`, `Metadata()`, `ValidateConfig()`, `HealthCheck()`, `DiscoverParameters()`, `DiscoverSeries()`, `Query()`, and `RecommendPanels()`).
   - Support **both** contributor paths:
     - **Declarative connectors** (JSON/YAML definitions specifying base URL, auth mode, rate/cache defaults, request template with `$__from`/`$__to`/`$__interval` and template variables, response extraction paths, timestamp/value mappings, and label extraction rules) so simple REST/JSON/CSV/GeoJSON feeds can be added with minimal boilerplate.
     - **Code-based connectors** implementing the `Connector` interface and registering through a single central registry (`connectors/registry.go`) so contributors can add custom parsers (XML, Protobuf, SDMX, GeoJSON features, custom auth/pagination) in isolated packages without modifying core query orchestration.
   - Include a built-in **Generic HTTP/JSON/CSV Connector** so users can test arbitrary public endpoints immediately.
   - Ship 3–4 starter connectors with zero-auth or easy public access (such as weather/atmospheric, seismic/events, economic/FX, or public activity feeds) to demonstrate both declarative and code-based patterns.

2. **Normalized Time Series Output & Key-Value Metadata:**
   - Normalize outputs into Grafana `data.Frame` series with a `Time` (`time.Time`) field, a numeric `Value` (`float64`) field (handling missing/null values cleanly), and key-value string fields/labels for metadata (such as `source`, `connector_id`, `parameter`, `unit`, `location_id`, `lat`, `lon`, `country`, `frequency`).
   - Attach **frame metadata / custom fields** describing available label keys, measurement semantics (`gauge`, `counter`, `event`, `geo_point`, `distribution`), and units so Grafana panels and dashboard tools can inspect them.

3. **Grafana Backend & React Query Editor:**
   - Implement `CheckHealth`, `QueryData` (with per-source/per-query caching, respectful rate-limit/retry handling, and actionable error messages), and `CallResource` endpoints (`/connectors`, `/parameters`, `/series`, `/panel-hints`) to power dynamic dropdowns and metadata previews in the React Query Editor.
   - Support Grafana dashboard variables (`$var`) and time macros (`$__from`, `$__to`, `$__interval`) across connector parameters.

4. **Panel Suitability & Visual Exploration:**
   - Because a Grafana datasource cannot directly force a user's panel type inside a query response, return **panel suitability metadata** (recommended Grafana panel IDs such as `timeseries`, `geomap`, `state-timeline`, `heatmap`, `stat`, `table`, suggested field config like `unit` and `custom.drawStyle`, and a short curiosity/exploration prompt for the dataset).
   - Include a helper/export function that takes a query + suitability metadata and generates a starter Grafana dashboard JSON (with sliceable template variables for metadata labels and a sensible mix of panels for curious exploration).

5. **Contributor Docs, Layout & Tests:**
   - Organize the repository cleanly (`pkg/connectors/...`, `pkg/plugin/...`, `src/...`, `docs/CONTRIBUTING_CONNECTOR.md`, `provisioning/...`, `README.md`).
   - Write a step-by-step `CONTRIBUTING_CONNECTOR.md` guide showing how an open-source contributor adds a new data source in under 15 minutes.
   - Include unit tests covering the connector registry, declarative and code-based normalizers, caching/error handling, and panel-recommendation rules.
