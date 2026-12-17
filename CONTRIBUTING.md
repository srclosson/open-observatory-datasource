# Contributing

Thanks for helping. Bug reports, connector requests and pull requests are all welcome.

## Issues

- **Bugs:** open an [issue](https://github.com/srclosson/open-observatory-datasource/issues) with the plugin and Grafana versions, the connector, the query parameters, and what you expected to see. A screenshot or the response from Grafana's Query inspector helps.
- **New connectors:** open an issue with the data source's API documentation, its licence or terms of use, and whether it needs an API key. Public, documented APIs that allow reuse are the best fit.
- **Security problems:** don't open an issue. Follow [SECURITY.md](SECURITY.md).

## Development setup

You need Node.js 24 (see `.nvmrc`), Go 1.26 (see `go.mod`), [mage](https://magefile.org) and Docker.

```bash
npm install
npm run build        # frontend, webpack via .config/
mage -v buildAll     # backend binaries for every platform
npm run server       # Grafana in Docker with the plugin, a datasource and the example dashboards
```

Grafana runs at http://localhost:3000. For live-reloading frontend work, run `npm run dev` in another terminal.

`docker-compose.dev.yaml` builds the plugin inside the image instead, and signs you in as admin without a login:

```bash
docker compose -f docker-compose.dev.yaml up --build
```

To try the Google Data Commons connector, export `DATACOMMONS_API_KEY` (free at [apikeys.datacommons.org](https://apikeys.datacommons.org)) before starting Grafana. Every other connector works without a key.

## Checks

CI runs these on every pull request; run them before you push:

```bash
npm run typecheck
npm run lint
npm run test:ci      # frontend unit tests
go test ./pkg/...    # backend tests
npm run e2e          # Playwright end-to-end tests, against a running Grafana
```

Grafana's [plugin validator](https://github.com/grafana/plugin-validator) runs on catalog submissions. To run it locally, build the frontend and backend, zip `dist/` into a folder named after the plugin ID, and run `npx @grafana/plugin-validator@latest -sourceCodeUri <source.zip> <plugin.zip>`.

## Project layout

| Path                     | What's there                                                                       |
| ------------------------ | ---------------------------------------------------------------------------------- |
| `pkg/connectors/<name>/` | One backend connector per data source (World Bank, NWS, StatCan, ...)              |
| `pkg/plugin/`            | The Grafana datasource: query routing, resource handlers, health check             |
| `pkg/plugin/builtins.go` | Where connectors are registered                                                    |
| `pkg/netguard/`          | HTTP clients that block private and internal addresses for user-supplied URLs      |
| `pkg/frames/`            | Builds Grafana data frames with consistent fields and metadata                     |
| `src/components/`        | Query editors, one per connector, plus the config editor and place picker          |
| `connectors/`            | Example declarative (YAML) connector specs                                         |
| `dashboards/`            | `build_weather_desk.py`, which generates the example dashboards                    |
| `provisioning/`          | Datasource and dashboards that `docker compose up` loads                           |
| `.config/`               | Managed by `@grafana/create-plugin`. Don't edit it; extend the config at the root. |

## Adding a connector

1. Create `pkg/connectors/<name>/` with a type that implements the `Connector` interface in `pkg/connectors/connector.go`. Look at `usgs` for a small example and `worldbank` for one with search.
2. Build frames with `pkg/frames` so the results look like the other connectors: a `Time` field, a `Value` field and constant label fields such as `source` and `unit`.
3. If users can supply URLs or hosts, fetch them with a `pkg/netguard` client.
4. Register the connector in `pkg/plugin/builtins.go`.
5. Add a query editor in `src/components/` and route to it from `src/components/QueryEditor.tsx`.
6. Add tests next to the code. Serve recorded upstream responses from an `httptest` server rather than calling the live API (see `worldbank_test.go`).
7. Add the connector to the table in `README.md` (and `src/README.md`, which the plugin catalog shows), noting the data licence and whether a key is needed.

## Example dashboards

The dashboards in `provisioning/dashboards/` are generated. Edit `dashboards/build_weather_desk.py`, then regenerate them:

```bash
python3 dashboards/build_weather_desk.py
```

Use only built-in Grafana panels so the dashboards work wherever the plugin is installed, and don't reference a datasource by uid.

## Pull requests

- Keep each pull request to one change, and describe what it does and how you tested it.
- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org) (`feat:`, `fix:`, `docs:`, `chore:`), as in the existing history.
- Add a line to the `Unreleased` section of `CHANGELOG.md` for anything users will notice.
- Don't change the plugin ID or type in `src/plugin.json`. Changes to `plugin.json` need a Grafana restart to show up.

By contributing, you agree that your contribution is licensed under the [Apache License 2.0](LICENSE).
