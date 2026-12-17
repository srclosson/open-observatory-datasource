# Security policy

## Supported versions

Security fixes go into the latest release. Upgrade to it before reporting, in case the issue is already fixed.

| Version | Supported |
| ------- | --------- |
| 1.4.x   | Yes       |
| < 1.4   | No        |

## Reporting a vulnerability

Please don't open a public issue for a security problem. Report it privately through GitHub instead:

1. Go to the [Security tab](https://github.com/srclosson/open-observatory-datasource/security) of this repository.
2. Click **Report a vulnerability**.

Include the plugin and Grafana versions, the connector involved, and the steps or query that show the problem. A proof of concept helps.

This project is maintained on a volunteer basis, so responses are best effort. You'll get an acknowledgement, then updates as the issue is confirmed and fixed. Fixes are released as a new version, with a GitHub security advisory crediting you unless you'd rather not be named.

## What's in scope

The plugin's backend fetches data from public APIs on behalf of Grafana users, so the most relevant issues are:

- **Server-side request forgery.** The generic JSON/CSV connector and the CKAN catalog connector fetch URLs that users supply. The backend refuses loopback, private, link-local and other internal addresses, checked on the resolved IP at connect time, so DNS names and redirects are covered too. A way around that check is a vulnerability. Setting `OPENOBSERVATORY_ALLOW_PRIVATE_NETWORKS=true` turns the check off on purpose and is not a bypass.
- **Secret exposure.** API keys (the Google Data Commons key, and keys used by generic connector specs through `${apiKey}`) are stored in Grafana's encrypted `secureJsonData`. Any path that returns them to the browser, writes them to logs, or sends them to a host other than the one they're meant for is in scope.
- **Injection or unsafe rendering** in the query editors, or in data returned from an upstream API and shown in Grafana.
- **Denial of service** against Grafana caused by a crafted query or upstream response, such as unbounded memory use.

Out of scope: the accuracy or availability of the upstream data sources (report those to the provider), and issues in Grafana itself (report those to [Grafana Labs](https://grafana.com/security/)).
