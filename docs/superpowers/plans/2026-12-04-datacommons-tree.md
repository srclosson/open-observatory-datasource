# Data Commons Tree Browser Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the Data Commons editor's raw DCID fields with a Where (place + "each" breakdown) and What (drill-down topic tree) browser, and name result series in plain words.

**Architecture:** New keyless "browse" calls to the datacommons.org website backend (topic tree with availability, place children, place names, measure search) live in `pkg/connectors/datacommons/browse.go`, each with an official keyed v2 fallback where the spec asks for one, all cached with `pkg/memo`. They are exposed as resource endpoints in `pkg/plugin/resources.go`. A new `src/components/DataCommonsEditor.tsx` replaces the inline Data Commons section of `QueryEditor.tsx`, reusing the place search and map from `PlacePicker.tsx`. The connector's `Query` resolves the new `place`/`each` params into an entity expression and labels frames with names.

**Tech Stack:** Go (grafana-plugin-sdk-go, mage), React 19 + @grafana/ui 13.2.4, TypeScript, Jest, webpack via `.config/`.

**Spec:** `docs/superpowers/specs/2026-12-04-datacommons-tree-design.md`

## Global Constraints

- Do not modify anything in `.config/`. Do not change plugin id/type or `plugin.json`.
- **Do not commit or push.** The user asked to save committing; leave all changes in the working tree. (Replaces the usual "Commit" step in every task.)
- Data Commons key: secureJsonData `dataCommonsApiKey` (`datacommons.SecureKey`); send only as `X-API-Key` to `api.datacommons.org`, never to datacommons.org website calls, never in URLs.
- Website base URL constant `DefaultSiteURL = "https://datacommons.org"`; API base stays `DefaultBaseURL = "https://api.datacommons.org"`.
- World = DCID `Earth`, display name "World".
- Caches: topic levels, children, child types, names, searches — `memo` with 24h TTL.
- Availability sample: scope place plus up to **10** children when `each` is set.
- Series caps: `maxSeries = 100`; with `each` set and exactly one measure, `maxSeriesEach = 500`. Error text names the cap that applied.
- Frame name `"<place name> · <variable name>"`; labels `place`, `variable` (names), `place_dcid`, `variable_dcid`, plus existing `period`. Name lookup failure falls back to DCIDs, never fails the query.
- New params: `place`, `place_name`, `each`, `variable` (existing, comma list, max 5), `variable_names`, `topic`. `place` set ⇒ supersedes `places`. Saved queries with only `places` run and open unchanged.
- Settings copy, verbatim: field label **Data Commons key**, tooltip "Paste the *Key* from apikeys.datacommons.org — not the Secret."; field label **Generic connector key**, tooltip "Only used by generic-connector specs that reference ${apiKey}.", not required. Data Commons first.
- 401/403 from Data Commons error text ends with: "check you pasted the Key, not the Secret".
- No-key editor message: "Add your Data Commons key in the datasource settings to run queries."

## Review Focus

- The website backend returns HTML (404) or a changed JSON shape → topic falls back to the official tree (key present) or returns an error the editor shows inline; never a panic or blank editor. (Task 1 test `TestTopicFallsBackWhenSiteBreaks`.)
- A place with no data under a group (all counts null) → the level comes back empty and the editor says "No data here for <place>" instead of an empty list. (Task 1 `TestTopicHidesEmptyBranches`; Task 5 copy.)
- `each` cleared or `place` cleared while the other is set → query uses `place` alone, or legacy `places`/default; no expression with an empty side. (Task 2 `TestEntitiesFor` cases.)
- World › each Country with one measure (~257 series) succeeds; the same with two measures fails with the 100 cap message. (Task 2 `TestSeriesCaps`.)
- A legacy expression in `places` (`geoId/06<-containedInPlace+{typeOf:County}`) still sent as `entity.expression`, frames labelled by name. (Task 2 `TestLegacyPlacesUnchanged`.)

---

### Task 1: Browse calls (website + fallback) in the datacommons package

**Files:**
- Create: `pkg/connectors/datacommons/browse.go`
- Test: `pkg/connectors/datacommons/browse_test.go`
- Modify: `pkg/connectors/datacommons/datacommons.go` (Connector gains `site string`, caches; `NewWithBaseURL` keeps its signature and sets `site` to `DefaultSiteURL`; add `NewWithURLs(api, site string) *Connector` for tests)

**Interfaces:**
- Produces:
  ```go
  type TopicNode struct {
      ID    string `json:"id"`
      Name  string `json:"name"`
      Count int    `json:"count"` // measures underneath; -1 = unknown (fallback)
  }
  type TopicLevel struct {
      ID       string      `json:"id"`        // group DCID, "dc/g/Root" at the top
      Name     string      `json:"name"`
      Groups   []TopicNode `json:"groups"`    // sorted by Name
      Measures []TopicNode `json:"measures"`  // sorted by Name
      Filtered bool        `json:"filtered"`  // true when availability was applied
  }
  func (c *Connector) Topic(ctx context.Context, group string, places []string, key string) (TopicLevel, error)
  func (c *Connector) Children(ctx context.Context, place, placeType string) ([]string, error)
  func (c *Connector) ChildTypes(ctx context.Context, place string) ([]ChildType, error)
  type ChildType struct { Type string `json:"value"`; Label string `json:"label"`; Count int `json:"count"` }
  func (c *Connector) Names(ctx context.Context, dcids []string, key string) map[string]string
  func (c *Connector) SearchMeasures(ctx context.Context, q string, places []string) ([]TopicNode, error)
  ```

- [ ] **Step 1: Write failing tests** in `browse_test.go` with one `httptest` server routing both site and API paths (`NewWithURLs(srv.URL, srv.URL)`):
  - `TestTopicFiltersAndCounts`: site `POST /api/variable-group/info` asserted to receive body `{"dcid":"dc/g/Economy","entities":["country/CAN"],"numEntitiesExistence":1}`; returns two groups (counts 12 and null) and two stat vars → `Groups` has only the counted one with `Count==12`, `Measures` has 2 sorted by name, `Filtered==true`. Empty `group` means `"dc/g/Root"`.
  - `TestTopicHidesEmptyBranches`: all group counts null and no stat vars → `len(Groups)==0 && len(Measures)==0`, no error.
  - `TestTopicFallsBackWhenSiteBreaks`: site returns 404 HTML; with key `"k"`, API `GET /v2/node` (`property=<-specializationOf` for groups, `<-memberOf` for measures, names via `->name`) answers → result has groups/measures with `Count==-1`, `Filtered==false`, and the API request carried `X-API-Key: k` while the site request did not. Without a key → error containing "Data Commons key".
  - `TestChildrenAndTypes`: site `GET /api/place/descendent?dcids=country/CAN&descendentType=AdministrativeArea1` returns 15 ids → `Children` returns them; `ChildTypes("country/CAN")` probes the candidate list and returns only types with >0 children, labels from the table below, with counts.
  - `TestNamesPrefersApiWithKey`: with key, `/v2/node ->name`; without key, site `GET /api/place/name?dcids=…`; upstream failure → empty map, no panic.
  - `TestSearchMeasures`: site `GET /api/stats/stat-var-search?query=unemployment&places=country/CAN&limit=20` → `[]TopicNode` with `Count==0`.
  - `TestBrowseCaches`: two identical `Topic` calls → one upstream hit.
- [ ] **Step 2: Run** `go test ./pkg/connectors/datacommons/ -run 'Topic|Children|Names|SearchMeasures|BrowseCaches'` — expected FAIL (undefined).
- [ ] **Step 3: Implement** in `browse.go`. Child-type candidates and labels (probe in order, keep >0):
  - `Earth`: `Continent` "Continent", `Country` "Country"
  - anything else: `State` "State", `AdministrativeArea1` "State / province", `County` "County", `AdministrativeArea2` "County / district", `City` "City"
  
  Website calls never send the key. `Topic` uses the website first; on any error (status, decode, unexpected shape) and key present, the official fallback; result cached per `(group, sorted places)`. Names: one batched request; cache per DCID.
- [ ] **Step 4: Run** `go test ./pkg/connectors/datacommons/ -race` — expected PASS (all, including existing tests).

### Task 2: Query resolves place/each, caps, plain names

**Files:**
- Modify: `pkg/connectors/datacommons/datacommons.go` (`Query`, `buildFrames`, constants, 401/403 message)
- Test: `pkg/connectors/datacommons/datacommons_test.go`

**Interfaces:**
- Consumes: `Names` (Task 1).
- Produces: `func entitiesFor(p map[string]string) (dcids []string, expression string)`; `buildFrames(doc, variables, tr, names map[string]string)`.

- [ ] **Step 1: Write failing tests:**
  - `TestEntitiesFor` table: `{place:"country/CAN"}` → dcids `[country/CAN]`; `{place:"country/CAN", each:"AdministrativeArea1"}` → expression `country/CAN<-containedInPlace+{typeOf:AdministrativeArea1}`; `{each:"Country"}` (no place) → falls to `places`/default `country/USA`; `{place:"", places:"country/USA, country/IND"}` → those two; `{place:"Earth", places:"country/USA"}` → `Earth` (place wins).
  - `TestSeriesCaps`: fake observation response with 257 entities; one variable + `each` → 257 frames; two variables + `each` → error containing "100"; no `each`, 101 entities → error containing "100".
  - `TestFramesUseNames`: names map `{"country/CAN":"Canada","Count_Person":"Total population"}` → frame name `"Canada · Total population"`, labels `place=Canada`, `variable=Total population`, `place_dcid=country/CAN`, `variable_dcid=Count_Person`; with empty names map → DCIDs in both name and labels.
  - `TestLegacyPlacesUnchanged`: `places:"geoId/06<-containedInPlace+{typeOf:County}"` → request has `entity.expression` equal to it.
  - `TestKeyRejectedMentionsSecret`: upstream 403 → error ends with "check you pasted the Key, not the Secret".
- [ ] **Step 2: Run** `go test ./pkg/connectors/datacommons/ -run 'EntitiesFor|SeriesCaps|FramesUseNames|LegacyPlaces|KeyRejected'` — expected FAIL.
- [ ] **Step 3: Implement.** After decoding observations, collect variable + entity DCIDs and call `Names` once (with the query's key); pass the map to `buildFrames`. Cap = `maxSeriesEach` (500) when `each` non-empty and one variable, else `maxSeries` (100). Ignore `place_name`, `variable_names`, `topic` at query time.
- [ ] **Step 4: Run** `go test ./pkg/connectors/datacommons/ -race` — expected PASS.

### Task 3: Resource endpoints

**Files:**
- Modify: `pkg/plugin/resources.go` (routes + doc comment), `pkg/plugin/datasource.go` (no new fields; reuse `d.datacommons`)
- Test: `pkg/plugin/resources_test.go` (create if absent; follow existing test style in `pkg/plugin`)

**Interfaces:**
- Consumes: Task 1 methods.
- Produces (GET, JSON):
  - `datacommons/topic?group=&place=&each=` → `TopicLevel`. Places for availability: `[place]`, plus up to 10 of `Children(place, each)` when `each` set; no place → `["Earth"]`.
  - `datacommons/childtypes?place=` → `[]ChildType`
  - `datacommons/search?q=&place=&each=` → `[]TopicNode` (same places rule)
  - `datacommons/places?lat=&lon=` (existing) → candidates now include `name` from `Names` (website when no key).
  - All read the key from `DecryptedSecureJSONData[datacommons.SecureKey]`.

- [ ] **Step 1: Write failing test** `TestDataCommonsTopicRoute`: a `Datasource` with `datacommons: datacommons.NewWithURLs(fake, fake)`, `CallResource` on `datacommons/topic?group=dc/g/Economy&place=country/CAN&each=AdministrativeArea1` → status 200, fake saw `entities` of length 11 (scope + 10 sampled children of 15). `TestDataCommonsChildTypesRoute` → 200 with JSON array.
- [ ] **Step 2: Run** `go test ./pkg/plugin/ -run DataCommons` — expected FAIL.
- [ ] **Step 3: Implement** with `searchHandler`, plus a small helper `availabilityPlaces(ctx, place, each string, key string) []string`.
- [ ] **Step 4: Run** `go vet ./pkg/... && go test ./pkg/... -race` — expected PASS.

### Task 4: Place-to-DCID matching helper (frontend, pure)

**Files:**
- Create: `src/dataCommons.ts`, `src/dataCommons.test.ts`
- Modify: `src/components/PlacePicker.tsx` (export `usePlaceSearch`, `GeoPlace`, `DcPlace`)

**Interfaces:**
- Produces:
  ```ts
  export const WORLD = { dcid: 'Earth', name: 'World' };
  export function bestCandidate(geo: GeoPlace, candidates: DcPlace[]): { best?: DcPlace; others: DcPlace[] };
  export function placeLabel(p: DcPlace, geo?: GeoPlace): string; // name, else derived like dcLabel, else dcid
  export function breadcrumb(topic: string): string[];           // parse stored `topic`
  export function topicParam(path: string[]): string;            // inverse; path of group DCIDs joined by '|'
  ```
  Kind → wanted types: `country`/`PCLI*` → `Country`; `state`/`ADM1` → `State`, `AdministrativeArea1`; `county`/`ADM2` → `County`, `AdministrativeArea2`; anything else → `City`, `Town`, `Village`. No match → first candidate (smallest).

- [ ] **Step 1: Write failing tests:** Photon `kind:'state'` "Washington" with candidates `[County geoId/53033, State geoId/53, Country country/USA]` → best `geoId/53`, others the other two; `kind:'city'` with no City candidate → best = first; `breadcrumb(topicParam(['dc/g/Economy','dc/g/Labor']))` round-trips; `breadcrumb('')` → `[]`.
- [ ] **Step 2: Run** `npx jest src/dataCommons.test.ts` — expected FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `npx jest` — expected PASS.

### Task 5: DataCommonsEditor (Where, What, Chosen, Advanced)

**Files:**
- Create: `src/components/DataCommonsEditor.tsx`
- Modify: `src/components/QueryEditor.tsx` (replace the inline `DATACOMMONS_ID` block with `<DataCommonsEditor query onChange onRunQuery datasource />`; move `VARIABLES` presets into the new file's Advanced view; default params for Data Commons become `{ place: 'Earth', place_name: 'World', each: 'Country', variable: 'Count_Person', variable_names: 'Total population' }`)

**Interfaces:**
- Consumes: Task 3 endpoints, Task 4 helpers, `usePlaceSearch` and `PlaceMap` from `PlacePicker.tsx`.

Layout (from the spec):
```
Where   [ Canada ▾ ]  each [ Province ▾ ]  [Map]     also: Ontario · …
What    Economy › Labour                         [find a measure…]
        ▸ Employment (38)   ▸ Unemployment (12)
        ☑ Unemployment rate   ☐ Labour force participation rate
Chosen  Unemployment rate ✕                       [Advanced]
```
Behaviour to pin:
- Where options: "World" first, then place search; picking a geocode result calls `datacommons/places`, applies `bestCandidate`, shows `others` as small buttons; Map pick uses the same path. Setting Where clears `each` if its type is not in the new `childtypes` list.
- `each` dropdown: "— (the place itself)" plus `childtypes` results, label with count, e.g. "Country (257)".
- What: one level at a time from `datacommons/topic`; breadcrumb (Data Commons › Economy › …) steps back; groups show `(count)` when `count >= 0`; leaves are checkboxes; max 5 chosen (further boxes disabled with tooltip "Up to 5 measures"). Selecting/unselecting writes `variable`, `variable_names`, `topic` and runs the query. Empty filtered level → "No data here for <place_name>". Topic error → inline error text with a Retry button.
- "find a measure…": `datacommons/search`; hidden if it errors.
- When `each` is set, a hint line: "Tip: Bar chart, Table or Geomap show one value per place better than a time series."
- No key (any endpoint answers with the key message, or a query error containing "Data Commons key") → show the No-key message from Global Constraints once.
- Advanced: today's Variable combobox + Places input + `DataCommonsPlaceAdd`; editing either clears `place`/`each`. A query with `places` and no `place` opens in Advanced. "Browse" button returns to the tree without changing params until the user picks a Where.

- [ ] **Step 1:** Implement the component and wire it in `QueryEditor.tsx`.
- [ ] **Step 2: Run** `npm run typecheck && npx eslint src && npx prettier --check src && npx jest` — expected: no errors, tests PASS.

### Task 6: Settings page relabel

**Files:**
- Modify: `src/components/ConfigEditor.tsx`, `src/types.ts` (drop `path` from `MyDataSourceOptions`)

- [ ] **Step 1:** Remove the Path field and `onPathChange`; reorder so **Data Commons key** is first; apply the label/tooltip copy from Global Constraints; remove `required` from the generic field.
- [ ] **Step 2: Run** `npm run typecheck && npx eslint src` — expected: clean.

### Task 7: Build, deploy to a test Grafana, verify

**Files:**
- Modify: `package.json` version `1.3.0` → `1.4.0`

- [ ] **Step 1: Run** `go test ./pkg/... -race && npx jest && npm run typecheck` — PASS.
- [ ] **Step 2: Deploy** to the test Grafana (build, copy dist onto its plugin volume, restart). Expected log line: `pluginVersion=1.4.0`.
- [ ] **Step 3: Verify in the in-app browser** (Explore, Open Observatory, connector Data Commons, range Last 30 years):
  - World › each Country › Demographics › a population measure → ~250 series named by country.
  - Canada › each State / province › Economy finds an unemployment measure via drilling or "find a measure…".
  - A query with `{"variable":"Count_Person","places":"country/USA"}` opens in Advanced and runs, series "United States · Total population".
  - Settings page shows **Data Commons key** first with the new tooltip, no Path field.
