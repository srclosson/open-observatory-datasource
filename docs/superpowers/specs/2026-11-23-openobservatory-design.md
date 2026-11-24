# OpenObservatory — Design

Date: 2026-11-23 · Status: approved · Companion spec: `requirements.md`

## Intent

A Grafana datasource plugin that turns the world's free public time-series feeds into a
curiosity playground: one query editor, many feeds, normalized frames, panel suggestions, and
one-click starter dashboards. The design is judged by one question: **how cheap is the 5th,
10th, and 50th connector to add?** The user's driving goal is curiosity-driven exploration —
"the more connectors we have, the better" — not location-based dashboards.

## Goals

- One Grafana backend datasource plugin (Go backend + React query editor) exposing unified
  data frames: `Time` (time.Time), `Value` (float64, nulls clean), and string label fields
  (`source`, `connector_id`, `parameter`, `unit`, `location_id`, `lat`, `lon`, `country`,
  `frequency`, …).
- Two contributor paths behind a central registry:
  - **Declarative connectors** (YAML) for simple REST feeds (JSON/CSV/GeoJSON).
  - **Code-based connectors** (Go `Connector` interface) for custom parsing, auth, pagination.
- Built-in **Generic HTTP/JSON/CSV connector** usable immediately against arbitrary public endpoints.
- **4 starter connectors** covering different domains, plus the generic.
- **Panel suitability metadata** (recommended panel IDs, field config, curiosity prompt) and a
  starter-dashboard JSON generator.
- `docs/CONTRIBUTING_CONNECTOR.md`: add a new source in under 15 minutes.
- Unit tests: registry, declarative + code normalizers, caching/error handling, panel hints.

## Non-goals

- Private data or complex auth (no OAuth). Public endpoints only; optional API key for the
  generic connector via Grafana secure fields.
- Data persistence beyond an in-memory cache.
- Forcing panel types — suggestions only.
- Marketplace distribution, CI/CD, or provisioning automation beyond an example.

## Anti-goals (this fails if…)

- Adding a connector requires editing core query orchestration.
- Errors are just "upstream 500" with no actionable hint.
- The declarative format can't express something that quietly forces every new connector to
  be code-based (leaky abstraction).
- Default panels look like raw tables — exploration must feel visual.

## Constraints

- Free, zero-auth (or trivially public) sources only; rate limits respected: per-connector TTL
  cache, per-connector rate limiter, Retry-After honored.
- Grafana Go plugin SDK (`grafana-plugin-sdk-go`), React 18 + `@grafana/data` / `@grafana/runtime`.
- Frame metadata must expose: available label keys, measurement semantics
  (`gauge` | `counter` | `event` | `geo_point` | `distribution`), and units, so panels and
  dashboard tooling can inspect them.
- Time macros (`$__from`, `$__to`, `$__interval`) and dashboard variables (`$var`) work across
  connector parameters.

## Approaches (decided)

| Option | Trade-off | Verdict |
|---|---|---|
| **A. Declarative-first** | Main path is a strong YAML engine; code interface is the escape hatch; generic connector = engine + user config. Cost: the engine must be expressive enough to earn its keep. | **Chosen** — makes "more is better" cheap; matches the 15-minute contributor goal. |
| B. Code-first | Every connector a Go package; declarative is a thin adapter. More control, but each connector costs an engineer — fights the goal. | Rejected |
| C. Go submodule per connector | Maximum isolation. Build/release overhead per connector slows the 15-minute goal. | Rejected |

## Architecture

```
open-observatory-datasource/
├── go.mod                       # single Go module
├── pkg/
│   ├── connectors/
│   │   ├── registry.go          # Register/Get/All; duplicate ID panics
│   │   ├── connector.go         # Connector interface + shared types
│   │   ├── declarative/         # YAML loader + fetch/extract/normalize engine
│   │   ├── generic/             # built-in generic HTTP/JSON/CSV (declarative, user config)
│   │   └── usgs-earthquakes/    # code-based starter (GeoJSON features)
│   ├── plugin/
│   │   ├── datasource.go        # QueryData, CheckHealth, CallResource
│   │   ├── cache.go             # TTL cache + per-connector rate limiting
│   │   ├── hints.go             # panel suitability metadata
│   │   └── dashboard.go         # starter dashboard JSON generator (Go helper)
│   └── frames/                  # normalization helpers (Time/Value/labels, nulls, metadata)
├── connectors/                  # shipped declarative definitions (bundled in plugin zip)
│   ├── open-meteo.yml
│   ├── frankfurter-fx.yml
│   └── wikipedia-pageviews.yml
├── src/                         # React: QueryEditor, ConfigEditor, hints UI, plugin.json
├── provisioning/                # example datasource provisioning
├── docs/CONTRIBUTING_CONNECTOR.md
└── README.md
```

### Registry & interface

```go
type Connector interface {
    ID() string
    Metadata() ConnectorMetadata        // name, description, docs, defaults
    ValidateConfig(cfg ConnectorConfig) error
    HealthCheck(ctx context.Context) (Health, error)
    DiscoverParameters(ctx context.Context) []Parameter       // typed, with defaults + $var note
    DiscoverSeries(ctx context.Context, p QueryParams) ([]SeriesInfo, error)
    Query(ctx context.Context, q QueryParams) ([]*data.Frame, error)
    RecommendPanels(frames []*data.Frame) []PanelHint         // panel IDs, field config, prompt
}
```

`Register` panics on duplicate IDs (loud, at startup — good contributor feedback).

### Query flow

React QueryEditor → `QueryData` (JSON: `connectorId`, `params`, `timeRange`) → registry lookup
→ cache check (key: connector + normalized query + time bucket) → upstream fetch (rate limit,
10s default timeout, max 2 retries with backoff, Retry-After honored, stale-while-revalidate on
429) → normalize to frames + metadata → return frames and panel hints in the response.

### Declarative format (YAML)

Shipped in `connectors/`, bundled in the plugin zip; optional override directory via env
`OPENOBSERVATORY_CONNECTORS_DIR` so self-hosters can drop in new YAMLs without rebuilding.
Fields: `id`, `name`, `base_url`, `defaults` (`cache_ttl`, `rate_limit`, `timeout`),
`request` (`method`, `path`, `params` with `$var` and `$__from`/`$__to`/`$__interval`
interpolation), `response` (`format: json|csv|geojson`, extraction paths for list items,
`timestamp`, `value`, `labels` map), `metadata` (`unit`, `semantics`, `frequency`),
`panels` (hints), `curiosity` (prompt text).

### Starter connectors (my pick, not user-selected)

| Connector | Path | Why |
|---|---|---|
| Open-Meteo weather/archive | declarative | zero-auth, simple JSON, lat/lon + daily series |
| Frankfurter FX | declarative | zero-auth economics, tiny clean JSON |
| Wikipedia pageviews | declarative | zero-auth cultural "what is the world looking at" feed |
| USGS earthquakes | **code-based** | GeoJSON features; demonstrates geo_point/event semantics, custom extraction, geomap + state-timeline hints |

Plus the built-in generic HTTP/JSON/CSV connector.

### Caching & rate limiting

In-memory TTL cache keyed by (connector ID, normalized query); default TTL 60s,
connector-overridable. Per-connector token-bucket limiter (default ~2 req/s). Retries: max 2,
exponential backoff, Retry-After honored; on 429 serve stale if available.

### Panel hints & dashboard generator

`RecommendPanels` returns `{panelId, fieldConfig, reason}` + a short curiosity prompt.
CallResource endpoints: `/connectors`, `/parameters`, `/series`, `/panel-hints`,
`/dashboard` (generates starter dashboard JSON). Go helper `plugin.GenerateDashboard(query,
hints)` uses a **rule engine over a set of curated panel templates**: measurement semantics
drive selection (e.g. `geo_point`/`event` → geomap + state-timeline, `gauge` → timeseries +
stat, `counter` → timeseries + stat with growth rate, `distribution` → heatmap), plus template
variables sliced from `DiscoverSeries` label values. The rules and template layout are
documented so contributors can predict what a starter dashboard looks like.

### Error handling

Actionable messages: which connector, which upstream, HTTP status, and a hint
(e.g. "param `date` expects YYYY-MM-DD" / "upstream rate limited — stale value served, retries
in 60s"). `CheckHealth` pings one cheap endpoint per registered connector.

### React

- **QueryEditor**: connector dropdown (`/connectors`) → parameter form with `$var` support
  (`/parameters`) → series preview with metadata labels (`/series`) → hints card with
  curiosity prompt and "Generate starter dashboard" button (`/panel-hints`, `/dashboard`).
- **ConfigEditor**: optional API key (secure field) for the generic connector.
- UI built exclusively on `@grafana/ui` + `@grafana/runtime` (no third-party component
  libraries) so the plugin renders as a first-class Grafana citizen.

### Declarative extraction syntax

Simple **dotted-path notation** first (`data.items.value`), extended with a small,
documented indexing subset: `items[0]` (literal index), `items[*]` (iterate array → multiple
frames/series). No full JSONPath; the exact grammar and examples live in
`CONTRIBUTING_CONNECTOR.md`.

### Tests

Registry (register/lookup/duplicate-ID panic). Declarative normalizers: JSON/CSV/GeoJSON
fixtures, null handling, label extraction. Cache: TTL expiry, 429/Retry-After, stale serving.
Panel hint rules. Dashboard generator output shape (valid Grafana dashboard JSON). Generic
connector end-to-end against `httptest` server.

## Decided in review (user-approved)

- **Extraction syntax**: dotted-path + small indexing subset (`[0]`, `[*]`), no full JSONPath.
- **SDK**: latest stable Grafana plugin SDK; standard `grafana plugin` tooling scaffold.
- **React UI**: `@grafana/ui` only, no third-party component libraries.
- **Dashboard generator**: rule engine (semantics-driven) over curated panel templates,
  not a single fixed layout.
- **Provisioning example**: ships the real starter connector YAMLs (not a skeleton), so it
  just works out of the box.

## My calls (made, not asked — correct me if wrong)

- YAML as the declarative format (JSON-compatible tooling is available).
- Starter picks above (weather, FX, pageviews, earthquakes) — chosen for zero-auth, stability,
  and domain diversity; Open-Meteo over NOAA for simpler zero-auth access.
- Cache/rate-limit defaults above.
- Single Go module, not per-connector submodules.
- Env-var override dir for connector definitions.

## Left to the builder

- React component structure and styling details within Grafana's design language.
- README, provisioning example content, and dashboard-generator aesthetic (panel layout mix).
