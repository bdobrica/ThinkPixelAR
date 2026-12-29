# Normalized harness candidate events v1

Status: Normative application-port mapping contract; HNS-004.

`HarnessEvent.SchemaVersion` and `Content.Schema` are
`thinkpixel.harness-event/v1`. These are untrusted adapter candidates, distinct
from persisted `thinkpixel.runtime-event/v1` envelopes. The existing public Runtime
Event registry is unchanged. Go names, payload shapes and declaration checks live
in `internal/ports/harness/events.go`; [ADR-0046](../adr/0046-harness-candidate-events.md)
records the implemented boundary.

## Closed registry and mapping

All events require `structured-events` and the additional capability below, if
any. Every candidate in this initial lane is `Confidential`. Only trusted AR
policy may subsequently choose publication/classification; an adapter cannot
lower classification. The outer stream/fence/operation/identity fields retain the
[HarnessAdapter contract](harness-adapter.md).

| Candidate types | Payload family | Additional capability | Possible Runtime Event projection after validation |
| --- | --- | --- | --- |
| `harness.started`, `harness.ready`, `harness.exit-observed` | observation | — | None directly; process observations only. |
| `execution.started`, `execution.progress`, `execution.completion-observed`, `execution.failure-observed` | observation | — | None directly; AR decides lifecycle under current authority/fence. |
| `message.delta` | message-delta | — | `assistant.message.delta` |
| `message.completed` | message-completed | — | `assistant.message.completed` |
| `process.started`, `process.output`, `process.completed` | process | `structured-process-events` | None directly; protected output references remain observations. |
| `tool.requested` | tool | `structured-tool-events` | `tool.requested`, never authorization to invoke. |
| `tool.started`, `tool.completed`, `tool.failed` | tool | `structured-tool-events` | `tool.status_changed`, with observed phase derived from the candidate type. |
| `approval.requested`, `approval.resolved` | approval | `local-approval-events` | `permission.requested`, `permission.resolved`; harness-local permission only. |
| `checkpoint.prepare.started`, `checkpoint.prepare.completed` | checkpoint | `checkpoint-prepare` | None directly; never `checkpoint.committed`. |
| `usage.observed` | usage | `usage-observation` | None directly; not authoritative accounting. |

`EventRuleFor` returns this table. An empty RuntimeType means no direct projection.
A nonempty value is a mapping declaration, not an event publisher or state change.
Even `execution.started`, whose name exists in both registries, cannot be copied
into the public stream as an authoritative lifecycle event. `execution.completed`,
`execution.failed`, `checkpoint.committed` and `artifact.published` are not valid
candidate names. Unknown names and schemas fail closed; vendor extensions require
an explicit reviewed mapping before use in this lane.

## Payload families

Payloads are closed JSON objects matching the exported Go shapes. Omitted optional
fields have no implicit authority or default success. UUID fields are AR-assigned
UUIDv7 identities; vendor identifiers remain adapter mapping data. A payload is
either bounded inline JSON or a protected reference in the Content envelope, never
both. Inline data is capped by the negotiated event limit and 64 KiB; reference
strings by 2048 bytes and the trusted reference policy. Oversize data needs an
authorized artifact path or explicit failure, never silent truncation.

| Family | Fields and rules |
| --- | --- |
| observation | Optional `reason_code`, `result_reference`. Reasons are `completed`, `cancelled`, `interrupted`, `failed`, `crashed`, `unknown`; absent means no reason observation. Never include raw vendor errors. |
| message-delta | Required `message_id`, `text`. Text is explicitly user-visible assistant content that passed data policy. |
| message-completed | Required `message_id`, `first_sequence`, `last_sequence`; optional `content_reference`. The range identifies this message's observed deltas in the operation stream. Both zero require a complete protected content reference; otherwise first is positive and last is at least first. No invented deltas or content on gaps. |
| process | Required `process_id`; optional `output_reference` for output, `exit_code` for completion. Exit 0 never means Execution success. Commands/environment/raw stdout are not extra fields. |
| tool | Required `tool_call_id`; optional `content_reference` for protected arguments/results. Status is derived from event type; no credential, approval token or generic provider response field. |
| approval | Required `approval_id`; optional `content_reference`. Resolved events require `decision` equal to `allow` or `deny`; requested events omit it. This is never enterprise authorization. |
| checkpoint | Required `preparation_id`. Paths/manifests remain on the checkpoint preparation port; no durable status is inferred. |
| usage | Required nonnegative integer `input_tokens`, `output_tokens`. These are vendor observations, not AG budget settlement. |

The Go structs are definitions, not decoders or security filters. The concrete
adapter/ingestor must reject unknown/duplicate keys, invalid UTF-8, disallowed
controls, malformed field combinations, invalid IDs and excessive size/depth before
use, and enforce data policy at publication. `CheckEventDeclaration` checks only
registered type, matching schema, Confidential classification and negotiated
capabilities. It does not validate payloads or establish current authority.

## Adapter mapping procedure

1. Bound and decode the vendor frame using its pinned protocol. Select explicit
   registered fields into typed payloads; never serialize a vendor object wholesale.
2. Drop hidden reasoning, scratchpad and private deliberation fields before event
   allocation. A reasoning-labelled field is not user-visible merely because it
   arrived in a stream. No reasoning type or catch-all extension payload exists.
3. Apply the configured redaction/classification policy to user-visible content
   and referenced artifacts. Credentials and raw vendor diagnostics cannot be
   copied to payloads/logs. Without an appropriate policy, suppress content or fail.
4. Bind each event to the current immutable handle/fence and Execute operation.
   Allocate stable event/stream identities and consecutive per-operation sequence;
   replay retains identity/content. Conflicting duplicates, gaps, regressions and
   exhaustion fail the stream. Do not use vendor order/IDs as Session sequencing.
5. Return candidates with bounded backpressure. AR rechecks the current binding,
   authority, operation and replay state before deciding lifecycle or projecting
   user-visible events. AR allocates durable Session sequence/identity and commits
   state/event/outbox atomically. Candidates never bypass those checks.

## Pinned Codex mapping

CDX-007 implements `codex.Client.Events` as a pull-based `HarnessEventStream`
after `StartTurn` acceptance. It binds trusted handle/fence and operation metadata;
it does not establish current authority. The initial mappings are:

| Pinned notification/item | Candidate |
| --- | --- |
| `turn/started` | `execution.started` observation |
| `turn/completed` | `execution.completion-observed` with `completed` or `interrupted`; `execution.failure-observed` with `failed` |
| `thread/tokenUsage/updated` | Capture latest thread total; emit one `usage.observed` before the terminal candidate if reported |
| `item/agentMessage/delta` | `message.delta`, only through trusted content policy |
| Completed `agentMessage` | `message.completed`, only when all observed deltas passed policy and the final text matches their hash |
| Started/completed `commandExecution` | `process.started` / `process.completed`; selected exit code only |
| `item/commandExecution/outputDelta` | `process.output` with a policy-created protected reference; otherwise suppressed |
| Started/completed `mcpToolCall`, `fileChange`, `webSearch` | `tool.started` / `tool.completed` / `tool.failed` observations; no arguments, results, commands or paths |

Reasoning (including summaries), plans, user input, hook prompts and compaction
content are discarded before candidate allocation. Bounded status/rate-limit hints
and MCP progress text are discarded. Unknown methods/items and all server requests
fail closed; this mapper never grants a tool permission. Correlated `error`
notifications are discarded while awaiting `turn/completed`; neither an error
notification nor EOF substitutes for a terminal observation.

Each subscription permits at most 1024 mapped item identities. Inline payloads
obey the negotiated limit (at most 64 KiB), vendor JSONL frames are at most 64 KiB,
and parsing is bounded to 16 nesting levels and 4096 members. Pulling applies a
negotiated rate limit to **all** frames, including discarded ones; there is no
background read-ahead queue beyond the bounded pipe reader. A caller deadline
bounds `Next`. Calls without a deadline use a 30-second fallback. Agentd uses the
earlier of the authenticated EXECUTE deadline and the control stream deadline,
including during quiet model or tool work. Failure invalidates the protocol
connection, and the supervisor must stop or reconcile the child.

Message completion checks a rolling hash without retaining the original text.
Suppressed fragments suppress that message's completion rather than inventing a
complete message. Exact repeated item lifecycle payloads are deduplicated;
conflicting repeats, unknown-item deltas, type changes, unfinished mapped items
at a successful turn end, truncated streams and sequence exhaustion fail. Failed
or interrupted turns may end with unfinished items; no item completions are invented. Deltas have no vendor
event identifier: identical text fragments remain distinct ordered fragments.
Only one subscription is allowed; no disconnect/replay recovery is claimed.

Without a trusted `EventPolicy`, assistant content and process output are
suppressed. A configured policy must cover credentials split across fragments,
classification and protected artifact access, and must honor context/bounds.
Policy errors are replaced by closed error codes. Vendor timestamps and item IDs
are not copied into candidate identity or ordering. Candidate times use local
observation time.

[Executable evidence](../evidence/cdx-007-streamed-events.md) includes real pinned
App Server message streaming with a local Responses fixture. Authenticated event
delivery/publication, durable Session sequencing, SSE and current-authority checks
at ingestion remain application composition/Phase 6 work; this does not qualify
a deployed Codex/Kata stream or the full HarnessAdapter.

### Completion and usage (CDX-008)

The terminal candidate is returned before EOF, once per subscription. Interrupted
means a vendor interruption observation, not an AG cancellation acknowledgment.
None of the terminal or usage types projects directly to an authoritative Runtime
Event. Missing terminal notification remains an integrity failure.

Usage is the latest reported **thread-cumulative** `total.inputTokens` and
`total.outputTokens`, not a sum of snapshots or the `last` model call. Counts are
nonnegative pinned int64 values; regression of selected totals fails integrity.
Repeated snapshots are coalesced. Missing usage emits no candidate (unknown, not
zero). Usage requires negotiated `usage-observation`. This single-turn client
currently creates a fresh thread; future resume/multi-turn support must retain
these snapshot semantics and must not add snapshots across turns. No costs,
reservation release, AG accounting or LLMGW settlement are derived from them.

An `EventPolicy` may also implement `ResultReferencePolicy` to finalize a protected
artifact from content it has already approved. It receives only the AR operation
ID and closed terminal reason, never raw vendor turn/items/errors or paths. Empty
or absent policy omits the reference. Trusted composition owns storage, access and
classification; the mapper validates reference bounds and fails closed on policy
errors. No artifact persistence is claimed by the adapter alone.

The stream retains one usage snapshot and at most one pending terminal payload;
it does not retain a transcript. Raw errors and terminal item copies are discarded.
[Completion evidence](../evidence/cdx-008-completion.md) covers real pinned success
and failure with local fixtures. Delivery and durable publication retain the
application-composition limitations above.

### Cooperative Codex interruption

`Client.InterruptTurn` targets the sole accepted private thread/turn pair. Trusted
composition must validate authority and process identity before calling it.
It sends one pinned `turn/interrupt` request and accepts only its empty result;
retries return the stored outcome without resending. A concurrent call fails
with conflict. Context cancellation or the ten-second ceiling closes the pipes
and returns an unknown outcome; the supervisor owns process termination.

The event reader recognizes the interrupt response without publishing it. If no
reader owns the protocol, interruption reads the response and retains intervening
notifications for later normalization, bounded to 32 frames and 64 KiB in total.
Overflow, malformed responses, EOF or vendor rejection fail closed. Raw vendor
errors are never returned. This bounded handoff does not add background reading;
`Next` can return conflict while the interrupt reader owns the protocol gate.
A subscriber may retry that conflict within its deadline.

Acknowledgement does not synthesize completion. A separate `turn/completed`
notification may arrive before or after acknowledgement, or report normal
completion if the turn won the race. Candidates remain observations and cannot
cancel an AR Execution or settle AG accounting. The authenticated process-control
INTERRUPT command additionally stops/reaps the child under its existing contract;
it does not wait for candidate publication.
