# Shared configuration files

| File | What it is |
|---|---|
| `hydra.shared.env` | The authorization server's settings that are the same in every deployment: `docker-compose.yml`, the on-premises bundle and the deployment scripts all read it. What differs between them (addresses, secrets) is set by each. |
| `prometheus.yml`, `alertmanager.yml`, `alerting_rules.yml` | The monitoring stack of `docker-compose.monitoring.yml`. |

The API takes its settings from environment variables (`AUTHWAY_*`), or from an
`.env` in the directory it is started from; see
[CONFIGURATION.md](../CONFIGURATION.md).
