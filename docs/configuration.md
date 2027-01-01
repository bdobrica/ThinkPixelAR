# Process configuration

ThinkPixelAR loads trusted operator configuration through the internal typed
configuration boundary. Configuration never comes from Workspace content,
agent images, harness state, model output, or other sandbox-controlled input.

## Loading and precedence

Configuration is applied in this order, with later sources taking precedence:

1. conservative built-in defaults;
2. an optional JSON file selected by `THINKPIXELAR_CONFIG_FILE` or an explicit
   process bootstrap option; and
3. individual environment variables.

JSON files are limited to 1 MiB and decoded strictly. Unknown fields, malformed
values, multiple JSON values, invalid or oversized addresses and PostgreSQL
URLs, non-positive or excessive timeouts, and unknown deployment environments
fail startup. A failed load returns no partially validated configuration.

The top-level file shape is:

```json
{
  "environment": "production",
  "logging": {
    "level": "info"
  },
  "http": {
    "listen_address": "0.0.0.0:8080",
    "read_header_timeout": "5s",
    "read_timeout": "30s",
    "write_timeout": "30s",
    "idle_timeout": "2m",
    "shutdown_timeout": "30s",
    "stream_poll_interval": "1s",
    "stream_heartbeat_interval": "15s",
    "stream_write_timeout": "5s",
    "stream_query_timeout": "5s",
    "stream_lifetime": "15m"
  },
  "database": {
    "url": "postgres://user:password@database.example/thinkpixelar",
    "max_open_conns": 8,
    "max_idle_conns": 4
  },
  "kubernetes": {
    "mode": "in-cluster",
    "namespace": "thinkpixel-sandboxes",
    "api_timeout": "15s",
    "qps": 50,
    "burst": 100
  }
}
```

The example credential is illustrative only. Do not commit real credentials.
Prefer injecting `THINKPIXELAR_DATABASE_URL` through the deployment's approved
secret mechanism instead of placing it in a file.

## Trace export

AR creates W3C trace context by default. To export spans over OTLP/HTTP, set
`OTEL_EXPORTER_OTLP_ENDPOINT=https://collector.example:4318` or set the full
trace URL in `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`. The latter takes precedence.
With neither endpoint configured, spans stay within the process. Use a trusted,
access-controlled collector and inject any collector credentials through the
standard OpenTelemetry exporter environment variables. Reserve HTTP for
isolated transport. The SDK supports `OTEL_TRACES_SAMPLER` and
`OTEL_TRACES_SAMPLER_ARG`. Set `OTEL_TRACES_SAMPLER=always_on` for a disposable
trace qualification. [OTLP/HTTP exporter settings](https://pkg.go.dev/go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp@v1.48.0)

The successful execution-create span is named
`POST /v1/sessions/{session_id}/executions` and carries the opaque
`thinkpixelar.execution.id` attribute. The response's `traceparent` identifies
that server span. Configure trace retention and operator access at the backend.

## Process, HTTP, database, and authentication settings

Every process setting supports both a JSON field in `THINKPIXELAR_CONFIG_FILE`
and an environment override:

| JSON field | Environment override | Default / constraints |
| --- | --- | --- |
| — | `THINKPIXELAR_CONFIG_FILE` | Optional JSON configuration path (max 1 MiB). |
| `environment` | `THINKPIXELAR_ENVIRONMENT` | `development` (default), `test`, or `production`. |
| `logging.level` | `THINKPIXELAR_LOG_LEVEL` | `info` (default); one of `debug`, `info`, `warn`, `error`. |
| `http.listen_address` | `THINKPIXELAR_HTTP_LISTEN_ADDRESS` | `127.0.0.1:8080` (`host:port`; non-loopback in `production`). |
| `http.read_header_timeout` | `THINKPIXELAR_HTTP_READ_HEADER_TIMEOUT` | `5s` (positive, max `10m`). |
| `http.read_timeout` | `THINKPIXELAR_HTTP_READ_TIMEOUT` | `30s` (positive, max `10m`). |
| `http.write_timeout` | `THINKPIXELAR_HTTP_WRITE_TIMEOUT` | `30s` (positive, max `10m`). |
| `http.idle_timeout` | `THINKPIXELAR_HTTP_IDLE_TIMEOUT` | `2m` (positive, max `10m`). |
| `http.shutdown_timeout` | `THINKPIXELAR_HTTP_SHUTDOWN_TIMEOUT` | `30s` (positive, max `10m`). |
| `http.stream_poll_interval` | `THINKPIXELAR_HTTP_STREAM_POLL_INTERVAL` | `1s` (`100ms`–`30s`). |
| `http.stream_heartbeat_interval` | `THINKPIXELAR_HTTP_STREAM_HEARTBEAT_INTERVAL` | `15s` (`1s`–`5m`). |
| `http.stream_write_timeout` | `THINKPIXELAR_HTTP_STREAM_WRITE_TIMEOUT` | `5s` (`1s`–`2m`). |
| `http.stream_query_timeout` | `THINKPIXELAR_HTTP_STREAM_QUERY_TIMEOUT` | `5s` (`1s`–`1m`). |
| `http.stream_lifetime` | `THINKPIXELAR_HTTP_STREAM_LIFETIME` | `15m` (`10s`–`1h`). |
| `database.url` | `THINKPIXELAR_DATABASE_URL` | PostgreSQL URL; treated as `Restricted`. |
| `database.max_open_conns` | `THINKPIXELAR_DATABASE_MAX_OPEN_CONNS` | `8` (`1`–`256`). |
| `database.max_idle_conns` | `THINKPIXELAR_DATABASE_MAX_IDLE_CONNS` | `4` (`0`–`database.max_open_conns`). |
| `authentication.mode` | `THINKPIXELAR_AUTH_MODE` | `disabled` (default) or explicit `local` API authentication. |
| `authentication.token` | `THINKPIXELAR_AUTH_TOKEN` | Local API bearer credential: 32 random bytes encoded as unpadded base64url; treated as `Restricted`. |
| `authentication.tenant_id` | `THINKPIXELAR_AUTH_TENANT_ID` | Fixed local caller tenant, a canonical UUIDv7. |
| `authentication.subject` | `THINKPIXELAR_AUTH_SUBJECT` | Fixed stable local caller identifier, 1–128 characters (`A-Z`, `a-z`, digits, `.`, `_`, `:`, `@`, `-`; first character alphanumeric). |
| `authentication.expires_at` | `THINKPIXELAR_AUTH_EXPIRES_AT` | Absolute RFC3339 credential expiry, in the next 24 hours at startup. |
| `local_sessions` | `THINKPIXELAR_LOCAL_SESSIONS_FILE` | Approved runtime/profile JSON object inline in config file or loaded from a separate JSON file path via env var. |
| `kubernetes.*` | `THINKPIXELAR_KUBERNETES_*` | Optional unless runtime/agentd workers are enabled; see [Kubernetes configuration](kubernetes-configuration.md). |

## Safe defaults and production validation

The default environment is `development`, the listener is loopback-only at
`127.0.0.1:8080`, and no database credential is synthesized. Production mode
rejects loopback listeners and requires a PostgreSQL URL with a host and
database name. Environment variables can override file values, including with
an explicitly empty value; validation then decides whether the result is
acceptable.

The database URL uses a secret wrapper whose text, formatted, and JSON forms
emit `[REDACTED]`. Diagnostic boundaries and the structured JSON logger also
remove the exact loaded URL, embedded password, and authentication token. Code
must call `Reveal` only at the narrow adapter boundary that opens the database
connection. Whole configuration objects and process environments must not be
logged. This supports, but does not replace, the recursive logging redaction
required by ENG-005 and the normative
[data-classification contract](security/data-classification.md).

## Runtime settings

The optional `runtime` object accepts the settings below. Environment values
override file values. Restart AR to apply changes to new operations. Use a
protected operator file for each configured path and provide both paths to enable
the Workspace and Execution workers. Durations use Go duration strings in whole
milliseconds.

| JSON field under `runtime` | Environment override | Default / range |
| --- | --- | --- |
| `workspace_config_file` | `THINKPIXELAR_RUNTIME_CONFIG_FILE` | Unset |
| `agentd_config_file` | `THINKPIXELAR_AGENTD_CONFIG_FILE` | Unset |
| `provision_timeout` | `THINKPIXELAR_PROVISION_TIMEOUT` | `30s` (`1s`–`5m`) |
| `storage_timeout` | `THINKPIXELAR_STORAGE_TIMEOUT` | `10s` (`1s`–`1m`) |
| `finalize_timeout` | `THINKPIXELAR_FINALIZE_TIMEOUT` | `30s` (`1s`–`2m`) |
| `checkpoint_timeout` | `THINKPIXELAR_CHECKPOINT_TIMEOUT` | `2m` (`1s`–`5m`) |
| `turn_timeout` | `THINKPIXELAR_TURN_TIMEOUT` | `4m` (`1s`–`10m`) |
| `harness_start_timeout` | `THINKPIXELAR_HARNESS_START_TIMEOUT` | `18s` (`1s`–`1m`), also limited by Pod termination grace |
| `harness_stop_grace` | `THINKPIXELAR_HARNESS_STOP_GRACE` | `1s` (`100ms`–`4s`; `stop_grace + kill_wait < 5s`) |
| `harness_kill_wait` | `THINKPIXELAR_HARNESS_KILL_WAIT` | `1s` (`100ms`–`4s`; `stop_grace + kill_wait < 5s`) |
| `ag_request_timeout` | `THINKPIXELAR_AG_REQUEST_TIMEOUT` | `10s` (`1s`–`1m`) |
| `ag_heartbeat_interval` | `THINKPIXELAR_AG_HEARTBEAT_INTERVAL` | `10s` (`1s`–`1m`) |
| `work_poll_interval` | `THINKPIXELAR_WORK_POLL_INTERVAL` | `1s` (`250ms`–`30s`) |
| `local_grant_duration` | `THINKPIXELAR_LOCAL_GRANT_DURATION` | `10m` (`10s`–`1h`) |
| `local_max_grant_duration` | `THINKPIXELAR_LOCAL_MAX_GRANT_DURATION` | `10m` (`local_grant_duration`–`24h`) |
| `mint_timeout` | `THINKPIXELAR_LLMGW_MINT_TIMEOUT` | `25s` (`1s`–`1m`) |
| `revoke_timeout` | `THINKPIXELAR_LLMGW_REVOKE_TIMEOUT` | `18s` (`1s`–`1m`) |
| `llmgw_rate_limit_per_minute` | `THINKPIXELAR_LLMGW_RATE_LIMIT_PER_MINUTE` | `12` (`1`–`600`) |
| `tool_credential_wait` | `THINKPIXELAR_TOOL_CREDENTIAL_WAIT` | `75s` (`1s`–`5m`) |
| `mcp_request_timeout` | `TPTG_MCP_REQUEST_TIMEOUT` | `10s` (`1s`–`2m`) |
| `mcp_framing_timeout` | `TPTG_MCP_FRAMING_TIMEOUT` | `5s` (`1s`–`2m`) |
| `mcp_setup_timeout` | `TPTG_MCP_SETUP_TIMEOUT` | `5s` (`1s`–`2m`) |
| `cleanup_interval` | `THINKPIXELAR_CLEANUP_INTERVAL` | `5s` (`5s`–`1m`) |
| `cleanup_budget` | `THINKPIXELAR_CLEANUP_BUDGET` | `5s` (`1s`–`30s`) |
| `cleanup_batch_size` | `THINKPIXELAR_CLEANUP_BATCH_SIZE` | `32` (`1`–`128`) |
| `agentd_max_connections` | `THINKPIXELAR_AGENTD_MAX_CONNECTIONS` | `8` (`1`–`256`) |

Set the MCP dispatch budget to the same value in AR and TG. The Codex tool
budget covers dispatch, framing, setup, and result delivery. Allow finalization
enough time for an AG request and the subsequent storage commit. On constrained
or slow-disk deployments, adjust `storage_timeout`, `checkpoint_timeout`,
`finalize_timeout`, `cleanup_budget`, and `http.stream_query_timeout` to fit
measured flush latency. The approved Run deadline and current lease continue to
bound authorized activity.

## Companion command settings

- **`cmd/migrate`**: reads `-database-url`, `THINKPIXELAR_DATABASE_URL`, or
  `database.url` from `THINKPIXELAR_CONFIG_FILE`. The migration timeout accepts
  `-timeout` or `THINKPIXELAR_MIGRATE_TIMEOUT` (default `2m`).
- **`cmd/thinkpixel-session-resume`**: reads `-config` or
  `THINKPIXELAR_RESUME_CONFIG_FILE`, connects using `THINKPIXELAR_DATABASE_URL`
  or `database.url` from `THINKPIXELAR_CONFIG_FILE`, and uses
  `THINKPIXELAR_STORAGE_TIMEOUT` (or `runtime.storage_timeout`, default `10s`)
  for its startup database check.

## Local API authentication for development

`API-002` supplies one explicitly configured local caller. It requires the
`development` or `test` environment and a literal loopback listener (`127.0.0.1`
or `::1`, for example). Production, wildcard listeners, DNS hostnames, incomplete
credentials and expired credentials fail startup. Supplying credentials without
selecting `local` also fails; there is no default token or authentication fallback.

The equivalent JSON object is `authentication` with fields `mode`, `token`,
`tenant_id`, `subject`, and `expires_at`. Prefer injecting the token through the
environment instead of saving it in a configuration file. The existing secret
wrapper and diagnostic redaction also cover this token.

For a local Linux development shell:

```sh
export THINKPIXELAR_ENVIRONMENT=development
export THINKPIXELAR_HTTP_LISTEN_ADDRESS=127.0.0.1:8080
export THINKPIXELAR_AUTH_MODE=local
export THINKPIXELAR_AUTH_TOKEN="$(python3 -c 'import secrets; print(secrets.token_urlsafe(32))')"
export THINKPIXELAR_AUTH_TENANT_ID=018bcfe5-6800-7000-8000-000000000001
export THINKPIXELAR_AUTH_SUBJECT=demo-operator
export THINKPIXELAR_AUTH_EXPIRES_AT="$(date -u -d '+1 hour' +%Y-%m-%dT%H:%M:%SZ)"
```

Send `Authorization: Bearer <token>` on application requests. The credential is
accepted only from a loopback peer, in one Authorization header, before the fixed
expiry. Identity comes exclusively from operator configuration; request bodies,
query parameters and forwarding/identity headers cannot select a caller. Existing
SSE handlers repeat authentication while streaming, so expiry ends access. Rotate
or retire the credential by replacing configuration and restarting the process;
restart does not extend its absolute expiry. Keep tenant and subject unchanged
when rotating to preserve the caller identity used for ownership/idempotency.

Keep this single-operator credential on the loopback client and AR process.
Production OIDC/JWT verification is `API-001`. Execution admission still requires
its own authority check.

## Local Session creation

Supply one `local_sessions` object inside `THINKPIXELAR_CONFIG_FILE` or point
`THINKPIXELAR_LOCAL_SESSIONS_FILE` to a JSON file containing that object, and
set `THINKPIXELAR_DATABASE_URL` (or `database.url`) to a migrated PostgreSQL
database. The configured tenant must already exist and be `ACTIVE`. The service
checks tenant status inside each Session transaction, including replay. A
restricted database role needs privileges for `SELECT … FOR SHARE` on `tenants`
and for the Session, event, outbox, and idempotency writes.

| `local_sessions` field | Value |
| --- | --- |
| `runtime_id`, `agent_id`, `agent_version_id` | Approved identifiers. Use `runtime_id` as `agent_runtime_spec_id` in the request. |
| `manifest`, `manifest_digest` | [AgentRuntimeSpec](contracts/agent-runtime-spec.md) JSON object with an immutable OCI image, and its RFC 8785 SHA-256 digest. |
| `profile`, `profile_digest` | [Runtime Profile](contracts/runtime-profiles.md) JSON object, and its RFC 8785 SHA-256 digest. Use the profile's `name` as `runtime_profile_id`. |
| `implementation` | JSON object with the reviewed implementation mapping. Its `references` must match the profile's `implementation` object. |
| `policy_digest`, `qualification_digest` | `sha256:<hex>` identifiers of the reviewed local policy and external qualification evidence for the exact pair and implementation mapping. |

Use the reviewed documents and digests from the trusted operator approval. AR
validates the manifest, profile, pins, and reference mapping at startup and
records the evidence with the provisioning intent. Live runtime and platform
qualification belongs to the compute path. See the executable demo for a
disposable PostgreSQL fixture and the expected response.
[DEMO-001 reproduction](../cmd/thinkpixelar/README.md#demo-001-create-and-replay-a-session)

For a model-only governed evaluation, set `Governed.ToolCalls` to zero in the
protected Workspace configuration. Set `Execution.BudgetRoute` in the agentd
host configuration to an object with `provider_id`, `model_id`, and
`max_output_tokens` for the approved LLMGW route. Set `Execution.Model` to the
exact pinned provider model. The Run must contain the matching zero tool grant
and a USD micro-unit budget. See the [governed integration contract](contracts/thinkpixelag-authority-integration.md#model-only-governed-evaluation).

For a dedicated shadow lane that observes a sandbox-local write, set
`ObserveWorkspace: true` in the protected Workspace configuration. The lane
requires `Governed.ToolCalls: 0` and an immutable single-file `Artifact`
with an explicit `File`. Omit `Checkpoint` and keep serving-state storage,
routes and credentials outside the lane. Configure `Execution.BudgetRoute.tool_name`
for the approved top-level client-side local function, with an empty
`tool_namespace`. Keep the host-only `MCPEndpoint` outside the lane's egress
policy. The observation is disabled by default.
[Workspace observation contract](contracts/thinkpixelag-authority-integration.md#observe-one-sandbox-local-workspace-file)
