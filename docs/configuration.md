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

The initial file shape is:

```json
{
  "environment": "production",
  "http": {
    "listen_address": "0.0.0.0:8080",
    "read_header_timeout": "5s",
    "read_timeout": "30s",
    "write_timeout": "30s",
    "idle_timeout": "2m",
    "shutdown_timeout": "30s"
  },
  "database": {
    "url": "postgres://user:password@database.example/thinkpixelar"
  }
}
```

The example credential is illustrative only. Do not commit real credentials.
Prefer injecting `THINKPIXELAR_DATABASE_URL` through the deployment's approved
secret mechanism instead of placing it in a file.

## Environment variables

| Variable | Meaning |
| --- | --- |
| `THINKPIXELAR_CONFIG_FILE` | Optional JSON configuration path. |
| `THINKPIXELAR_ENVIRONMENT` | `development`, `test`, or `production`. |
| `THINKPIXELAR_HTTP_LISTEN_ADDRESS` | HTTP `host:port` listener. |
| `THINKPIXELAR_HTTP_READ_HEADER_TIMEOUT` | Positive Go duration, at most 10 minutes. |
| `THINKPIXELAR_HTTP_READ_TIMEOUT` | Positive Go duration, at most 10 minutes. |
| `THINKPIXELAR_HTTP_WRITE_TIMEOUT` | Positive Go duration, at most 10 minutes. |
| `THINKPIXELAR_HTTP_IDLE_TIMEOUT` | Positive Go duration, at most 10 minutes. |
| `THINKPIXELAR_HTTP_SHUTDOWN_TIMEOUT` | Positive Go duration, at most 10 minutes. |
| `THINKPIXELAR_DATABASE_URL` | PostgreSQL URL; treated as `Restricted`. |
| `THINKPIXELAR_AUTH_MODE` | `disabled` (default) or explicit `local` API authentication. |
| `THINKPIXELAR_AUTH_TOKEN` | Local API bearer credential: 32 random bytes encoded as unpadded base64url; treated as `Restricted`. |
| `THINKPIXELAR_AUTH_TENANT_ID` | Fixed local caller tenant, a canonical UUIDv7. |
| `THINKPIXELAR_AUTH_SUBJECT` | Fixed stable local caller identifier, 1–128 characters (`A-Z`, `a-z`, digits, `.`, `_`, `:`, `@`, `-`; first character alphanumeric). |
| `THINKPIXELAR_AUTH_EXPIRES_AT` | Absolute RFC3339 credential expiry, in the next 24 hours at startup. |

## Safe defaults and production validation

The default environment is `development`, the listener is loopback-only at
`127.0.0.1:8080`, and no database credential is synthesized. Production mode
rejects loopback listeners and requires a PostgreSQL URL with a host and
database name. Environment variables can override file values, including with
an explicitly empty value; validation then decides whether the result is
acceptable.

The database URL uses a secret wrapper whose text, formatted, and JSON forms
emit `[REDACTED]`. Diagnostic boundaries can also remove the exact loaded URL
and its embedded password. Code must call `Reveal` only at the narrow adapter
boundary that opens the database connection. Whole configuration objects and
process environments must not be logged. This supports, but does not replace,
the recursive logging redaction required by ENG-005 and the normative
[data-classification contract](security/data-classification.md).

## Runtime settings

The optional `runtime` object accepts the settings below. Environment values
override file values. Restart AR to apply changes to new operations. Use a
protected operator file for each configured path and provide both paths to enable
the Workspace and Execution workers. Durations use Go duration strings in whole
milliseconds with a minimum of one second.

| JSON field under `runtime` | Environment override | Default / maximum |
| --- | --- | --- |
| `workspace_config_file` | `THINKPIXELAR_RUNTIME_CONFIG_FILE` | Unset |
| `agentd_config_file` | `THINKPIXELAR_AGENTD_CONFIG_FILE` | Unset |
| `provision_timeout` | `THINKPIXELAR_PROVISION_TIMEOUT` | `30s` / `5m` |
| `storage_timeout` | `THINKPIXELAR_STORAGE_TIMEOUT` | `10s` / `1m` |
| `finalize_timeout` | `THINKPIXELAR_FINALIZE_TIMEOUT` | `30s` / `2m` |
| `checkpoint_timeout` | `THINKPIXELAR_CHECKPOINT_TIMEOUT` | `2m` / `5m` |
| `turn_timeout` | `THINKPIXELAR_TURN_TIMEOUT` | `4m` / `10m` |
| `harness_start_timeout` | `THINKPIXELAR_HARNESS_START_TIMEOUT` | `18s` / `1m`, also limited by Pod termination grace |
| `ag_request_timeout` | `THINKPIXELAR_AG_REQUEST_TIMEOUT` | `10s` / `1m` |
| `mint_timeout` | `THINKPIXELAR_LLMGW_MINT_TIMEOUT` | `25s` / `1m` |
| `revoke_timeout` | `THINKPIXELAR_LLMGW_REVOKE_TIMEOUT` | `18s` / `1m` |
| `tool_credential_wait` | `THINKPIXELAR_TOOL_CREDENTIAL_WAIT` | `75s` / `5m` |
| `mcp_request_timeout` | `TPTG_MCP_REQUEST_TIMEOUT` | `10s` / `2m` |
| `mcp_framing_timeout` | `TPTG_MCP_FRAMING_TIMEOUT` | `5s` / `2m` |
| `mcp_setup_timeout` | `TPTG_MCP_SETUP_TIMEOUT` | `5s` / `2m` |

Set the MCP dispatch budget to the same value in AR and TG. The Codex tool
budget covers dispatch, framing, setup, and result delivery. Allow finalization
enough time for an AG request and the subsequent storage commit. The approved
Run deadline and current lease continue to bound authorized activity.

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

Set `THINKPIXELAR_CONFIG_FILE` to a trusted JSON configuration with one
`local_sessions` object and set `THINKPIXELAR_DATABASE_URL` to a migrated
PostgreSQL database. The configured tenant must already exist and be `ACTIVE`.
The service checks tenant status inside each Session transaction, including
replay. A restricted database role needs privileges for `SELECT … FOR SHARE`
on `tenants` and for the Session, event, outbox, and idempotency writes.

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
