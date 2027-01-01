# ThinkPixelAGAuthority integration contract

Status: Normative Phase 0 integration contract.

Reviewed ThinkPixelAG source revision: `b1678683058845b63e9188b5b60a5b01b1fcadf2`.

This review revision records the contract inspected for ARC-010. It is not the eventual release compatibility pin; `docs/supported-versions.md` will identify tested release artifacts.

## Governed demo coverage

The [AR demo](../../cmd/thinkpixelar/README.md#governed-demo) uses AG's trusted
worker HTTP API to claim an already admitted Run over mTLS, renew its lease,
start it, and report completion or failure. It binds the claimed version,
image, deadline, and supported resource envelope to the AR Execution. The
operator selects the admitted Run and provides the demo tenant and subject.

The implementation is scoped to the demo. Full integration still needs the
authoritative tenant and subject projection, durable reconciliation after
restart, timeout reporting, and budget enforcement beyond the model-only gateway profile below. The review below records the broader release contract and the
historical gaps found at the cited revision.

## Current ThinkPixelAG behavior

ThinkPixelAG (AG) owns governed Run admission and lifecycle. Its current public OpenAPI supports Run creation, query, signals, cancellation, and ordered events. Its application/domain worker boundary supports tenant-scoped claim, bounded heartbeat, and fenced `START`, `COMPLETE`, `FAIL`, and `TIMEOUT` operations.

A worker claim returns:

```text
RunLease {
  run_id
  tenant_id
  lease_id
  worker_id
  fencing_token
  expires_at
}
```

Claims select `ADMITTED` or recoverable `RUNNING` Runs whose prior lease is absent or expired. Every claim creates a new opaque lease ID and increments a signed 64-bit fencing token. Heartbeat requires the exact unexpired lease and strictly extends expiry. Worker mutations lock the Run and compare tenant, Run, lease ID, fencing token, and unexpired lease in the same transaction as lifecycle/event/outbox mutation. Terminal operations clear the lease. Equality with expiry is expired.

Current AG worker operations map to lifecycle transitions:

| Operation | Allowed source | Target | AR use |
| --- | --- | --- | --- |
| Claim | `ADMITTED` or eligible `RUNNING` | unchanged; new lease/fence | Bind an AG Run to an AR worker/Execution recovery owner. |
| Heartbeat | nonterminal Run with active exact lease | unchanged; later expiry | Keep AG authority active for the current AR Execution worker. |
| `START` | `ADMITTED` | `RUNNING` | Report that the current fenced AR Attempt has reached execution readiness. |
| `COMPLETE` | `RUNNING` | `COMPLETED` | Report the single successful AR Execution terminal winner. |
| `FAIL` | `RUNNING` | `FAILED` | Report the single failed/unsafe AR Execution terminal winner. |
| `TIMEOUT` | `ADMITTED` or `RUNNING` where domain permits | `TIMED_OUT` | Report authoritative deadline terminalization. |

AG cancellation is a separately authorized public operation. It serializes against worker terminal mutations, invalidates the lease/fence when it wins, and preserves any terminal outcome that committed first. Budget states and resource settlement remain AG-owned; AR observes and enforces their non-permissive consequences.

## ThinkPixelAGAuthority mapping

`ThinkPixelAGAuthority` implements AR's [RunAuthority contract](run-authority.md) without translating AG types into AR domain types outside the adapter.

```mermaid
sequenceDiagram
    participant AR as ThinkPixelAR
    participant A as ThinkPixelAGAuthority adapter
    participant AG as ThinkPixelAG

    AR->>A: Admit(external_run_id, Session/version/profile requirements)
    A->>AG: read/claim exact governed Run
    AG-->>A: Run projection + lease ID + fence + expiry
    A-->>AR: immutable ExecutionGrant
    AR->>A: Validate / Heartbeat(current Attempt fence)
    A->>AG: heartbeat exact lease/fence
    AG-->>A: renewed bounded lease or stale/revoked outcome
    AR->>A: Complete / Fail / Cancel
    A->>AG: fenced terminal operation or authorized cancel
    AG-->>A: established authoritative Run outcome
```

### `Admit`

Integrated AR does not silently create a new AG Run. The normal contract accepts an `external_run_id` already admitted by AG and claims that exact Run for AR's authenticated workload identity. AR verifies:

- authenticated tenant matches the AG Run tenant;
- Run state is `ADMITTED`, or `RUNNING` only for an explicitly recoverable reclaim;
- AG resolved agent/version digest equals the Session's immutable binding;
- deadline is present/acceptable and not elapsed;
- policy-narrowed constraints/envelope can be mapped without widening into an AR Runtime Profile resolution;
- no AR Execution is already bound to the Run, except idempotent replay/recovery of the same binding;
- returned worker identity represents this AR deployment/cell and the lease/fence is current.

The resulting `ExecutionGrant` persists AG Run ID, AG version-resolution evidence, envelope/version, deadline, lease ID, worker ID, fencing token, expiry, and safe policy/evidence references. Objective/input content is not copied into the grant.

If a future caller-facing AR endpoint creates AG Runs on behalf of a caller, it uses the explicit OBO contract in ARC-011 and AG's normal idempotent admission API. That is a separate step before worker claim and never uses AR workload identity as if it were the human caller.

### `Validate`

Validation fetches/reconciles the authoritative Run projection and, for forward worker activity, proves the stored lease ID/fence is unexpired and still current. Only an AG state allowing work plus a valid worker lease maps to `ACTIVE`. Terminal, cancelled, timed-out, budget-stopped, revoked, stale-fence, unknown, and policy-hidden states fail closed. AR never converts an AG state into a more permissive AR status.

### `Heartbeat`

Heartbeat sends the exact AG lease ID/fencing token under AR's authenticated worker identity. A successful response may update only mutable lease expiry evidence; it cannot change immutable grant ceilings or Execution deadline. Stale lease, changed fence, revocation, terminal state, or unavailable authoritative revocation state blocks further work and triggers AR interruption/reconciliation.

### `Complete`, `Fail`, and timeout

AR first durably commits its terminal winner and outbox identity, then reports the corresponding AG worker operation with exact lease/fence. The integration uses a caller-supplied stable event/idempotency identity so transport ambiguity is safely replayable. AG's returned established terminal state is reconciled:

- matching terminal result completes the outbox operation;
- an AG cancellation/timeout/budget terminal state that won first is retained as authoritative governance outcome and mapped to AR evidence without rewriting already observed external effects;
- stale fence means this AR worker cannot report and must reconcile rather than claim success;
- a conflicting terminal state is a diagnosable authority conflict, never overwritten.

`RunAuthority.Fail` uses AG `FAIL`. AR timeout enforcement uses AG `TIMEOUT`; it is not represented as generic failure. Budget exhaustion is initiated by AG governor/trusted accounting and is never minted by AR.

### `Cancel`

Caller cancellation uses AG's separately authorized cancel API under caller/OBO authority. Worker-side AR safety interruption may stop/fence its Attempt immediately, but AR workload identity cannot impersonate the caller. If AG supports a dedicated system cancellation permission, it remains distinguishable in audit actor evidence.

## Lease and fence composition

AG and AR fences are both mandatory:

| Fence | Protects | Advances |
| --- | --- | --- |
| AG `fencing_token` + `lease_id` | The current AG Run worker claim | Every AG claim/reclaim |
| AR Session execution generation | One Session operation from all prior Executions | Every newly admitted AR Execution |
| AR Attempt ID + ordinal + SandboxBinding | Current physical materialization | Every replacement Attempt |

AG lease renewal does not revive an old AR Attempt. AR Attempt replacement does not obtain a new AG fence unless AG claim expired/recovery rules require reclaim. If AG reclaim advances the fence, AR atomically persists the new lease/fence before any replacement Attempt can perform forward work. A stale value at either layer rejects mutation.

## State reconciliation rules

| AG observation | Required AR behavior |
| --- | --- |
| `ADMITTED`, current claim obtained | Materialize Execution; report `START` only after current Attempt readiness. |
| `RUNNING`, same unexpired lease/fence | Continue current fenced Execution. |
| `RUNNING`, lease expired | Stop forward work; reclaim only through AG; bind new fence before recovery. |
| `RUNNING`, different lease/fence | This AR claim is stale; fence Attempts and reconcile without terminal mutation. |
| `BUDGET_EXHAUSTED` / `PAUSED_FOR_BUDGET` | Interrupt/pause local forward work; do not allocate or assume extension. |
| `CANCELLED` | Fence/interrupt Attempt and terminalize/reconcile as cancelled. |
| `TIMED_OUT` | Fence/interrupt Attempt and terminalize/reconcile as timed out. |
| `COMPLETED`, `FAILED`, or `FAILED_BUDGET` | No forward work; reconcile exact terminal evidence. |
| hidden/not found under valid worker scope | Fail closed and raise enumeration-safe authority mismatch; do not recreate. |
| AG unavailable or revocation freshness unknown | No new claim/start/resume/replacement or authority expansion; interrupt or hold existing work according to bounded fail-closed policy before lease expiry. |

## Current compatibility gaps and required AG changes

At reviewed revision `b167868…`, the worker lease API is an internal Go application/repository port. It is not present in AG's canonical OpenAPI, so an independently deployed AR cannot securely call claim, heartbeat, start, complete, fail, or timeout. The following cross-project changes are required before integrated implementation:

### AG-API-001 — Trusted worker HTTP/gRPC contract (required, blocking)

Expose authenticated, versioned operations for:

- claim a specific Run by `run_id` (and optionally queue claim separately);
- heartbeat exact `run_id`, `lease_id`, and `fencing_token`;
- start, complete, fail, and timeout with exact lease/fence;
- fetch authoritative worker-visible Run/lease/envelope/version state for restart reconciliation.

The API must retain existing database semantics and enumeration safety. Queue-only `Claim(tenant, worker)` is insufficient because AR admits an Execution for a caller-specified AG Run and must not accidentally claim unrelated tenant work.

### AG-API-002 — Stable mutation identity (required, blocking)

Allow AR to supply a 16–128 character idempotency key or UUID event ID for every heartbeat bucket and worker lifecycle mutation. The current application generates the event ID inside `Operate`, which cannot deduplicate a client retry after an ambiguous network response. AG must persist/replay the original response for the scoped request digest or accept a client event identity with conflict detection.

### AG-API-003 — Complete grant projection (required, blocking)

Return enough immutable evidence to construct an AR ExecutionGrant: version-resolution snapshot/digest, image digest or resolvable immutable manifest reference, full policy-narrowed constraint/resource envelope and version, deadline, policy decision/evidence references, Run state/version, lease/fence, and worker identity. The current public `Run` projection is intentionally summarized and the internal `RunLease` lacks version/envelope evidence.

### AG-API-004 — Workload authentication and authorization (required, blocking)

Define a dedicated trusted-workload audience and scopes such as `runs.worker.claim`, `runs.worker.heartbeat`, `runs.worker.start`, and `runs.worker.terminal`. Derive tenant and worker principal from verified credentials; reject body/header-only identity. Bind claims to permitted AR deployment/cell and audit the workload actor. ARC-011 defines caller/OBO separately.

### AG-API-005 — Cancellation and signal observation (required)

Provide a bounded authoritative worker projection or resumable event contract that exposes cancel, timeout, budget pause/exhaustion, revocation, and relevant signals without requiring caller `runs.read` authority. Retention loss must force refetch of the worker projection. Define maximum propagation/heartbeat expectations.

### AG-API-006 — Recovery claim semantics (required)

Specify exact targeted reclaim of `RUNNING` after lease expiry, including whether the same AR Execution may reclaim, how worker identity/cell changes are authorized, and how a new fence is returned. Claiming `ADMITTED` and reclaiming `RUNNING` should be distinguishable in evidence.

### AG-API-007 — Terminal result metadata (required)

Accept bounded AR correlation/evidence references and a stable failure class without accepting prompts, model output, arbitrary errors, or usage as authoritative. Define terminal conflict response containing the established AG state. Trusted resource usage remains on AG's separate metering path.

### AG-API-008 — Capability/version negotiation (required)

Publish API/schema version and capabilities for targeted claim, idempotent mutation, event resume, budget pause, and supported envelope dimensions. AR must fail fast when required capabilities are absent rather than infer behavior from server version strings.

No ThinkPixelAG source is modified by ARC-010. These changes are cross-project requirements to be implemented and compatibility-tested in their owning repository before `ThinkPixelAGAuthority` can pass conformance.

## Non-requirements

- AG need not know AR Session, Attempt, Sandbox, Kubernetes, Kata, or harness types.
- AR does not become the authoritative resource allocator, revocation service, version approver, or usage meter.
- AG worker APIs do not expose objective/input content or downstream credentials.
- AR does not import AG internal Go packages; it uses a generated client from the versioned external contract.

## Verification requirements

- Contract tests against the exact AG API artifact and capability document.
- Targeted claim tests proving AR cannot claim another Run or tenant.
- Lease-expiry/reclaim tests with delayed old-worker heartbeats and all terminal mutations.
- Network-response-loss replay tests proving one AG event/outcome.
- Cancel/complete/fail/timeout/budget race tests with one terminal winner.
- AG restart/revocation-unavailability/event-retention tests that fail closed.
- Version/envelope mapping tests proving AR never widens AG constraints.
- Cross-layer tests combining stale/current AG fence with stale/current AR generation/Attempt fence.

## Reviewed sources

- `../ThinkPixelAG/api/openapi/thinkpixelag.yaml`
- `../ThinkPixelAG/docs/api/run-lifecycle.md`
- `../ThinkPixelAG/docs/contracts/domain-model.md`
- `../ThinkPixelAG/internal/application/run_worker.go`
- `../ThinkPixelAG/internal/domain/run_worker.go`
- `../ThinkPixelAG/internal/ports/run_worker.go`


## Model-only governed evaluation

A governed worker configured with zero tool calls accepts a grant with exact
`max_tool_calls: 0` and `max_budget_usd_microunits` only when their resource
entries carry the same values. AR requests no tool credential for this grant.
The execution host pins an LLMGW `BudgetRoute` in its trusted configuration and
converts the AG USD micro-unit ceiling to gateway nano-USD. It supplies a
budgeted, tool-disabled key to the harness only after the gateway acknowledges
the exact profile. A missing or mismatched acknowledgement stops materialization
before handing any model credential to the guest.

On completion, the host disables the key and obtains its measured cost from the
gateway. An unmeasured reservation prevents a confirmed cost receipt. A fenced
first-generation `execution.started` event carries the verified initializer
artifact digest and the zero tool ceiling for this lane. The terminal execution
event carries the optional `model_cost_nano_usd` measured by the gateway.

Adapters may query `GET /v1/executions/{execution_id}?include=compute_release`.
The authenticated response includes `compute_release_confirmed`. A true value
requires a terminal Execution and an exact confirmed release for every recorded
Sandbox binding. Workspaces remain independently owned by their Sessions.

For a zero-tool profile approved for two native Responses routes, configure
`Execution.BudgetRoute.Fallback` with the exact alternate provider ID, model
ID, and provider model alias. The operator binds this deployment to an approved
agent version declaring both models. AR requires LLMGW to acknowledge the
complete `1.2.0` lifetime budget before starting the harness.

After retiring the key, AR verifies the gateway's measured fallback count
alongside the total and the complete budget pin. The optional
`model_fallback` terminal event field uses receipt version `1.0.0` with
`from_route`, `to_route`, `reason`, and `count`. Its
`provider_unavailable` reason describes a disabled primary bypassed before
dispatch. A zero count confirms the fallback profile produced no measured
alternate dispatch. Missing usage or a missing count prevents a confirmed cost
or fallback receipt for that profile.

## Budgeted execution with one governed tool call

A governed worker configured with one tool call accepts an AG grant with
`max_tool_calls: 1` and an exact USD budget resource, using the same authenticated
Session and Execution APIs. Qualify an artifact-backed first-generation
Workspace with one approved regular file. It must remain a single-file
Workspace through the observation boundary.

Configure the pinned `Execution.BudgetRoute` with `tool_name` and, for a Responses
namespace tool, `tool_namespace`. Use the exact client function exposed by the
qualified ThinkPixelTG MCP bridge. LLMGW must echo the model and tool policy
before AR starts the harness. Configure `Execution.MCPEndpoint` to a qualified
per-Run gateway reachable from AR and the sandbox, with TLS trust in
`Execution.ModelCAFile` or the deployment trust store. The standard credential
provisioner must bind that exact Run to the gateway with
`access.bounded_tool_budget`. The bridge credential is the only tool capability
made available to the guest. The deployment's existing network policy must
restrict its egress to the configured endpoints.

Before acquiring compute, AR authenticates to TG's
`GET /mcp/tool-budget/v1` with the Run-bound MCP bearer and verifies the open,
one-slot receipt for the exact Run and deadline. TG enforces the reserved
logical invocation identity before calling its canonical tool service, which
still authorizes the operation with AG. On shutdown AR closes the slot with
`POST /mcp/tool-budget/v1` and reads the durable consumption count. An unconfirmed
receipt prevents confirmed completion. AR also retires the bounded model key
and collects its measured model cost.

The fenced `execution.started` event carries the verified initializer digest and
effective tool-call ceiling. Terminal events include `tool_calls` when TG
confirms usage. A successful observed turn also includes
`final_workspace_artifact_digest`, computed from the checked post-STOP Workspace
export. Only the digest enters the runtime event. This observation does not
publish a checkpoint or replace the Session's Workspace. Callers must still
verify compute release using the Execution status API.

### Observe one sandbox-local Workspace file

A dedicated, isolated zero-tool lane can set `ObserveWorkspace` in its
protected Workspace configuration. Use the approved first-generation,
single-file artifact initializer and disable durable checkpoint publication.
The lane must exclude serving-state mounts, credentials and network routes.
The immutable initializer supplies the one approved filename. The Run bound
to that Session still has a zero-tool grant and a model cost ceiling. Configure
the LLMGW BudgetRoute with one qualified, unnamespaced, client-executed local
function. Use a model profile that declares that function in the top-level
Responses `tools` array. The budgeted gateway advertises only that function,
and local sandbox permissions govern its execution. The required host-only
MCP URL stays outside the guest configuration. This lane has no TG egress
and receives no TG credential.

The STOP observation reuses the bounded Workspace export. AR checks the
fenced attempt, regular file, single-file layout and credential exclusions.
The file can differ from its initializer. After acknowledged STOP the
`execution.completed` payload reports `final_workspace_artifact_digest` and
`final_workspace_artifact_file` for the configured artifact. AR discards the
exported bytes and does not publish a checkpoint. Callers must still confirm
compute release. File inspection remains a scoped read through the lane's
Workspace storage operator.

### Recorded one-call playback

A governed execution-create request may set `replay_recording_digest` to the
exact SHA-256 reference of the selected recording. AR binds the reference to
the execution request and its persisted grant. This requires the bounded
one-call model route and an authenticated TG control endpoint. The recording
reference grants no additional authority.

AR passes the reference when creating the trusted TG Run binding, authenticates
`GET /mcp/tool-budget/v2` with the Run bearer, and requires the expected
recording, Run, and finite open slot before starting the sandbox. During
finalization `POST /mcp/tool-budget/v2` closes the slot and reports consumption
and playback status. AR includes `replay_recording_digest` in the terminal event
after confirming the receipt, model cost, and AG terminal report. A
`diverged` status, or `unconsumed` after the harness completes, produces
`execution.failed` with `reason_code` set to `REPLAY_DIVERGED`.

### Governed one-call tool and guardrail receipts

Set `Workspace.Governed.ToolDiagnostics` for a dedicated lane that already
uses `Workspace.Governed.ToolCalls=1`, a bounded model route, and an
isolated first-generation Workspace. Set `TGControlEndpoint` to TG's
trusted HTTPS origin and `TGControlTokenFile` to the mounted control bearer.
Use the normal system trust bundle for that origin, or point `SSL_CERT_FILE`
at the deployment's trusted CA bundle. Literal loopback HTTP is also
supported. Configure the matching mandatory `pre_tool_guardrail` profile
in TG.

AR requires a matching Run ID, expiration and 1.0.0 diagnostics support
at binding time and confirms consumption through the regular v1 slot
retirement. Before retiring the Run binding, AR reads its versioned tool
diagnostics over the authenticated TG control interface. The terminal AR
event carries the verified `tool_diagnostics` receipt alongside `tool_calls`,
which keeps the observation with the same Run and attempt. A receipt that
cannot be confirmed fails the execution with
`TOOL_DIAGNOSTICS_UNCONFIRMED` when the turn would otherwise complete.
The guest uses only the Run-scoped MCP bearer.
