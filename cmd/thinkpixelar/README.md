# thinkpixelar

This command runs the AR control-plane HTTP server. Configuration is loaded as
documented in [`docs/configuration.md`](../../docs/configuration.md). It serves
health, metrics, and authority diagnostics. On loopback in development or test,
it can create a durable Session with explicit local authentication and an
operator-approved runtime. Production rejects local authentication.

## DEMO-001: Create and replay a Session

From the repository root, start the pinned PostgreSQL development service and
apply migrations to a fresh database. Use a disposable database for this check.

```sh
make db-up
export THINKPIXELAR_DATABASE_URL='postgres://thinkpixelar:thinkpixelar-development-only@127.0.0.1:55432/thinkpixelar?sslmode=disable'
make migrate ARGS=up
THINKPIXELAR_TEST_DATABASE_URL="$THINKPIXELAR_DATABASE_URL" \
  go test -v ./cmd/thinkpixelar -run '^TestDemo001Process$' -count=1
```

The test inserts a fresh tenant and supplies a runtime/profile approval fixture
to the compiled `thinkpixelar` binary. Expect `DEMO-001 PASS` and one durable
`PROVISIONING` Session. The check covers same-key replay across process restart,
conflicting reuse of a key, unauthenticated requests, suspended-tenant replay,
and production startup rejection.

For a manual run, configure [local authentication and Session creation](../../docs/configuration.md#local-session-creation)
and start the built binary. Set `runtime_id` and `profile_id` to the approved
identifiers, then send the same request twice. Use a new idempotency key for each
new Session. A successful replay returns `201`, the same `Location` and body,
and `Idempotency-Replayed: true`.

```sh
body=$(jq -nc --arg runtime "$runtime_id" --arg profile "$profile_id" \
  '{agent_runtime_spec_id:$runtime,runtime_profile_id:$profile,source:{kind:"empty"}}')
for attempt in 1 2; do
  curl --noproxy '*' -fsS -i http://127.0.0.1:8080/v1/sessions \
    -H @- -H 'Content-Type: application/json' \
    -H 'Idempotency-Key: demo-001-manual-session' --data "$body" <<EOF
Authorization: Bearer $THINKPIXELAR_AUTH_TOKEN
EOF
done
```

The `workspace_id` identifies a provisioning reservation. Workspace creation and
transition to `READY` are the next demo step.
## Provision a Workspace and admit an Execution

Set `runtime.workspace_config_file` and `runtime.agentd_config_file` in AR's
configuration. The protected Workspace JSON file contains
`Version` (1), `NamespaceUID`, `RuntimeClass`, `RuntimeClassUID`,
`RuntimeHandler`, `StorageClass`, `StorageClassUID`, `StorageProvisioner`,
`UserID`, and `GroupID`. Set
`THINKPIXELAR_KUBERNETES_NAMESPACE` to an isolated namespace with restricted
Pod Security and default-deny network policy, using an operator-configured
microVM RuntimeClass and an approved image pinned by digest for the target
architecture (`amd64` or `arm64`). In development, set
`THINKPIXELAR_KUBERNETES_MODE=development` and
`THINKPIXELAR_KUBERNETES_KUBECONFIG` to an operator-protected kubeconfig. The
worker reads the pinned namespace, RuntimeClass and StorageClass, manages its
own Pods and PVCs, and projects no Kubernetes credential into the initializer.

Create an empty Session and read `GET /v1/sessions/{id}/events/stream` using
the same loopback bearer credential. Once its Session state is `READY`, submit
`POST /v1/sessions/{id}/executions` with `{"input":"Reply with exactly TPSMOKE."}`,
the event's quoted state version as `If-Match`, and an idempotency key of at
least 16 characters. Repeating the same request returns the original accepted
Execution. Its current state is visible through `GET /v1/executions/{id}`.

On the homelab, use `zfs-local` for new Workspace and vendor-state PVCs. Pin
its current UID in `StorageClassUID` and set `StorageProvisioner` to
`org.democratic-csi.local`. The StorageClass must use
`WaitForFirstConsumer` and be available on the selected Kata node.

See the [local Milestone 1 runbook](../../docs/operations/local-milestone-one.md)
for the approved-file source, agentd and LLMGW setup, and the two-turn
suspend and resume workflow.

## Governed execution

The operator can run the same approved-file lifecycle under an admitted
ThinkPixelAG Run. Add `Governed` to the protected Workspace configuration and set
`Mode` to `thinkpixelag` in the agentd listener configuration. Pin the AG agent
ID and immutable version digest in the runtime approval. Set `Endpoint`,
`ServerName`, `CA`, `Certificate`, `Key`, `WorkerID`, and `SubjectID` in
`Governed`. The AR controller uses the worker mTLS identity to claim, renew,
start, and report the Run. Keep the key and operator kubeconfig outside the
guest. Provision the Session before admitting a time-limited Run and pass its
ID as `run_reference` on Execution creation or `--run-reference` on the demo
command. Continuation uses a fresh Run for the same approved version.

Configure `ToolCredentialDirectory` for the
[trusted tool credential handoff](../../docs/operations/agentd-hosting.md#tool-credential-handoff).
The admitted guest image includes the pinned `thinkpixeltg-mcp` stdio bridge.
Pin the TLS `MCPEndpoint` in the listener's `Execution` configuration, include
its public CA alongside the LLMGW CA in `ModelCAFile`, and qualify both routes.
AR sends the short-lived model and MCP credentials in the authenticated START
frame. TG validates current Run authority before each governed tool operation.
`ToolCalls` pins the call ceiling actually enforced by the TG endpoint and
`MaxRunSeconds` bounds the admitted Run duration.

See [runtime settings](../../docs/configuration.md#runtime-settings) for
controller and TG bridge timeout configuration.

LLMGW scopes the model key by model, expiration, and rate. Cumulative LLM token
ceilings require gateway enforcement before AR can accept those grants.
