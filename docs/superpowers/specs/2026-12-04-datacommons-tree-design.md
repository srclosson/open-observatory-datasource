# Data Commons tree browser — design

Date: 2026-12-04
Status: draft, awaiting approval

## Intent

The Data Commons query editor today asks for raw identifiers: a statistical
variable DCID (`Count_Person`) and place DCIDs (`country/USA`), or an
expression such as `geoId/06<-containedInPlace+{typeOf:County}`. That is the
API's language, not a person's. Data Commons holds thousands of measures
(population, economy, health, energy, climate, the UN SDGs...), and the user
wants to *browse* them: start macro, see what kinds of data exist, and narrow
one step at a time until something is interesting — "like navigating a tree
view". Success is that someone who has never seen a DCID can get from an
empty query to a meaningful chart by clicking, and that the chart reads in
plain names.

## Goals

- **Where**: choose a place by name (search or map), and optionally "each" —
  break it down into its child places of a type (every Country in the World,
  every Province in Canada, every County in Washington).
- **What**: a drill-down tree of Data Commons' own topic hierarchy
  (Demographics › Person With Age › …), showing only branches that have data
  for the chosen place(s), with a count of measures under each branch, ending
  at measures (leaf variables) the user ticks. Up to 5 measures, as today.
- The chart updates as soon as a measure is picked (no "Run" needed).
- Results use plain names: series named "Canada · Unemployment rate", with
  `place`/`variable` labels holding names and the DCIDs kept in separate
  labels (`place_dcid`, `variable_dcid`) for links and drilldown.
- Existing saved queries (`variable`, `places` params, including expressions)
  keep working unchanged, and open in the editor in an "Advanced" view showing
  the raw fields.
- Settings page: relabel the two key fields so it is obvious which one Data
  Commons uses (see Settings below).

## Non-goals (this version)

- A natural-language question box ("population of every country"). Possible
  later as a shortcut that jumps to a spot in the tree.
- An SQL view. Possible later; see "Shape of the query" — the stored query is
  designed so an SQL view could round-trip it.
- Joining Data Commons with other connectors (Grafana's SQL Expressions
  already do this on results).
- Maps/choropleths in the editor; the user can pick a Geomap panel.

## Anti-goals

- Not another confusing editor: the tree must not show empty branches
  (Data Commons' raw hierarchy has many groups with no data for a given
  place), and must not show internal ids unless the user opens Advanced.
- Do not break or silently rewrite existing dashboards' Data Commons queries.
- Do not leak the Data Commons key anywhere but `X-API-Key` to
  api.datacommons.org.

## Constraints

- Grafana backend plugin: Go SDK, built with mage; frontend webpack from
  `.config/`; do not touch `.config/`; plugin id and type unchanged.
- The API key is required for `api.datacommons.org` v2 calls except
  `/v2/resolve` (verified keyless). Key lives in secureJsonData
  `dataCommonsApiKey`.
- The topic tree with per-place availability and counts is served by the
  datacommons.org website backend, which is undocumented:
  `POST https://datacommons.org/api/variable-group/info`
  body `{"dcid":"dc/g/Root","entities":["Earth"],"numEntitiesExistence":1}`
  returns `childStatVarGroups[] {id, displayName, descendentStatVarCount}` and
  `childStatVars[] {id, displayName}`; a null/absent count means no data for
  those entities. Verified working 2026-12-04, keyless. Because it can change
  without notice, the plugin must fall back to the official keyed v2 node
  API (StatVarGroup hierarchy via `specializationOf` / `memberOf` arcs and
  `name`), which gives the same tree without availability filtering or
  counts. The editor must work (less nicely) on the fallback.
- Variable name search (`datacommons.org/api/stats/stat-var-search?query=`)
  is likewise website-only; useful as a "find a measure" box inside the tree,
  same fallback rule (hide the box if it fails).
- All upstream lookups go through the backend (resource endpoints), cached
  (topic tree nodes ~24h; names ~24h), never from the browser directly.
- Hydra (the user's Grafana) is reached through a Cloudflare tunnel; nothing
  in this design depends on that.

## Approaches considered

- **A. Tree browser in the query editor** — Where (place + "each" type) and
  What (filtered topic tree to measures). Matches the stated browse-and-narrow
  intent. Relies on an undocumented endpoint for availability, with an
  official fallback. **Chosen.**
- B. Natural-language question box — fast for known questions, but you only
  find what you thought to ask; the opposite of browsing. Deferred.
- C. Both — deferred; B can be added later as a jump into A.
- SQL view (raised by the user) — deferred: tree first, "no sense adding
  another and confusing the user if we don't need to". Kept possible by the
  query shape below.

## Shape of the query (stored params)

New structured params, all optional, written by the tree editor:

| param | meaning | example |
|---|---|---|
| `place` | the scope place DCID | `country/CAN` |
| `place_name` | its display name (editor only) | `Canada` |
| `each` | child place type to break the scope into; empty = the place itself | `Province` |
| `variable` | comma-separated measure DCIDs (existing param, reused) | `UnemploymentRate_Person` |
| `variable_names` | display names (editor only) | `Unemployment rate` |
| `topic` | last opened tree path, to reopen where the user was (editor only) | `dc/g/Economy/dc/g/Labor` (builder's call on encoding) |

Resolution at query time: if `place` is set, it supersedes `places`:
`each` empty → entity `place`; `each` set → expression
`<place><-containedInPlace+{typeOf:<each>}`. If `place` is unset, the existing
`places` param is used exactly as today (backward compatible). The editor's
Advanced view edits `variable`/`places` directly and clears `place`/`each`.

This is a plain record of scope + breakdown + measures + time range, which an
SQL view could later render as `SELECT … FROM observations WHERE variable IN
(…) AND place IN children('country/CAN','Province')` and parse back.

## Editor (what the user sees)

```
Where   [ Canada                      ▾ ]  each [ Province ▾ ]   [Map]
What    Economy › Labour                                   [find a measure…]
        ▸ Employment                       (38)
        ▸ Unemployment                     (12)
        ☑ Unemployment rate
        ☐ Labour force participation rate
Chosen  Unemployment rate ✕                                [Advanced]
```

- Where: the existing PlacePicker search (pkg/geocode) resolved to a Data
  Commons place, plus the ability to pick "World" (`Earth`). The "each"
  dropdown lists only child types that exist for that place (builder: via
  website or v2 node API). The map from PlacePicker can set Where.
- What: breadcrumb + one level of children at a time (cascading list, not a
  deep indented tree, to fit the narrow editor). Clicking a group drills in;
  breadcrumb steps back out. Leaves are checkboxes. Counts and empty-branch
  hiding when availability is known; on the fallback, all branches shown
  with no counts.
- Availability is checked against the place(s) that will actually be
  queried: the scope itself, or (when "each" is set) the scope's children —
  builder's call how to sample children cheaply.
- Picking/unpicking a measure runs the query.
- Advanced: shows today's raw Variable/Places fields (and the "Add place"
  helper already built), for DCIDs and expressions.

## Results

- `buildFrames` names series `"<place name> · <variable name>"`.
- Labels: `place` = place name, `variable` = variable name, plus
  `place_dcid` and `variable_dcid`. `period` kept.
- Names come from one batched v2 node `->name` lookup per query for the
  variables and entities returned (cached ~24h). If that lookup fails, fall
  back to DCIDs (today's behaviour) rather than failing the query.
- Note: this changes series names for existing dashboards (from DCIDs to
  names). Acceptable; called out in the changelog.

## Settings page

- "Data Commons" field → **Data Commons key**, first, tooltip: "Paste the
  *Key* from apikeys.datacommons.org — not the Secret."
- "API Key" → **Generic connector key**, not required, tooltip: "Only used by
  generic-connector specs that reference ${apiKey}."
- Remove the leftover template "Path" field (verify nothing reads `path`
  before removing).
- A 401/403 from Data Commons adds "check you pasted the Key, not the
  Secret" to the error.

## Decisions after review (designer's calls — user may veto)

1. **Where: name → DCID.** Typed search and map share one path: geocode
   (pkg/geocode, gives context like "Washington, United States" vs
   "Washington, District of Columbia") → lat/lon → `datacommons/places`
   (PlacesAt) → pick the candidate whose type matches the geocode result's
   kind (country→Country, state→State/AdministrativeArea1,
   county→County/AdministrativeArea2, city/town/village→City etc.), else the
   smallest candidate. The other candidates show as one-click alternatives
   ("also: Washington State, United States"). Plus a fixed "World" (`Earth`)
   option. Not DC's name resolve: verified `Washington` returns dozens of
   unnamed candidates.
2. **No key yet.** The tree browses keyless where it can (website endpoint);
   anything needing the key (fallback tree, names, queries) shows one clear
   "Add your Data Commons key in the datasource settings" message with a
   link, not an error per call.
3. **Availability with "each".** Check the website endpoint with a sample of
   up to 10 children of the scope (plus the scope itself); a branch shows if
   any sampled place has data. Counts are indicative, not exact. Children
   list cached 24h. Target: tree level opens in under ~2 s uncached.
4. **Series cap.** Today a query over 100 series errors. With "each", allow
   up to 500 series when one measure is chosen (World › each Country ›
   Population ≈ 250 series), keep 100 for several measures, and say so in
   the error. The editor hints that Bar chart, Table or Geomap suit "each"
   queries better than a time series.
5. **Advanced vs tree.** A saved query with `places` and no `place` opens in
   Advanced, unchanged — nothing is rewritten on open. A "Browse" button
   starts the tree fresh (keeps the chosen measures, clears `places` only
   when the user picks a Where). Editing in Advanced clears `place`/`each`.
6. **Name change scope.** Only the Data Commons connector's frames change.
   Hydra's dashboards do not use Data Commons today, so nothing there breaks.
7. **Path field.** Only `ConfigEditor.tsx` reads `jsonData.path`; remove the
   field from the editor and the `path` key from the options type. No
   `plugin.json` change.
8. **Version/deploy.** Bump `package.json` version (minor); deploy the way
   1.3.0 was (build, copy dist onto the test Grafana's plugin volume, restart the pod).
   No git pushes; no commits unless asked.

## Left to the builder

- Exact resource endpoint names and response shapes (follow the existing
  `searchHandler` pattern in `pkg/plugin/resources.go`).
- How to detect child place types for "each", and how to sample children for
  availability.
- Encoding of `topic`.
- Fallback detection and caching details.
- Tests: Go unit tests with httptest fakes for each new upstream call
  (website + fallback), frame naming, and the `place`/`each` → entity
  resolution including backward compatibility with `places`.

## Delivery

Build, deploy to a test Grafana (bump plugin version), and verify in the browser:
World › each Country › Demographics › Population draws one series per
country with country names; Canada › each Province › Economy finds an
unemployment measure; an old `places: country/USA` query still runs.
Nothing is committed unless the user asks.
