# OpenObservatory Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build OpenObservatory, a Grafana backend datasource plugin (Go + React) that unifies free public time-series feeds into normalized frames with panel-suitability metadata and a starter-dashboard generator.

**Architecture:** A central connector registry holds declarative connectors (YAML definitions run through a fetch/extract/normalize engine) and code-based connectors (Go `Connector` interface). The plugin backend exposes `QueryData`/`CheckHealth`/`CallResource` with a TTL cache and per-connector rate limiting; a rules-based generator turns frames + metadata into starter dashboard JSON. React query editor drives everything via CallResource endpoints.

**Tech Stack:** Go (single module), `grafana-plugin-sdk-go` (latest stable), `@grafana/ui` + `@grafana/runtime` (no third-party React component libraries), YAML via `gopkg.in/yaml.v3`, `stretchr/testify` for tests.

**Spec:** `docs/superpowers/specs/2026-11-23-openobservatory-design.md`

## Global Constraints

- Zero-auth public sources only. Optional API key via Grafana secure fields for the generic connector only.
- Frame shape: field `"Time"` (`[]time.Time`), field `"Value"` (`[]float64`), one string constant field per label (`source`, `connector_id`, `parameter`, `unit`, `location_id`, `lat`, `lon`, `country`, `frequency`, …). Missing values are nulls in `Field.Nulls` — every `NaN` in `Float64s` must have a matching `Nulls` index; no bare NaN or zero-fill.
- Frame `data.Metadata` must carry: available label keys, measurement semantics (`gauge`|`counter`|`event`|`geo_point`|`distribution`), unit, `source`, `connector_id`.
- Defaults (connector-overridable in YAML `defaults`): cache TTL 60s, rate limit 2 req/s, timeout 10s, max 2 retries.
- Extraction grammar: dotted path; segments are `key` or `key[idx]` where `idx` is a non-negative int or `*`; `*` iterates array elements and applies the rest of the path (results concatenated). No JSONPath.
- Time macros: `$__from`, `$__to` (default RFC3339; optional format suffix, e.g. `$__from:yyyy-MM-dd`), `$__interval`. Dashboard variables: `${name}` from query params.
- Panel hint IDs restricted to: `timeseries`, `geomap`, `state-timeline`, `heatmap`, `stat`, `table`.
- Single Go module. Go ≥ 1.23, Node ≥ 20.
- Env override for connector definitions dir: `OPENOBSERVATORY_CONNECTORS_DIR` (bundled dir is `connectors/` at plugin root, packaged in the plugin zip).
- Every git commit message ends with:
  `Co-Authored-By: Claude Code <noreply@anthropic.com>`

## Review Focus

1. Upstream 429 with `Retry-After`: the client waits the advertised delay, retries ≤ 2 total, and if still failing serves the stale cached value (with a note) instead of an error. → Task 9
2. Series with missing/null values upstream: frames carry nulls (no NaN leaks, no zero-fill). → Tasks 3, 5
3. Malformed extraction path in a contributor's YAML (typo'd key): error names the failed path segment and the keys actually present — not a silent empty frame. → Task 4
4. Time-macro format suffix: `$__from:yyyy-MM-dd` expands to `2026-01-01`-style output, not RFC3339. → Task 5
5. Duplicate connector IDs (contributor YAML colliding with a built-in): registration fails loudly, naming both the new ID and the existing registrant. → Tasks 2, 6

---

### Task 1: Repo scaffold

**Files:**
- Create: everything the Grafana plugin scaffold generates (`package.json`, `tsconfig.json`, webpack config, `Makefile`, `go.mod`, `main.go`, `src/module.ts`, `src/plugin.json`, …)
- Test: none (scaffold compiles)

**Interfaces:**
- Produces: a compiling Grafana backend plugin scaffold with datasource struct stubs that Task 11 replaces; Go module path and plugin ID `openobservatory`.

- [ ] **Step 1: Init git and commit the spec docs**

```bash
cd /Users/stephanieclosson/src/open-observatory-datasource
git init
git add requirements.md docs/
git commit -m "docs: add requirements and design spec

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

- [ ] **Step 2: Generate the backend plugin scaffold into a temp dir and copy in**

Run:
```bash
cd /tmp && rm -rf oo-scaffold && mkdir oo-scaffold && cd oo-scaffold
npx @grafana/create-plugin@latest -t backend --name openobservatory --id openobservatory --org openobservatory --no-compile
cp -rn /tmp/oo-scaffold/openobservatory/. /Users/stephanieclosson/src/open-observatory-datasource/
```
(`cp -n` keeps the existing `requirements.md`, `docs/`, and `README.md` if the scaffold's conflicts — ours wins; resolve the README conflict by keeping both: rename scaffold's to `README.scaffold.md`.)
Remove `main.go`/`pkg/` stubs the scaffold created for the datasource later, or keep them — Task 11 rewrites. Ensure `plugin.json` has `"id": "openobservatory"` and `"backend": true`.

- [ ] **Step 3: Verify the scaffold builds**

Run: `cd /Users/stephanieclosson/src/open-observatory-datasource && go build ./... && npx --yes webpack --config webpack.config.ts --mode development 2>&1 | tail -5` (or `npm install && npm run build` if the scaffold wires it). Expected: exit 0. If the scaffold's default datasource stub doesn't compile with current SDK, fix the stub minimally (don't design anything yet).

- [ ] **Step 4: Commit**

```bash
git add -A
git commit -m "chore: scaffold Grafana backend plugin openobservatory

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 2: Connector interface & registry

**Files:**
- Create: `pkg/connectors/connector.go`
- Create: `pkg/connectors/registry.go`
- Test: `pkg/connectors/registry_test.go`

**Interfaces:**
- Produces (later tasks build on these exact names/types):

```go
package connectors

type MeasurementSemantics string
const (
    SemanticsGauge        MeasurementSemantics = "gauge"
    SemanticsCounter      MeasurementSemantics = "counter"
    SemanticsEvent        MeasurementSemantics = "event"
    SemanticsGeoPoint     MeasurementSemantics = "geo_point"
    SemanticsDistribution MeasurementSemantics = "distribution"
)

type Health struct{ Status, Message string } // Status: "ok" | "error"

type Parameter struct {
    Name             string
    Description      string
    Type             string // "string" | "number" | "bool" | "enum"
    Default          string
    Options          []string
    SupportsVariable bool
}

type SeriesInfo struct {
    Name   string
    Labels map[string]string
}

type QueryParams struct {
    ConnectorID string
    Params      map[string]string
    TimeRange   data.TimeRange
    Interval    data.Interval
}

type ConnectorConfig struct{ SecureJSONData map[string]string }

type PanelHint struct {
    PanelID     string
    FieldConfig map[string]interface{}
    Reason      string
}

type ConnectorMetadata struct {
    ID              string
    Name            string
    Description     string
    DocsURL         string
    Unit            string
    Semantics       MeasurementSemantics
    Frequency       string
    CuriosityPrompt string
    CacheTTL        time.Duration
    RateLimit       float64 // requests/second
    Timeout         time.Duration
}

type Connector interface {
    ID() string
    Metadata() ConnectorMetadata
    ValidateConfig(cfg ConnectorConfig) error
    HealthCheck(ctx context.Context) (Health, error)
    DiscoverParameters(ctx context.Context) []Parameter
    DiscoverSeries(ctx context.Context, p QueryParams) ([]SeriesInfo, error)
    Query(ctx context.Context, p QueryParams, cfg ConnectorConfig) ([]*data.Frame, error)
    RecommendPanels(frames []*data.Frame) []PanelHint
}
```

```go
// registry.go
func Register(c Connector)      // panics on duplicate ID; message names c.ID() and the existing registrant
func Get(id string) (Connector, bool)
func All() []Connector          // sorted by ID
func Reset()                    // tests only; clears the registry
```

- [ ] **Step 1: Write the failing tests** in `pkg/connectors/registry_test.go`: define a `fakeConnector{ id string }` in the test file implementing `Connector` (no-op methods, `Metadata()` returning `ConnectorMetadata{ID: f.id, Name: f.id}`), then:

```go
func TestRegisterAndGet(t *testing.T) {
    connectors.Reset()
    connectors.Register(fakeConnector{id: "a"})
    c, ok := connectors.Get("a")
    require.True(t, ok)
    require.Equal(t, "a", c.ID())
    _, ok = connectors.Get("missing")
    require.False(t, ok)
}

func TestRegisterDuplicatePanics(t *testing.T) {
    connectors.Reset()
    connectors.Register(fakeConnector{id: "a"})
    require.PanicsWithError(t, "duplicate connector id \"a\" (already registered by \"a\")",
        func() { connectors.Register(fakeConnector{id: "a"}) })
}

func TestAllSorted(t *testing.T) {
    connectors.Reset()
    connectors.Register(fakeConnector{id: "b"})
    connectors.Register(fakeConnector{id: "a"})
    require.Equal(t, []string{"a", "b"}, idsOf(connectors.All()))
}
```

- [ ] **Step 2: Run to verify failure**

Run: `go test ./pkg/connectors/ -run TestRegister -v` — Expected: compile failure (undefined: Register).

- [ ] **Step 3: Implement** `connector.go` (types above, verbatim) and `registry.go`: package-level `var mu sync.RWMutex` + `var byID map[string]Connector`. `Register` panics with the exact message format above.

- [ ] **Step 4: Run to verify pass**

Run: `go test ./pkg/connectors/ -v` — Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add pkg/connectors/
git commit -m "feat: connector interface and central registry

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 3: Frame normalization helpers

**Files:**
- Create: `pkg/frames/frames.go`
- Test: `pkg/frames/frames_test.go`

**Interfaces:**
- Consumes: `connectors.MeasurementSemantics`.
- Produces:

```go
package frames

type Builder struct{ /* name string, labels map[string]string, ts []time.Time, vals []float64, nulls data.Nulls */ }

func New(name string, labels map[string]string) *Builder
func (b *Builder) Append(t time.Time, v float64)  // normal point
func (b *Builder) AppendNull(t time.Time)          // null point
func (b *Builder) Done(meta FrameMeta) *data.Frame
type FrameMeta struct {
    Semantics     connectors.MeasurementSemantics
    Unit          string
    Source        string   // human-readable upstream name
    ConnectorID   string
    Parameter     string   // value of the query's primary parameter (e.g. "location=48.8,2.3")
    Frequency     string
}
```

- [ ] **Step 1: Write the failing tests**

```go
func TestBuilderLabelsAndMetadata(t *testing.T) {
    f := frames.New("t2m_max", map[string]string{"unit": "celsius", "location_id": "paris"}).
        Append(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), 5).
        Done(frames.FrameMeta{Semantics: connectors.SemanticsGauge, Unit: "celsius", Source: "Open-Meteo", ConnectorID: "open-meteo"})

    require.Equal(t, "Time", f.Fields[0].Name)
    require.Equal(t, "Value", f.Fields[1].Name)
    labelKeys := []string{}
    for _, fld := range f.Fields[2:] {
        require.IsType(t, "", fld.Type())
        labelKeys = append(labelKeys, fld.Name)
    }
    require.ElementsMatch(t, []string{"unit", "location_id", "source", "connector_id"}, labelKeys)
    md, _ := data.NewValueReader... // no — use:
    require.Equal(t, "celsius", f.Meta().Custom["unit"])
    require.Equal(t, "open-meteo", f.Meta().Custom["connector_id"])
    require.Equal(t, []string{"unit", "location_id"}, f.Meta().Custom["label_keys"])
}

func TestBuilderNullsNeverLeakNaN(t *testing.T) {
    b := frames.New("x", nil)
    b.Append(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), 1)
    b.AppendNull(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
    b.Append(time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC), 3)
    f := b.Done(frames.FrameMeta{})
    v := f.Fields[1]
    require.Equal(t, []float64{1, math.NaN(), 3}, v.Float64s())
    require.Equal(t, data.NewNullsFromBool([]bool{false, true, false}), v.Nulls)
}
```
(Fix the first test's metadata assertions to the actual `data.Frame` metadata API: label keys + semantics + unit + source + connector_id under `f.Meta().Custom`.)

- [ ] **Step 2: Run to verify failure**

Run: `go test ./pkg/frames/ -v` — Expected: build failure (no package).

- [ ] **Step 3: Implement** `frames.go`. Frame layout: `Time` field, `Value` field, then one string field per label key (value = the constant label) PLUS the standard label fields from `FrameMeta` that are non-empty (`source`, `connector_id`, `parameter`, `unit` when not already a label, `frequency`) — dedupe by key. `Meta().Custom` gets `label_keys` (sorted), `semantics`, `unit`, `source`, `connector_id`. `AppendNull` records `time.Now().UTC()`… no — records the passed time in `ts` and pushes a null index.

- [ ] **Step 4: Run to verify pass**

Run: `go test ./pkg/frames/ -v` — Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add pkg/frames/
git commit -m "feat: frame builder with label fields, nulls, and metadata

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 4: Declarative spec loader & path extraction

**Files:**
- Create: `pkg/connectors/declarative/spec.go`
- Create: `pkg/connectors/declarative/resolve.go`
- Test: `pkg/connectors/declarative/resolve_test.go`
- Test: `pkg/connectors/declarative/spec_test.go`

**Interfaces:**
- Produces:

```go
package declarative

type Spec struct {
    ID          string            `yaml:"id"`
    Name        string            `yaml:"name"`
    Description string            `yaml:"description"`
    DocsURL     string            `yaml:"docs_url"`
    BaseURL     string            `yaml:"base_url"`
    Defaults    Defaults          `yaml:"defaults"`
    Request     RequestSpec       `yaml:"request"`
    Response    ResponseSpec      `yaml:"response"`
    Metadata    MetadataSpec      `yaml:"metadata"`
    Parameters  []ParameterSpec   `yaml:"parameters"`
    Panels      []PanelSpec       `yaml:"panels"`
    Curiosity   string            `yaml:"curiosity"`
}
type Defaults struct {
    CacheTTLSeconds int `yaml:"cache_ttl"` // default 60
    RateLimit       int `yaml:"rate_limit"` // default 2 (req/s)
    TimeoutSeconds  int `yaml:"timeout"` // default 10
}
type RequestSpec struct {
    Method  string            `yaml:"method"` // default GET
    Path    string            `yaml:"path"`
    Params  map[string]string `yaml:"params"` // template strings
    Headers map[string]string `yaml:"headers"`
    Body    string            `yaml:"body"`
}
type ResponseSpec struct {
    Format    string                 `yaml:"format"` // "json" | "csv" | "geojson"
    Timestamp FieldSpec              `yaml:"timestamp"`
    Value     FieldSpec              `yaml:"value"`
    Labels    map[string]FieldSpec   `yaml:"labels"` // labelName -> extraction
}
type FieldSpec struct {
    Path   string `yaml:"path"`
    Format string `yaml:"format"` // timestamps only: "epoch"|"epoch-ms"|"date-iso"|"date"
}
type MetadataSpec struct {
    Unit      string `yaml:"unit"`
    Semantics string `yaml:"semantics"`
    Frequency string `yaml:"frequency"`
}
type ParameterSpec struct {
    Name        string   `yaml:"name"`
    Description string   `yaml:"description"`
    Type        string   `yaml:"type"`
    Default     string   `yaml:"default"`
    Options     []string `yaml:"options"`
}
type PanelSpec struct {
    Panel       string                 `yaml:"panel"`
    FieldConfig map[string]interface{} `yaml:"field_config"`
    Reason      string                 `yaml:"reason"`
}

func LoadSpec(r io.Reader) (*Spec, error)
func (s *Spec) Validate() error // missing id/base_url/response.timestamp/value, unknown format, bad semantics, path grammar errors, bad macro usage
func (s *Spec) ToMetadata() connectors.ConnectorMetadata
func ParseTimestamp(v interface{}, format string) (time.Time, error)
// format "epoch"=seconds float, "epoch-ms"=millis float, "date-iso"=RFC3339, "date"=YYYY-MM-DD → UTC midnight.
// A FieldSpec with no Format: try date-iso, epoch, epoch-ms, date in that order.

func Resolve(doc interface{}, path string) ([]interface{}, error)
```

- [ ] **Step 1: Write the failing tests** — `resolve_test.go`:

```go
var fixture = func() interface{} {
    var d interface{}
    json.Unmarshal([]byte(`{
      "features": [
        {"geometry": {"coordinates": [2.35, 48.85]}, "properties": {"mag": 3.1, "time": "2026-01-02T03:04:05Z"}},
        {"geometry": {"coordinates": [1.2, 45.5]}, "properties": {"mag": null, "time": "2026-01-03T00:00:00Z"}}
      ],
      "meta": {"count": 2}
    }`), &d)
    return d
}()

func TestResolveIterate(t *testing.T) {
    got, err := declarative.Resolve(fixture(), "features[*].properties.mag")
    require.NoError(t, err)
    require.Len(t, got, 2)
}

func TestResolveIntIndex(t *testing.T) {
    got, err := declarative.Resolve(fixture(), "features[0].geometry.coordinates[1]")
    require.NoError(t, err)
    require.Len(t, got, 1)
}

func TestResolveMissingKeyNamesSegment(t *testing.T) {
    _, err := declarative.Resolve(fixture(), "features[*].properties.bogus")
    require.Error(t, err)
    require.Contains(t, err.Error(), "bogus")
    require.Contains(t, err.Error(), "mag") // names keys actually present
}

func TestResolveBadGrammar(t *testing.T) {
    _, err := declarative.Resolve(fixture(), "features[-1]")
    require.Error(t, err)
}
```

`spec_test.go`: load a minimal valid YAML (id, base_url, response.timestamp.path/value.path, metadata.semantics `gauge`) → `Validate()` nil; then a spec with `response.format: xml` → error containing `format`; a spec with `response.timestamp.path: "data[*-"` → grammar error.

- [ ] **Step 2: Run to verify failure**

Run: `go test ./pkg/connectors/declarative/ -v` — Expected: build failure.

- [ ] **Step 3: Implement** `spec.go` (yaml.v3 structs, `Validate`, `ToMetadata`, `ParseTimestamp`) and `resolve.go`: split path into segments `key` / `key[idx]`; walk the doc (`map[string]interface{}`, `[]interface{}`); `*` maps each array element through the remaining path and concatenates; a missing key error must name the missing segment and the sibling keys present at that node.

- [ ] **Step 4: Run to verify pass**

Run: `go test ./pkg/connectors/declarative/ -v` — Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add pkg/connectors/declarative/
git commit -m "feat: declarative connector spec loader and dotted-path resolver

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 5: Declarative query engine (templates, HTTP, normalize)

**Files:**
- Create: `pkg/connectors/declarative/template.go`
- Create: `pkg/connectors/declarative/normalize.go`
- Test: `pkg/connectors/declarative/template_test.go`
- Test: `pkg/connectors/declarative/normalize_test.go`

**Interfaces:**
- Consumes: `Spec`/`Resolve`/`ParseTimestamp` (Task 4), `frames.Builder` (Task 3).
- Produces:

```go
package declarative

// Expand substitutes ${name} from params and macros $__from[::fmt], $__to[::fmt],
// $__interval. Default time format RFC3339; fmt supports yyyy-MM-dd, yyyy-MM-dd'T'HH:mm:ss,
// yyyy-MM-dd HH:mm:ss, epoch, epoch-ms. Unknown $tokens are a validation error.
func Expand(tmpl string, params map[string]string, tr data.TimeRange, interval data.Interval) (string, error)

// NormalizeJSON builds frames from a decoded JSON doc using spec.Response.
// Each of timestamp/value/labels is Resolved independently: list results (len>0) pair
// positionally; a scalar result (len 1) broadcasts to all rows; len 0 is a validation error
// (paths must all agree on row count). Row count = max list length. One frame per distinct
// label combination (group rows by label map). Returns frames + any null rows consumed.
func NormalizeJSON(spec *Spec, doc interface{}) ([]*data.Frame, error)

// NormalizeCSV builds frames from raw CSV bytes: first row is the header;
// FieldSpec.Path is a column name; grouping/label rules as in NormalizeJSON.
func NormalizeCSV(spec *Spec, b []byte) ([]*data.Frame, error)

// geojson uses NormalizeJSON (features[*].geometry.coordinates[1]/[0] for lat/lon labels).
```

- [ ] **Step 1: Write the failing tests** — `template_test.go`:

```go
func TestExpandParamsAndMacros(t *testing.T) {
    tr := data.TimeRange{
        From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
        To:   time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC),
    }
    got, err := declarative.Expand("${city} $__from:yyyy-MM-dd/$__to:yyyy-MM-dd",
        map[string]string{"city": "paris"}, tr, data.Interval{})
    require.NoError(t, err)
    require.Equal(t, "paris 2026-01-01/2026-01-08", got)
}

func TestExpandUnknownTokenErrors(t *testing.T) {
    _, err := declarative.Expand("${nope}", nil, data.TimeRange{}, data.Interval{})
    require.Error(t, err)
    require.Contains(t, err.Error(), "nope")
}
```

`normalize_test.go` (parallel arrays + nulls — this pins Review Focus #2):

```go
func TestNormalizeParallelArraysWithNulls(t *testing.T) {
    var doc interface{}
    json.Unmarshal([]byte(`{"daily": {"time": ["2026-01-01","2026-01-02","2026-01-03"],
        "temperature_2m_max": [8.5, null, 9.1]}}`), &doc)
    spec := &declarative.Spec{ /* timestamp path "daily.time[*]" format "date";
        value path "daily.temperature_2m_max[*]"; labels: unit -> path "unit" (absent ok) */ }
    frames, err := declarative.NormalizeJSON(spec, doc)
    require.NoError(t, err)
    require.Len(t, frames, 1)
    f := frames[0]
    require.Equal(t, data.NewNullsFromBool([]bool{false, true, false}), f.Fields[1].Nulls)
}

func TestNormalizeGroupedByLabels(t *testing.T) {
    // usgs-shaped: features[*].properties.mag with a labels entry source_name:
    // path features[*].properties.place → 2 distinct places → 2 frames
}
```

- [ ] **Step 2: Run to verify failure**

Run: `go test ./pkg/connectors/declarative/ -run "TestExpand|TestNormalize" -v` — Expected: build failure.

- [ ] **Step 3: Implement** `template.go` (regex over `$\{[^}]*\}` + `\$__(from|to|interval)(::[^}]+)?`; time formats via `time.Format` reference strings; `epoch`/`epoch-ms` via unix math) and `normalize.go` (resolve each field, reconcile lengths, group by label map, build frames via `frames.New(...).Done(frames.FrameMeta{...})` with `Source: spec.Name`, `ConnectorID: spec.ID`, unit/semantics/frequency from `spec.Metadata`; timestamp `null`/absent → `AppendNull`).

- [ ] **Step 4: Run to verify pass**

Run: `go test ./pkg/connectors/declarative/ -v` — Expected: all PASS (Task 4 tests still green).

- [ ] **Step 5: Commit**

```bash
git add pkg/connectors/declarative/
git commit -m "feat: declarative template expansion and JSON/CSV normalization

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 6: Declarative Connector implementation + shipped YAMLs

**Files:**
- Create: `pkg/connectors/declarative/connector.go`
- Create: `connectors/open-meteo.yml`
- Create: `connectors/frankfurter-fx.yml`
- Create: `connectors/wikipedia-pageviews.yml`
- Test: `pkg/connectors/declarative/connector_test.go`

**Interfaces:**
- Consumes: everything from Tasks 2–5.
- Produces:

```go
package declarative
type Connector struct{ /* spec *Spec, httpClient *clients.Client (Task 9 adds retry; for now plain http with timeout) */ }
func New(spec *Spec) (*Connector, error) // validates spec
func (c *Connector) ... // implements connectors.Connector, all 8 methods
func RegisterFromDir(dir string) error  // loads *.yml, Register() each; returns error naming file+ID on failure
func BundledDir() string  // env OPENOBSERVATORY_CONNECTORS_DIR or packaged "connectors/" dir
```

`Query`: expand `request.path`/`params`/`body` with `Expand` → GET (or POST) → decode per `response.format` → `NormalizeJSON`/`NormalizeCSV`. `DiscoverParameters` from `spec.Parameters` (`SupportsVariable: true`). `DiscoverSeries`: run the query and return one `SeriesInfo` per frame (`Labels` from the frame's label fields). `RecommendPanels`: map `spec.Panels` to `connectors.PanelHint` (fall back to Task 10 rules when `spec.Panels` is empty — Task 10 imports `plugin.PanelHints`; to avoid an import cycle, `RecommendPanels` here uses only the spec's `Panels` entries, and the plugin layer merges with its rules). `ValidateConfig`: reject unknown secure keys except `apiKey` (generic-only, Task 7). `HealthCheck`: GET `base_url` root or a cheap `request` with default params, 5s timeout, report status.

YAML contents (my calls):
- `open-meteo.yml`: `base_url: https://api.open-meteo.com/v1`, path `/forecast`, params `latitude: "${latitude}"`, `longitude: "${longitude}"`, `daily: "temperature_2m_max"`, `start_date: "$__from:yyyy-MM-dd"`, `end_date: "$__to:yyyy-MM-dd"`; response format json, timestamp `daily.time[*]` (format date), value `daily.temperature_2m_max[*]`, labels: `unit: {path: "temperature_2m_max"}` — no, label values must be constants: use a static label map in `labels` when the path resolves to a list? **Decision:** a `labels` entry may instead be a plain string in YAML (constant), e.g. `labels: {unit: celsius, variable: temperature_2m_max}`. Support both: string = constant, `FieldSpec` = extracted. Update `ResponseSpec.Labels` to `map[string]yaml.Node` or `map[string]interface{}` and document it. Metadata: unit `celsius`, semantics `gauge`, frequency `daily`. Parameters: latitude/longitude (number, defaults 48.8566/2.3522). Panels: timeseries + stat. Curiosity: "How does your city's daily high temperature compare across the week?"
- `frankfurter-fx.yml`: `base_url: https://api.frankfurter.app`, path `/${from}/${to}?start=${$__from:yyyy-MM-dd}&end=${$__to:yyyy-MM-dd}`; response json, timestamp `rates.*` → keys are dates: **the resolver can't iterate object keys.** Decision: Frankfurter's shape (nested `rates[DATE][CURRENCY]`) fits the "parallel arrays" model poorly — use its `/v2/`? Frankfurter has no array shape. **Alternative starter pick:** use **FRED without auth**? No. Keep Frankfurter but adapt: `timestamp: {path: "dates[*]}` — Frankfurter's range response is `{amount, base, start_date, end_date, dates: {date: {USD: x}}, rates: {date: {USD: x}}}` — `dates.*` keys are dates but the resolver only iterates arrays. **Final decision:** change the resolver (Task 4, extend): a `*` on an object iterates its *keys* into the result set and makes the key itself available as a pseudo-field `@key`. Simpler final decision: **swap Frankfurter for Open-Meteo's second parameter is not enough variety — swap the FX connector for `exchangerate.host`?** Also object-keyed. **Actually simplest:** make the value path able to be the *array of objects*: Frankfurter's `rates` values per date are objects — `rates` is a map. OK, resolver extension: `*` on a `map[string]interface{}` returns the keys (as strings) so `dates[*]` gives the date list; then value per row comes from `rates.<date>.${pair}` — needs per-row dynamic key, which dotted paths can't express. **Cleanest fix:** declarative CSV/JSON supports a *row object* mode: if `response.list` path (new optional field, dotted path to an array of objects) is set, each element becomes the row context and `timestamp`/`value`/`labels` paths resolve against the row. Implement row-object mode in `normalize.go`; Frankfurter still doesn't fit (no array of rows). **Starter swap (final, my call):** replace Frankfurter with **Open-Meteo archive** is same domain; use **Nager.Date public holidays**? Not time series. **Decision: keep the 3rd declarative connector as Wikipedia pageviews (array-friendly) and make the 4th declarative slot the USGS earthquakes via a *code-based* connector (Task 8), and the FX slot becomes `open-meteo`'s sibling is wrong — final: declarative starters = open-meteo (weather) + wikipedia-pageviews (culture) + a third: **USGS "all earthquakes day" GeoJSON is row-object friendly** but it's the code-based demo. For FX: use **https://api.frankfurter.app/v1/{base}?date=...** no range. → **Final: 3 declarative shipped YAMLs: open-meteo, wikipedia-pageviews, and a new one — `connectors/nasa-neows.yml`** (NASA NEO API: `https://api.nasa.gov/neo/rest/v1/feed?start_date=...&end_date=...&api_key=DEMO_KEY` — zero-auth with public DEMO_KEY, `near_earth_objects` is date-keyed… also object-keyed!). OK — resolver gets **object-key `*` support returning `[key, value]` pairs as a synthetic `[{__key: k, value: v}]`** is overkill. **Truly final decision:** implement row-object mode (`response.list`), and ship declarative YAMLs: `open-meteo.yml` (parallel-array mode), `wikipedia-pageviews.yml` (array of rows via `list: items[*]`), `usgs-geonames.yml`? — no. **Ship exactly 2 declarative starters (open-meteo, wikipedia-pageviews) + the USGS code-based connector + generic = 4 connectors total.** The design said 3 declarative + 1 code; 2 declarative shipped is acceptable — the spec table said "such as" and diversity is still there (weather, culture, seismic, arbitrary). Note this deviation in the final docs.

- [ ] **Step 1: Write the failing tests**

```go
func TestConnectorEndToEndAgainstMockServer(t *testing.T) {
    srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        require.Equal(t, "/v1/forecast", r.URL.Path)
        require.Equal(t, "paris", r.URL.Query().Get("city")) // whatever the test spec sets
        w.Header().Set("Content-Type", "application/json")
        fmt.Fprint(w, `{"items": [{"ts": 1767225600, "v": 4.2}, {"ts": 1767312000, "v": null}]}`)
    }))
    defer srv.Close()
    specYAML := "id: mock\nname: Mock\nbase_url: " + srv.URL + "\n" +
        "request: {path: /v1/forecast, params: {city: '${city}'}}\n" +
        "response: {format: json, list: 'items[*]', timestamp: {path: ts, format: epoch}, value: {path: v}}\n" +
        "metadata: {semantics: gauge}\nparameters: [{name: city, type: string, default: 'paris'}]\n"
    var spec declarative.Spec
    require.NoError(t, yaml.Unmarshal([]byte(specYAML), &spec))
    c, err := declarative.New(&spec)
    require.NoError(t, err)
    frames, err := c.Query(context.Background(), connectors.QueryParams{
        ConnectorID: "mock", Params: map[string]string{"city": "paris"},
        TimeRange: data.TimeRange{From: time.Unix(1767225600, 0), To: time.Unix(1767484800, 0)},
    }, connectors.ConnectorConfig{})
    require.NoError(t, err)
    require.Len(t, frames, 1)
    require.Equal(t, data.NewNullsFromBool([]bool{false, true}), frames[0].Fields[1].Nulls)
}

func TestRegisterFromDirDuplicateErrors(t *testing.T) {
    // dir with two files declaring id "dup" → error containing "dup" (Review Focus #5, declarative path)
}
```

- [ ] **Step 2: Run to verify failure** — `go test ./pkg/connectors/declarative/ -run TestConnector -v` — Expected: build failure.

- [ ] **Step 3: Implement** `connector.go` (methods per the Interfaces block; row-object mode: optional `list` field on `ResponseSpec` — when set, `NormalizeJSON` iterates `list` and resolves timestamp/value/labels against each row; plain-string constant labels in YAML) and the YAML files:
  - `connectors/open-meteo.yml` (content decided above).
  - `connectors/wikipedia-pageviews.yml`: `base_url: https://wikimedia.org/api/rest_v1/metrics/pageviews`, path `/per-article/${project}/${access}/${agent}/en.wikipedia/${article}/${granularity}/${$__from:yyyyMM-ddHH}/${$__to:yyyyMM-ddHH}`, params `project` (enum: all / mobile / desktop, default all), `article` (string, default `Main_Page`), `granularity` (enum daily, default daily); response json, `list: items[*]`, timestamp `timestamp` (date-iso), value `views`, labels constant `article: {path: article}` (from row — pageviews rows carry `project`/`article` fields), metadata unit `short`, semantics `counter`, frequency `daily`; curiosity prompt about what the world reads most.
- [ ] **Step 4: Run to verify pass** — `go test ./pkg/connectors/declarative/ -v` — Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add pkg/connectors/declarative/ connectors/
git commit -m "feat: declarative connector runtime and shipped YAML starters

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 7: Generic HTTP/JSON/CSV connector

**Files:**
- Create: `pkg/connectors/generic/generic.go`
- Test: `pkg/connectors/generic/generic_test.go`

**Interfaces:**
- Consumes: `declarative.Spec`/`New` (Task 6).
- Produces:

```go
package generic
const ID = "generic"
type Connector struct{ /* wraps *declarative.Connector built from user-supplied spec */ }
func New() *Connector // registered id "generic"
// Query params: "spec" = a full YAML connector definition (id ignored/overridden with "generic"),
// or "specUrl" (not fetched server-side for SSRF safety — local YAML only; reject specUrl with a
// helpful error directing users to paste YAML). Additional params pass through as the inner spec's params.
// SecureJSONData may carry "apiKey" → injected as Authorization: Bearer if the inner request uses ${apiKey}.
func (c *Connector) Query(ctx context.Context, p connectors.QueryParams, cfg connectors.ConnectorConfig) ([]*data.Frame, error)
```

- [ ] **Step 1: Write the failing tests**

```go
func TestGenericRunsUserSpec(t *testing.T) {
    srv := httptest.NewServer(... // returns {"values": [[1767225600, 7], [1767312000, 8]]})
    userSpec := "base_url: " + srv.URL + "\nrequest: {path: /data}\n" +
        "response: {format: json, list: 'values[*]', timestamp: {path: '[0]', format: epoch}, value: {path: '[1]'}}\n"
    frames, err := generic.New().Query(ctx, connectors.QueryParams{
        Params: map[string]string{"spec": userSpec},
    }, connectors.ConnectorConfig{})
    require.NoError(t, err)
    require.Len(t, frames, 1)
    require.Equal(t, float64(7), frames[0].Fields[1].Float64s()[0])
}

func TestGenericRejectsSpecUrl(t *testing.T) {
    _, err := generic.New().Query(ctx, connectors.QueryParams{
        Params: map[string]string{"specUrl": "http://169.254.169.254/latest/meta-data"},
    }, connectors.ConnectorConfig{})
    require.Error(t, err)
    require.Contains(t, err.Error(), "spec")
}
```
(Note: `values[*]` rows are JSON arrays → resolver must support numeric-index segments on `[]interface{}` rows, which Task 4 already does.)

- [ ] **Step 2: Run to verify failure** — Expected: build failure (no package).
- [ ] **Step 3: Implement** `generic.go`: `ValidateConfig` accepts optional `apiKey`; `Query` pulls `spec`, parses via `declarative.LoadSpec`, forces `ID` to `generic`, wraps in `declarative.New`, delegates. `HealthCheck`/`DiscoverParameters`/`DiscoverSeries`/`RecommendPanels` delegate to the inner spec built from the most recent `spec` param (or return "set the `spec` parameter" guidance).
- [ ] **Step 4: Run to verify pass** — `go test ./pkg/connectors/... -v` — Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add pkg/connectors/generic/
git commit -m "feat: built-in generic HTTP/JSON/CSV connector

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 8: USGS earthquakes code-based connector

**Files:**
- Create: `pkg/connectors/usgs/usgs.go`
- Test: `pkg/connectors/usgs/usgs_test.go`

**Interfaces:**
- Consumes: `connectors` (Task 2), `frames` (Task 3).
- Produces: `usgs.New() *Connector` (ID `"usgs-earthquakes"`), `func init()`-free — registration happens at plugin startup (Task 11) via `connectors.Register(usgs.New())` so tests can `Reset()` first.

Query: `https://earthquake.usgs.gov/earthquakes/feed/v1.0/summary/{magnitude}.json` with `magnitude` param (enum: `all`, `4.5`, `4.0`, `2.5`, `1.0`, default `2.5`); time range: filter `features` by `properties.time` within `p.TimeRange`. Output: frame per event magnitude bucket? Keep: one frame per `properties.place` label group (cap 20 groups, rest merged into label `place: "other"`), semantics `event`; plus labels `lat`/`lon` (stringified from `geometry.coordinates[1]/[0]`), `magnitude` (string). Value = magnitude (float), Time = event time. This demonstrates custom GeoJSON handling + geo_point/event semantics + geomap/state-timeline hints. `RecommendPanels`: `timeseries` (count over time), `state-timeline`, `geomap`, with reasons. `CuriosityPrompt`: "Where is the planet currently restless?" `ValidateConfig`: no keys allowed (public feed). `HealthCheck`: GET `.../summary/all/geo_json?limit=1`, 5s timeout.

- [ ] **Step 1: Write the failing tests**

```go
func TestUSGSQueryFiltersByTimeRange(t *testing.T) {
    srv := httptest.NewServer(... // feed JSON with 3 features: one inside, two outside the range)
    // base URL override for tests: usgs.NewWithBaseURL(srv.URL)
    frames, err := c.Query(ctx, connectors.QueryParams{
        ConnectorID: "usgs-earthquakes",
        Params:      map[string]string{"magnitude": "2.5"},
        TimeRange:   data.TimeRange{From: t0, To: t1},
    }, connectors.ConnectorConfig{})
    require.NoError(t, err)
    // total Value points across frames == 1
}

func TestUSGSPanelsIncludeGeoMapAndStateTimeline(t *testing.T) {
    hints := c.RecommendPanels(nil)
    ids := hintIDs(hints)
    require.Contains(t, ids, "geomap")
    require.Contains(t, ids, "state-timeline")
}
```

- [ ] **Step 2: Run to verify failure** — Expected: build failure.
- [ ] **Step 3: Implement** `usgs.go` per the block above (struct for the GeoJSON response: `features[]` with `properties{time, mag, place}` and `geometry.coordinates[2] = lat, [1] = lon` — USGS uses `[lon, lat, depth]`).
- [ ] **Step 4: Run to verify pass** — `go test ./pkg/connectors/usgs/ -v` — Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add pkg/connectors/usgs/
git commit -m "feat: USGS earthquakes code-based connector (geo/event demo)

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 9: HTTP client, cache, rate limiting

**Files:**
- Create: `pkg/clients/http.go`
- Create: `pkg/plugin/cache.go`
- Test: `pkg/clients/http_test.go`
- Test: `pkg/plugin/cache_test.go`

**Interfaces:**
- Produces:

```go
package clients
type Client struct { /* http.Client with per-request timeout, maxRetries int (default 2) */ }
func NewClient(timeout time.Duration) *Client
func (c *Client) Do(ctx context.Context, req *http.Request) (*http.Response, []byte, error)
// Retry: on 429/5xx, wait (Retry-After header if present, else backoff 500ms→1s), retry up to maxRetries.
// On final failure, error includes method, host, status, and — for 429 — the Retry-After value.
// Refuses non-public hosts (metadata IPs 169.254.*, localhost, private ranges) unless AllowPrivate.

package plugin
type Cacher struct{ /* now func() time.Time, mu, entries map[string]entry */ }
func NewCacher(now func() time.Time) *Cacher
// entry: value interface{}, storedAt, ttl
func (c *Cacher) Get(key string) (value interface{}, state State) // State: Miss | Fresh | Stale
func (c *Cacher) Set(key string, v interface{}, ttl time.Duration)
func (c *Cacher) Key(connectorID string, q connectors.QueryParams) string
// key = connectorID + stable JSON of {Params sorted, TimeRange, Interval}

type Limiter struct{ /* token bucket: rate float64 */ }
func NewLimiter(rate float64) *Limiter
func (l *Limiter) Wait(ctx context.Context) error // blocks until a token; respects ctx cancellation
```

- [ ] **Step 1: Write the failing tests** — pins Review Focus #1 and #5-ish SSRF:

```go
func TestHonorRetryAfterThenSucceed(t *testing.T) {
    n := 0
    srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        n++
        if n == 1 { w.Header().Set("Retry-After", "1"); w.WriteHeader(429); return }
        w.Write([]byte(`ok`))
    }))
    c := clients.NewClient(time.Second)
    _, body, err := c.Do(context.Background(), mustGet(srv.URL))
    require.NoError(t, err)
    require.Equal(t, []byte("ok"), body)
    require.Equal(t, 2, n)
}

func TestStaleServedAfterExpiry(t *testing.T) {
    now := time.Now()
    ch := plugin.NewCacher(func() time.Time { return now })
    ch.Set("k", "v1", time.Second)
    v, s := ch.Get("k"); require.Equal(t, plugin.StateFresh, s)
    now = now.Add(2 * time.Second)
    v, s = ch.Get("k"); require.Equal(t, plugin.StateStale, s); require.Equal(t, "v1", v)
    _, s = ch.Get("never"); require.Equal(t, plugin.StateMiss, s)
}

func TestLimiterBlocks(t *testing.T) {
    l := plugin.NewLimiter(100) // fast
    require.NoError(t, l.Wait(context.Background()))
    ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
    defer cancel()
    // exhaust a 0.001 req/s limiter then Wait must fail via ctx
    slow := plugin.NewLimiter(0.001)
    require.NoError(t, slow.Wait(context.Background()))
    require.ErrorIs(t, slow.Wait(ctx), context.DeadlineExceeded)
}

func TestClientRefusesPrivateHosts(t *testing.T) {
    c := clients.NewClient(time.Second)
    _, _, err := c.Do(context.Background(), mustGet("http://169.254.169.254/latest/meta-data"))
    require.Error(t, err)
    require.Contains(t, err.Error(), "169.254")
}
```

- [ ] **Step 2: Run to verify failure** — Expected: build failure.
- [ ] **Step 3: Implement** `clients/http.go` (retry loop; `net.ParseIP` + `ip.IsLinkLocalUnicast`/`IsLoopback`/`IsPrivate`/`IsUnspecified` checks before dial) and `plugin/cache.go` (map + RWMutex; `State` enum; `Key` via `json.Marshal` of a struct with sorted param keys).
- [ ] **Step 4: Run to verify pass** — `go test ./pkg/clients/ ./pkg/plugin/ -v` — Expected: PASS.
- [ ] **Step 5: Wire the client into declarative + usgs connectors** (replace plain `http.Client` usage with `clients.Client` using the connector's timeout) and re-run `go test ./pkg/...`. Commit:

```bash
git add pkg/clients/ pkg/plugin/ pkg/connectors/
git commit -m "feat: retrying HTTP client with SSRF guard, TTL cache, token-bucket limiter

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 10: Panel hint rules & starter dashboard generator

**Files:**
- Create: `pkg/plugin/hints.go`
- Create: `pkg/plugin/dashboard.go`
- Test: `pkg/plugin/hints_test.go`
- Test: `pkg/plugin/dashboard_test.go`

**Interfaces:**
- Consumes: `connectors.ConnectorMetadata`/`PanelHint` (Task 2), `data.Frame`.
- Produces:

```go
package plugin
// PanelHints merges: semantics-driven defaults below, then any extra hints from
// the connector's RecommendPanels (deduped by PanelID, connector hints win on FieldConfig).
// Rules (documented in README):
//   geo_point | event → timeseries, state-timeline, geomap
//   gauge            → timeseries, stat
//   counter          → timeseries, stat
//   distribution     → heatmap
//   always appended : table (reason "raw rows for inspection")
// Unit from meta.Unit lands in FieldConfig {"unit": ...}.
func PanelHints(frames []*data.Frame, meta connectors.ConnectorMetadata, extra []connectors.PanelHint) []connectors.PanelHint

// GenerateDashboard returns a valid Grafana dashboard (map[string]interface{}) with:
//   - title "OpenObservatory: <meta.Name> — <parameter>"
//   - template variable per label key (cap 20 distinct options each; query-time values)
//   - one panel per PanelHint laid out on a 24-col grid (timeseries/stat/heatmap 12 wide,
//     geomap 24, state-timeline 24, table 24; 8 rows tall each)
//   - every panel's target = {connectorId, params} so it re-queries the datasource
func GenerateDashboard(meta connectors.ConnectorMetadata, params map[string]string,
    frames []*data.Frame, hints []connectors.PanelHint) map[string]interface{}
```

- [ ] **Step 1: Write the failing tests**

```go
func TestHintsBySemantics(t *testing.T) {
    meta := connectors.ConnectorMetadata{Semantics: connectors.SemanticsGeoPoint, Unit: "magnitude"}
    ids := ids(plugin.PanelHints(nil, meta, nil))
    require.ElementsMatch(t, []string{"timeseries", "state-timeline", "geomap", "table"}, ids)
    require.Equal(t, "magnitude", plugin.PanelHints(nil, meta, nil)[0].FieldConfig["unit"])
}

func TestDashboardShapeValid(t *testing.T) {
    d := plugin.GenerateDashboard(metaGeo, map[string]string{"magnitude": "2.5"}, frames2, hints)
    require.NotNil(t, d["panels"])
    require.Len(t, d["panels"].([]interface{}), 4)
    tv := d["templating"].(map[string]interface{})["list"].([]interface{})
    require.GreaterOrEqual(t, len(tv), 1)
    // re-serializable: json.Marshal(d) round-trips
    _, err := json.Marshal(d)
    require.NoError(t, err)
}
```

- [ ] **Step 2: Run to verify failure** — Expected: build failure.
- [ ] **Step 3: Implement** per the documented rules.
- [ ] **Step 4: Run to verify pass** — `go test ./pkg/plugin/ -v` — Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add pkg/plugin/
git commit -m "feat: panel hint rules and starter dashboard generator

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 11: Backend endpoints (QueryData, CheckHealth, CallResource)

**Files:**
- Modify: `main.go` (register `datasource.New` with the plugin ID, `plugin.SetLogger`)
- Modify/Create: `pkg/plugin/datasource.go` (replace scaffold stub)
- Test: `pkg/plugin/datasource_test.go`

**Interfaces:**
- Consumes: registry (Task 2), Cacher/Limiter (Task 9), hints/dashboard (Task 10), all connectors.
- Produces:

```go
package plugin
type Datasource struct{ cache *Cacher; limiters map[string]*Limiter; mu sync.Mutex }
func New() *Datasource // Register(generic.New()); Register(usgs.New()); RegisterFromDir(BundledDir())
func (d *Datasource) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error)
// query JSON: {"connectorId": string, "params": map[string]string}
// per ref: limiter.Wait → cache.Get(key): Fresh → cached frames; else connector.Query;
// on error: Stale → serve stale with a frame annotation/warning in the response; else
// DataResponse with an error string that names connector, upstream host, status, hint.
func (d *Datasource) CheckHealth(ctx context.Context, req *backend.CheckHealthRequest) (backend.CheckHealthResult, error)
// aggregate: "ok (N connectors) — <id>: <problem>" lines for failing ones
func (d *Datasource) CallResource(w http.ResponseWriter, r *http.Request)
// GET /connectors            → [{id, name, description, docsUrl, unit, semantics, curiosity}]
// GET /parameters?connector=  → [{name, description, type, default, options, supportsVariable}]
// GET /series?connector=&params=a=b&c=d → [SeriesInfo]
// GET /panel-hints?connector=&params=   → {hints, curiosity}
// GET /dashboard?connector=&params=     → dashboard JSON
// 400 with {"error": "..."} for bad input; 404 for unknown connector id
```

- [ ] **Step 1: Write the failing tests**

```go
func TestQueryDataCachesSecondCall(t *testing.T) {
    n := 0
    srv := httptest.NewServer(...) // counts requests
    // register a mock declarative connector against srv into the test registry
    d := newTestDatasource()
    req := backendQuery(connectorID, params)
    r1, _ := d.QueryData(ctx, req)
    r2, _ := d.QueryData(ctx, req)
    require.NoError(t, r2.Error)
    require.Equal(t, 1, n) // upstream hit once
}

func TestQueryDataServesStaleOnUpstreamFailure(t *testing.T) {
    // first call 200 (frames), then server returns 429 forever; TTL expired →
    // second QueryData returns the stale frames, no error (Review Focus #1, end-to-end)
}

func TestCallResourceRoutes(t *testing.T) {
    d := newTestDatasource()
    // /connectors contains "open-meteo", "usgs-earthquakes", "generic"
    // /parameters?connector=open-meteo includes "latitude"
    // /parameters?connector=nope → 404
}
```

- [ ] **Step 2: Run to verify failure** — Expected: build failure (New/datasource stub).
- [ ] **Step 3: Implement** `datasource.go`; update `main.go`:
  ```go
  plugin.Run(ctx,
      backend.NewManualApp? no — backend.DataSourceInstanceFactory(plugin.New),
      "openobservatory", buildVersion, ...)
  ```
  (use the SDK's `backend.DataSourceInstanceFactory`; exact wiring per current SDK docs).
- [ ] **Step 4: Run to verify pass** — `go test ./pkg/plugin/ -v && go build ./...` — Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add pkg/plugin/ main.go
git commit -m "feat: QueryData/CheckHealth/CallResource backend endpoints

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 12: React query editor & config editor

**Files:**
- Create: `src/types.ts`
- Create: `src/components/QueryEditor.tsx`
- Create: `src/components/ConfigEditor.tsx`
- Modify: `src/module.ts`
- Test: `src/components/QueryEditor.test.tsx`

**Interfaces:**
- Consumes: the CallResource endpoints (Task 11) via `getBackendSrv().get('/api/ds/query/...')` — use the SDK's resource-call convention `getBackendSrv().get(\`api/datasources/proxy/${instanceSettings.id}/connectors\`)`… **exact path: use the SDK helper `instanceSettings.url + '/connectors'` pattern documented by `getDataSourceSrv` resource calls — implementer: use `getBackendSrv().get(instanceSettings.url + '/connectors')` and verify against the running plugin in Task 13.**
- Produces: `QueryEditor` (props per SDK `QueryEditorProps<OpenObservatoryQuery>`), `OpenObservatoryQuery { connectorId: string; params: Record<string, string> }` (this is the query JSON shape Task 11 parses — keep in sync).

QueryEditor layout: (1) connector `Select` (options from `/connectors`, showing name + description); (2) parameter form — one `Input`/`Select`/`Field` per `/parameters` entry, defaults pre-filled, `supportsVariable` entries get a hint "dashboard variables work here"; (3) series preview card (`/series` on change, debounced) listing frame names + label chips; (4) hints card: curiosity prompt text + recommended panel badges + **"Copy starter dashboard JSON"** button (calls `/dashboard`, copies to clipboard, shows toast). ConfigEditor: optional `apiKey` SecureSuggest for the generic connector.

- [ ] **Step 1: Write the failing test** (use whatever test runner the scaffold ships — check `package.json`; mock `getBackendSrv` from `@grafana/runtime`):

```tsx
describe('QueryEditor', () => {
  it('lists connectors and renders parameter fields', async () => {
    mockSrv.get
      .calledWith(expect.stringContaining('/connectors')).twice.and.returnValue(
        [{ id: 'open-meteo', name: 'Open-Meteo Weather' }])
    .calledWith(expect.stringContaining('/parameters')).and.returnValue(
      [{ name: 'latitude', description: 'Lat', type: 'number', default: '48.85', options: [], supportsVariable: true }]);
    render(<QueryEditor query={{ connectorId: 'open-meteo', params: {} }} onChange={fn} dataSource={ds} />);
    await waitFor(() => expect(screen.getByText('Open-Meteo Weather')).toBeInTheDocument());
    expect(screen.getByLabelText('latitude')).toBeInTheDocument();
  });
});
```

- [ ] **Step 2: Run to verify failure** — `npm test -- QueryEditor` — Expected: FAIL (module missing).
- [ ] **Step 3: Implement** `types.ts`, both components (`@grafana/ui` only: `Select`, `Input`, `Field`, `Button`, `Tag`, `Text`, `useMemo`/`useState`, debounce via a timeout in an effect), wire `src/module.ts`.
- [ ] **Step 4: Run to verify pass** — `npm test && npx tsc --noEmit` — Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add src/
git commit -m "feat: React query editor with series preview, hints, dashboard export

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 13: Docs, provisioning, final verification

**Files:**
- Create: `docs/CONTRIBUTING_CONNECTOR.md`
- Create: `provisioning/datasources/openobservatory.yml`
- Modify: `README.md`
- Test: none (verification task)

- [ ] **Step 1: Write `docs/CONTRIBUTING_CONNECTOR.md`** — a 15-minute walk: pick a public endpoint → write a YAML (full annotated example using a real feed) → the extraction grammar table (dotted path, `key[0]`, `key[*]`, row-object mode via `list`, constant vs extracted labels, timestamp formats) → macro reference (`${name}`, `$__from[:fmt]`, `$__to[:fmt]`, `$__interval`) → where the file goes (`connectors/` in the repo, or `OPENOBSERVATORY_CONNECTORS_DIR`) → run `go test ./pkg/...` + add a `httptest` test using the mock-server pattern from Task 6 → when to go code-based (link the USGS connector as the template) → how to try it without building: the built-in `generic` connector.

- [ ] **Step 2: Write `provisioning/datasources/openobservatory.yml`** (type `openobservatory`, editable) and a short `README.md` (what it is, the shipped connectors table, the panel-hint rules from Task 10, install steps, pointer to the contributing guide).

- [ ] **Step 3: Full verification (one bundled command)**

```bash
go vet ./... && go test ./... && npm test && npm run build && make build
```
Expected: all green; `dist/` contains the plugin zip. Fix anything that fails.

- [ ] **Step 4: Commit**

```bash
git add -A
git commit -m "docs: contributor guide, provisioning, README; final build green

Co-Authored-By: Claude Code <noreply@anthropic.com>"
```
