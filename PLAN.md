# ThinkPixelAR Implementation Plan

## 1. Purpose

ThinkPixelAR is the Agent Runtime for ThinkPixel. Its job is to preserve a
Session and its work when compute disappears. An operator should be able to
review a small change, delete the sandbox and ask a follow-up in a fresh
sandbox without repeating the task or reusing the first Execution's authority.

**Next deliverable** — a terminal review with two real Codex turns through
ThinkPixelLLMGW on the existing Kata homelab. Start with the
[active tasks](TODO.md#current-demorc-track). [Section 14](#14-delivery-phases-and-exit-gates)
defines what to show and when to stop. The [MVP criteria](#13-mvp-definition)
and [release gates](#18-rc-and-release-promotion-quality-gates) are separate.

| Already exercised | Remaining work |
| --- | --- |
| [Codex 0.155.0 in Kata](docs/evidence/cdx-016-kata-codex.md) with a loopback model | Connect the running service to the harness and route a real streamed turn through LLMGW. |
| [Replacement resume](docs/evidence/ses-005-session-resume.md) restored one file and the exact Codex thread on fresh compute | Let the service authenticate the caller, dispatch the turn and prepare the checkpoint without test helpers or manual SQL. |
| [Fresh local authority](docs/evidence/e2e-003-fresh-authority.md) in the controller test | Deliver credentials over authenticated transport, enforce fresh gateway access and then connect AG and TG. |

> **Agents are untrusted. Authority lives outside the agent. Compute is disposable. State is durable. Runtime boundaries are replaceable.**

---

## 2. Product boundary

ThinkPixelAR owns runtime and execution state:

- durable agent Sessions;
- runtime Execution records and physical Attempts;
- workspace lifecycle and workspace generations;
- sandbox acquisition, release, suspend, resume, and recovery;
- harness adapter lifecycle;
- checkpoint and restore coordination;
- normalized runtime events;
- execution-to-authority bindings;
- runtime profile selection and materialization;
- runtime health, reconciliation, and recovery;
- adapter capability discovery;
- agent execution artifacts and references where not owned by another service.

ThinkPixelAR does **not** own:

- authoritative enterprise agent governance when ThinkPixelAG is configured;
- agent/version approval policy;
- authoritative model routing or provider credentials;
- enterprise tool authorization or downstream credentials;
- content guardrail policy;
- enterprise identity;
- arbitrary workflow orchestration;
- cognitive long-term memory;
- knowledge/RAG indexing;
- Kubernetes sandbox implementation details as public domain concepts.

When integrated with the complete ThinkPixel stack:

- **ThinkPixelAG** owns governed Runs, resource envelopes, revocation, agent/version approval, leases, fencing, and governance evidence;
- **ThinkPixelAR** materializes authorized work into isolated execution and preserves Session continuity;
- **ThinkPixelLLMGW** owns model-provider access, routing, credentials, accounting, and applicable model policy;
- **ThinkPixelTG** owns governed external tool execution and downstream credentials;
- **ThinkPixelGR** evaluates applicable content/risk policy through the appropriate gateway boundary;
- **Kubernetes Agent Sandbox** provides the default Kubernetes sandbox lifecycle primitive;
- **Kata Containers** is the initial preferred strong-isolation runtime for high-risk execution profiles.

Workspace ownership depends on the selected provider. With local storage, AR
owns the Workspace lifecycle and generations. With **ThinkPixelWS**, WS owns
them and AR coordinates authorized attachment and checkpointing.

ThinkPixelAR must also remain useful as an independent open-source component. Integrations therefore use explicit ports and adapters rather than hard dependencies.

---

## 3. Product principles

### 3.1 Stateful agents, disposable compute

A logical Session is durable.

The following are not durable identity:

- Kubernetes Pods;
- Kata VMs;
- harness processes;
- `thinkpixel-agentd` processes;
- Kubernetes nodes;
- AR API replicas.

Destroying any of them must not inherently destroy the Session.

### 3.2 Session is not Run

ThinkPixelAR standardizes the distinction:

- **Session** — long-lived user/agent continuity;
- **Run** — bounded governed operation, owned by ThinkPixelAG when integrated;
- **Execution** — AR's materialization of one bounded authorized operation;
- **Attempt** — one physical attempt to execute an Execution;
- **Sandbox** — replaceable isolation environment;
- **Process** — replaceable harness implementation process.

The desired relationship in integrated mode is:

```mermaid
flowchart TB
    SESSION[Session S] --> R1[AG Run R1]
    R1 --> E1[AR Execution E1]
    E1 --> A1[Attempt A1]
    SESSION --> R2[AG Run R2]
    R2 --> E2[AR Execution E2]
    E2 --> A2[Attempt A2]
    E2 --> A3[Attempt A3 — recovery retry]
```

A new user operation after a completed Run normally creates a new governed Run while preserving Session and workspace continuity.

### 3.3 Persistent state does not imply persistent authority

A Session may last days or months.

Authority may not.

Every bounded Execution receives fresh, short-lived authority.

Completed, revoked, or expired authority must not be reusable by a resumed Session.

The initial implementation should prefer restarting the harness process between completed Executions while restoring durable vendor/session state. This limits stale credential retention and creates a clean point for binding new execution authority.

### 3.4 The sandbox is not trusted

The threat model assumes that:

- the vendor harness may be malicious or compromised;
- repository content may be malicious;
- downloaded dependencies may be malicious;
- generated code may be malicious;
- local shell commands may be malicious;
- `thinkpixel-agentd` may become compromised because it shares the sandbox trust zone.

Security-sensitive authorization may not depend on truthful behavior from software inside the sandbox.

Infrastructure-controlled state, gateway decisions, authoritative resource measurements, and external side-effect records remain outside that trust boundary.

### 3.5 Existing agents should require minimal modification

ThinkPixelAR is not an agent framework.

It should be capable of running existing harnesses such as:

- Codex;
- Claude Code;
- GitHub Copilot CLI;
- ACP-compatible agents;
- custom binaries;
- framework-based agents.

Structured/native protocols are preferred.

PTY/terminal automation is a compatibility mechanism, not the preferred integration contract.

### 3.6 Independent modules remain independently useful

ThinkPixelAR must not require the full ThinkPixel stack merely to run an agent.

Two deployment modes are supported conceptually:

**Standalone mode**

ThinkPixelAR uses a bounded local execution-authority adapter. Runtime limits and allowed runtime profiles come from operator configuration. This mode provides execution/runtime isolation but does not claim equivalence with ThinkPixelAG governance.

**ThinkPixel-integrated mode**

ThinkPixelAG is authoritative for governed Runs, agent versions, resource envelopes, revocation, leases, and fencing. ThinkPixelAR behaves as an execution worker/control plane under that authority.

Keep provider-specific transport and policy behind the authority port. The domain enforces the immutable binding.

---

## 4. Architecture decisions

Use the [accepted ADRs](docs/adr/README.md) and [published contracts](docs/contracts/README.md) for implementation. Examples below illustrate the design. Decisions without an accepted ADR remain provisional.

### 4.1 Deployment shape

The core deployment assigns responsibilities to three binaries. Phase 6 tracks which paths still need to be connected.

- `thinkpixelar` — API, Session service, execution reconciler, persistence coordination;
- `thinkpixel-agentd` — sandbox-local harness supervisor and protocol bridge;
- `migrate` — explicit PostgreSQL migration command.

The standalone restore path also uses the operator command
[`thinkpixel-session-resume`](cmd/thinkpixel-session-resume/README.md) and a
guest `thinkpixel-resume-probe`. The probe verifies restoration without starting
a turn. `thinkpixel-agentd` supervises the harness inside the untrusted sandbox.
Authorization stays outside it.

The first release uses a single Kubernetes cluster.

Multi-cluster Execution Cells are deliberately deferred but internal interfaces must not prevent them.

### 4.2 No custom Kubernetes operator in the initial implementation

ThinkPixelAR will not implement its own generic Sandbox CRD/operator.

The default and initially supported sandbox backend is **Kubernetes Agent Sandbox**.

ThinkPixelAR interacts with it through an internal `SandboxProvider` port.

Conceptually:

```mermaid
flowchart TB
    AR[ThinkPixelAR] --> PROVIDER[SandboxProvider]
    PROVIDER --> KASP[KubernetesAgentSandboxProvider]
    KASP --> KAS[Kubernetes Agent Sandbox]
    KAS --> RUNTIME[RuntimeClass]
    RUNTIME --> KATA[Kata]
```

ThinkPixelAR's public API and domain objects must not expose Kubernetes Agent Sandbox CRD types.

### 4.3 SandboxProvider

The runtime defines a small provider abstraction similar to:

    type SandboxProvider interface {
        Acquire(ctx context.Context, req AcquireRequest) (SandboxHandle, error)
        Get(ctx context.Context, id SandboxID) (SandboxStatus, error)
        Suspend(ctx context.Context, id SandboxID) error
        Resume(ctx context.Context, id SandboxID) error
        Release(ctx context.Context, id SandboxID) error
    }

The release candidate has one production implementation:

    KubernetesAgentSandboxProvider

A lightweight fake/in-memory provider is permitted for unit tests.

A second production backend is explicitly not required to prove the abstraction.

### 4.4 Kubernetes Agent Sandbox usage

The implemented API dependency and version-selection decision are in
[ADR-0006](docs/adr/0006-agent-sandbox-v1-api-pin.md). Implemented lifecycle, template and scoped live qualification evidence is in
[Phase 3 evidence](docs/phase-3-evidence.md); claims/warm pools are deferred by ADR-0010.

### 4.5 Runtime Profiles

Implemented configuration loading and atomic publication are recorded in
[ADR-0007](docs/adr/0007-runtime-profile-loading.md). Provider mapping and effective-verification guards are implemented in Phase 3.
Per-Execution authority intersection and service composition remain Phase 6 work.

### 4.6 Kata isolation

The installed ARM64 homelab substrate and its operator-owned runtime configuration
are recorded in [ADR-0008](docs/adr/0008-kata-homelab-substrate.md) and the
[Kata runbook](docs/operations/kata.md). Operator runtime-reference mapping is in
[ADR-0012](docs/adr/0012-operator-kata-runtime-mapping.md). Scoped substrate qualification is recorded in [Phase 3 evidence](docs/phase-3-evidence.md).
Complete secure admission requires Phase 6 composition; production amd64 and
encrypted storage qualification follow ADR-0014.

### 4.7 Runtime authority port

The [RunAuthority contract](docs/contracts/run-authority.md) defines admission,
validation, heartbeat, completion, failure and cancellation for one Execution.
Keep AG transport types behind the adapter.

- `LocalAuthority` applies explicit operator limits. Label local work throughout the API, events and operator output.
- `ThinkPixelAGAuthority` must claim the exact Run admitted by AG. A public Run ID alone cannot start execution. The [AG integration contract](docs/contracts/thinkpixelag-authority-integration.md) identifies the worker API gaps and required proof of grant, lease and fence. If that proof is missing, stop governed work. Never substitute local authority.

### 4.8 Session version binding

[ADR-0001](docs/adr/0001-immutable-session-runtime-binding.md) binds the approved
runtime specification and authority mode atomically at Session creation, before
any source materialization or compute acquisition. Keep the binding unchanged
throughout the Session.

Every Execution requires fresh admission against that binding. Reject a changed,
revoked or unverified runtime before starting work. A governed demonstration uses
a new AG-bound Session. It cannot upgrade a local Session in place. Automatic
version migration is outside the first release candidate.

### 4.9 Agent Library and OCI

Do not invent a proprietary image format.

Agent runtime packages use OCI images/artifacts and immutable digests.

In integrated mode:

- ThinkPixelAG remains authoritative for agent/version registration and approval;
- AR consumes the approved resolved image/runtime metadata.

In standalone mode:

- AR may load operator-approved local manifests referencing immutable OCI digests;
- mutable image tags are rejected for governed/production profiles;
- optional signature/SBOM verification is performed through a supply-chain verification port.

An agent runtime specification minimally includes:

- immutable image reference/digest;
- harness adapter kind;
- adapter compatibility version;
- entrypoint or app-server command;
- durable vendor-state paths;
- workspace mount;
- required Runtime Profile;
- optional network-profile requirements;
- architecture/platform requirements.

The registry storing OCI blobs is external infrastructure.

### 4.10 HarnessAdapter

Harness behavior is isolated behind an adapter interface.

Conceptually:

    type HarnessAdapter interface {
        Capabilities(ctx context.Context) (Capabilities, error)
        Start(ctx context.Context, sandbox SandboxHandle, spec StartSpec) (HarnessSession, error)
        Resume(ctx context.Context, sandbox SandboxHandle, state ResumeState) (HarnessSession, error)
        Execute(ctx context.Context, session HarnessSession, input Input) (<-chan HarnessEvent, error)
        Signal(ctx context.Context, session HarnessSession, signal Signal) error
        Interrupt(ctx context.Context, session HarnessSession) error
        Checkpoint(ctx context.Context, session HarnessSession) (HarnessCheckpoint, error)
        Close(ctx context.Context, session HarnessSession) error
    }

Adapters advertise capabilities instead of AR assuming every harness supports:

- resume;
- fork;
- structured tool events;
- cancellation;
- native checkpointing;
- session persistence;
- streaming;
- approvals.

Adapter quality tiers are:

1. native structured protocol;
2. structured machine-readable CLI protocol;
3. PTY compatibility adapter.

### 4.11 Initial Codex adapter

Codex is the first reference adapter.

The initial implementation uses Codex App Server rather than scraping terminal UI.

The mapping is approximately:

```mermaid
flowchart LR
    SESSION[AR Session] <--> THREAD[Codex Thread]
    EXECUTION[AR Execution] <--> TURN[Codex Turn]
    SIGNAL[AR Signal] <--> INPUT[Structured app-server input / interrupt]
    FORK[AR Fork] <--> THREAD_FORK[Thread / fork where semantics match]
```

Vendor identifiers are stored as adapter state, not exposed as canonical ThinkPixel identity.

A Codex-specific behavior must not leak into the generic domain unless demonstrated to be genuinely vendor-neutral.

Claude and Copilot adapters are post-MVP work and should be added only after the HarnessAdapter conformance suite is proven against Codex.

### 4.12 Sandbox-local agent supervisor

Implemented bootstrap/process startup decisions are in
[ADR-0023](docs/adr/0023-agentd-readonly-bootstrap.md). The durable responsibility
and trust boundary is the [agentd contract](docs/contracts/agentd.md).
ADRs 0030–0042 cover supervisor and transport decisions. Phase 4 records
controlled-process acceptance. Phase 6 tracks the remaining execution and recovery work.

### 4.13 Sandbox transport

The transport decision is [ADR-0002](docs/adr/0002-agentd-outbound-mtls-grpc-transport.md).
The implemented versioned schema and compatibility handshake are recorded in
[ADR-0022](docs/adr/0022-agentd-protocol-handshake.md). The authenticated adapter is recorded in
[ADR-0024](docs/adr/0024-agentd-authenticated-grpc-channel.md). Credential issuance
and renewal are recorded in [ADR-0025](docs/adr/0025-agentd-credential-issuance.md).
ADRs 0040–0042 cover durable admission, delivery and executable hosting.
Live admission depends on fresh, independently collected observations as
specified by the [hosting runbook](docs/operations/agentd-hosting.md).

### 4.14 Workspace model

A Session keeps a durable Workspace binding. An externally managed Workspace can outlive the Session.

The root filesystem of the agent image is disposable.

The preferred layout is:

```mermaid
flowchart TB
    LAYOUT[Runtime filesystem layout]
    LAYOUT --> IMAGE[Immutable agent image]
    LAYOUT --> ROOT[Ephemeral root filesystem]
    LAYOUT --> WORKSPACE["Durable /workspace"]
    LAYOUT --> STATE["Durable /state/&lt;vendor&gt;"]
    LAYOUT --> ARTIFACTS[External artifact storage where configured]
```

A Workspace has:

- stable ID;
- tenant/owner scope;
- Session association;
- monotonically increasing generation;
- storage-provider reference;
- creation/source metadata;
- integrity/provenance metadata;
- lifecycle state.

The first release candidate targets one writable Workspace per Session.

Multiple concurrent mutable Executions against the same Workspace are forbidden by default.

### 4.15 WorkspaceProvider

Storage implementation details use a port.

Conceptually:

    type WorkspaceProvider interface {
        Create(ctx context.Context, req CreateWorkspaceRequest) (WorkspaceHandle, error)
        Attach(ctx context.Context, workspace WorkspaceHandle, sandbox SandboxHandle) error
        Snapshot(ctx context.Context, workspace WorkspaceHandle) (WorkspaceSnapshot, error)
        Clone(ctx context.Context, snapshot WorkspaceSnapshot) (WorkspaceHandle, error)
        Delete(ctx context.Context, workspace WorkspaceHandle) error
    }

The first backend now implements Kubernetes CSI/PVC create/get/delete semantics
with a durable PostgreSQL operation journal (WSP-001). Empty Workspace
reconciliation (WSP-002) mounts both claims in a bounded initialization Pod,
handles delayed binding, and publishes generation 0 after verified completion
and compute cleanup. This does not grant an Execution writer or make the empty
generation a restorable snapshot. Trusted worker/admission composition remains
required. WSP-003 adds durable checkpoint preparation and fenced, atomic generation/
event/outbox publication with exact retries and conservative abort. Provider
snapshot creation remains WSP-004; trusted quiescence/durability verification and
worker wiring are required before executable checkpointing. Live CSI qualification
remains pending. CHK-001 adds schema-validated signed Checkpoint manifests and
atomic Checkpoint/Session-head/event/outbox publication from committed WSP-003
boundaries. Concrete object verification/retention pins, signer configuration and
worker composition remain required. CHK-002 adds strict restore integrity and
compatibility validation with authorized, locked PostgreSQL selection and streamed
vendor digest/size checks. SES-005 now composes these checks with a bounded
standalone file export and replacement resume executable; general storage/export
and HTTP wiring remain.

Exact storage class and snapshot implementation remain operator configuration.

Object storage may hold exported artifacts, metadata, and portable checkpoint payloads but is not required to replace the primary writable filesystem in the MVP.

### 4.16 Workspace source materialization

Source acquisition must not require permanent enterprise credentials inside the agent sandbox.

Use the [Workspace source contract](docs/contracts/workspace-sources.md) for
source identity, verification and publication. WSP-002 covers the empty
Workspace. A non-empty source needs its own materialization step.

Possible sources include

- Git repository snapshot/bundle;
- uploaded archive;
- empty workspace;
- object-store artifact;
- existing Workspace fork.

In the ThinkPixel-integrated GitHub flow, source materialization should preferably be performed through a governed ThinkPixelTG capability or another trusted source service.

The sandbox receives repository content, not a reusable GitHub credential.

Direct `git clone` with user-provided credentials may exist only as an explicitly less-trusted standalone profile and is not the reference enterprise configuration.

### 4.17 Checkpoint model

A Checkpoint describes enough durable information to restore a Session.

It may reference:

- Workspace generation/snapshot;
- vendor session identifier;
- vendor durable state;
- agent image digest;
- harness adapter/version;
- runtime metadata;
- integrity digest;
- creation timestamp.

It never contains long-lived provider or enterprise credentials.

The Sandbox itself is not the Checkpoint.

### 4.18 Session suspension

A Session can exist without running compute.

Keep Session lifecycle separate from Sandbox readiness.

The [Session state machine](docs/contracts/session-state-machine.md) defines the
transitions. [Resume](docs/contracts/suspend-resume.md) prepares compute while
the Session stays `SUSPENDED`. A successful restore permits a later Execution.
Restore itself issues no Execution grant and starts no turn.

Suspension means:

- no active mutable Execution;
- required durable state/checkpoint is committed;
- replaceable compute may be released;
- Session identity and Workspace remain.

Resume may materialize a completely different Sandbox.

### 4.19 Session fork

A fork creates independent continuation.

Preferred semantics:

```mermaid
flowchart TB
    SESSION[Session S] --> G12[Workspace generation G12]
    G12 --> S1[Session S1 / cloned workspace]
    G12 --> S2[Session S2 / cloned workspace]
```

Where the harness supports native conversation/thread fork, AR may use it as an optimization.

AR's fork semantics remain vendor-independent.

Session fork is required for the release candidate only if the selected CSI/storage environment can provide reliable clone/snapshot semantics. Otherwise it may be documented as post-RC while the domain/API seam remains reserved.

### 4.20 Session concurrency

The default invariant is:

> One mutable Execution may operate on one Session Workspace at a time.

A monotonically increasing Session execution epoch/fence prevents a stale Attempt from continuing to mutate the Session after replacement.

Parallel experimentation should use Session forks rather than uncontrolled concurrent writes.

### 4.21 Model access

ThinkPixelAR does not become an LLM proxy.

In integrated mode, Runtime Profiles and execution credentials configure the harness to use ThinkPixelLLMGW.

Provider credentials remain outside the sandbox.

The sandbox may receive only bounded, short-lived gateway authority appropriate to the current Execution, or use a future external credential-injection/egress mechanism.

Standalone mode may permit direct model-provider access through an explicitly configured network profile.

The weaker security implications of direct-provider mode must be documented.

### 4.22 Tool access

ThinkPixelAR does not execute enterprise tools.

In integrated mode, enterprise side effects leave through ThinkPixelTG.

Downstream credentials remain in TG.

The harness may receive only bounded capability to call TG for the current Execution.

A harness-local approval such as:

    "allow shell command"

is distinct from enterprise authorization such as:

    "merge GitHub PR"
    "send Slack message"
    "deploy workload"

Local sandbox permissions cannot grant external enterprise authority.

### 4.23 Guardrails

ThinkPixelAR does not duplicate ThinkPixelGR policy.

Applicable model/tool/content flows should be routed through the gateway that owns enforcement.

AR may normalize policy-related runtime events but must not become a second source of truth for guardrail decisions.

### 4.24 Network profiles

Network access is explicit and policy-selected.

Initial profiles should support concepts such as:

    none
    thinkpixel-only
    restricted-development
    package-mirrors
    unrestricted-standalone

The high-isolation reference profile should allow only required ThinkPixel services, DNS, approved package mirrors, artifact endpoints, and explicitly configured dependencies.

Metadata endpoints, cluster control-plane endpoints, and private networks are denied unless explicitly required.

Network enforcement is infrastructure-controlled, not based on agent cooperation.

### 4.25 Execution-scoped authority

Any credential visible inside a sandbox must be treated as stealable.

Therefore gateway/runtime credentials injected into the sandbox must be:

- short lived;
- bound to tenant/Session/Run/Execution where possible;
- restricted to required audience;
- non-refreshable by the sandbox where possible;
- revoked or naturally expired when the Execution ends;
- useless as provider/downstream credentials.

A new Execution obtains fresh authority after successful restore.

### 4.26 Event model

AR provides a vendor-neutral event vocabulary.

Every event includes:

- event ID;
- sequence;
- Session ID;
- Execution ID;
- Attempt ID where applicable;
- external authority/Run reference where applicable;
- timestamp;
- source;
- event type;
- trace context;
- bounded payload or payload reference.

Event families include:

- Session lifecycle;
- Execution lifecycle;
- Attempt lifecycle;
- Sandbox lifecycle;
- harness lifecycle;
- agent/user messages;
- local commands;
- file/workspace changes;
- approval/elicitation;
- checkpoint;
- artifact;
- recovery;
- warning/error.

Do not persist or expose hidden model chain-of-thought as a canonical AR event stream.

Persist user-visible output, operational state, safe summaries where explicitly available, and evidence needed for reconstruction.

### 4.27 Event durability and streaming

PostgreSQL is authoritative for ordered AR lifecycle events.

SSE is the initial public event transport.

Requirements:

- monotonically ordered per-resource sequence;
- resumable cursor/`Last-Event-ID`;
- bounded payload size;
- explicit retention;
- heartbeat;
- backpressure behavior;
- tenant authorization;
- replay safety.

WebSocket may later support highly interactive use cases but is not required for authoritative reconstruction.

### 4.28 Failure semantics

The design assumes crashes and partitions between every distributed boundary.

AR must correctly handle:

- API process crash;
- reconciler crash;
- `agentd` crash;
- harness crash;
- Sandbox loss;
- node loss;
- Kubernetes API outage;
- PostgreSQL interruption;
- ThinkPixelAG interruption;
- LLMGW/TG interruption;
- network partition;
- cancellation racing with completion;
- stale Attempt after recovery;
- checkpoint failure;
- suspend/resume interruption.

Retries are permitted only for operations whose idempotency semantics are understood.

AR must not blindly repeat external side effects.

External tool ambiguity is resolved through ThinkPixelTG, not guessed from harness output.

### 4.29 Attempts and fencing

One Execution may have multiple Attempts.

Only the current valid Attempt may mutate authoritative execution/session state.

In ThinkPixel-integrated mode, AG Run leases and fencing remain authoritative for governed Run mutation.

AR additionally uses its own Session/Execution generation checks to prevent stale local actors from attaching obsolete Sandboxes or writing old checkpoints.

### 4.30 Reconciliation model

The implemented compute reconciliation boundary is recorded in
[ADR-0016](docs/adr/0016-compute-reconciliation.md). Durable compute monitoring is recorded
in [ADR-0017](docs/adr/0017-durable-compute-monitoring.md). Recovery effects are recorded in
[ADR-0018](docs/adr/0018-compute-loss-recovery.md); harness and Session restore orchestration
remain in their later phases.

### 4.31 Temporal decision

Temporal is **not part of the initial MVP or release candidate dependency set**.

Rationale:

- ThinkPixelAG already owns durable governed Run lifecycle in integrated mode;
- AR's initial problem is runtime reconciliation, not arbitrary durable workflow orchestration;
- Kubernetes Agent Sandbox owns sandbox desired/actual lifecycle;
- introducing another authoritative execution state machine prematurely creates unnecessary reconciliation complexity.

Temporal or another durable workflow engine should be reconsidered only when AR itself must execute long-lived workflow semantics such as:

- arbitrary DAGs;
- timers spanning days;
- complex child-agent fan-out/fan-in;
- durable compensation;
- multi-step workflow orchestration independent of an agent harness.

If added later, it must not replace ThinkPixelAG authority or make workflow state the only source of truth.

### 4.32 Persistence

PostgreSQL is mandatory for the release candidate.

It stores:

- Sessions;
- Executions;
- Attempts;
- Workspace metadata;
- Checkpoints;
- Sandbox bindings;
- harness/vendor bindings;
- ordered events;
- idempotency records;
- transactional outbox;
- runtime-profile resolution snapshots;
- local-authority records when standalone mode is enabled.

Large workspace contents do not live in PostgreSQL.

Large artifacts should use an object store or external artifact provider.

### 4.33 Identity and tenant scope

API-001 covers public authentication through configured OIDC/JWT issuers.
For the local demonstration, use API-002 on loopback with an explicitly
configured development identity. Disable that mode in production. Derive
tenant and principal from verified identity and trusted mapping. Never take
either from untrusted JSON. Caller authentication and Execution authority
are separate checks.

Every durable tenant-owned resource contains tenant scope.

Integrated-mode delegation to ThinkPixelAG requires an explicit documented trust mechanism, such as:

- caller token accepted by both services;
- OAuth token exchange/on-behalf-of;
- another cryptographically authenticated delegated identity contract.

AR must never use an unrestricted service credential plus caller-supplied `principal_id` as a substitute for delegation.

### 4.34 Idempotency

Mutation endpoints accept `Idempotency-Key`.

Keys are scoped by:

- tenant;
- principal;
- route/action;
- normalized request digest.

Duplicate requests return the established result.

Critical operations such as Session creation, Execution creation, sandbox acquisition, checkpoint publication, and Workspace source materialization must have replay-safe logical IDs.

### 4.35 API conventions

The initial public API uses:

- REST/JSON;
- OpenAPI 3.1;
- RFC 7807 problem details;
- UUIDv7 opaque identifiers;
- UTC timestamps;
- W3C trace context;
- SSE for durable events;
- bounded request/body/header sizes;
- cursor pagination where applicable.

The API describes runtime concepts, not Kubernetes objects.

---

## 5. Principal domain model

Initial domain entities:

- `Session`;
- `Execution`;
- `Attempt`;
- `Workspace`;
- `WorkspaceGeneration`;
- `Checkpoint`;
- `SandboxBinding`;
- `HarnessBinding`;
- `RuntimeProfile`;
- `AgentRuntimeSpec`;
- `ExecutionGrant`;
- `RuntimeEvent`;
- `IdempotencyRecord`;
- `OutboxMessage`.

Important references:

```mermaid
flowchart LR
    SESSION[Session] --> RUNTIME[AgentRuntimeSpec]
    SESSION --> WORKSPACE[Workspace]
    SESSION --> PROFILE[RuntimeProfile]
    SESSION --> CHECKPOINT[Current Checkpoint]

    EXECUTION[Execution] --> SESSION
    EXECUTION --> GRANT[ExecutionGrant]
    EXECUTION --> ATTEMPT[Zero / one active Attempt]

    ATTEMPT --> EXECUTION
    ATTEMPT --> SANDBOX[SandboxBinding]
    ATTEMPT --> HARNESS[HarnessBinding]
```

### 5.1 ExecutionGrant

An `ExecutionGrant` is the runtime-facing result of authority evaluation.

It contains only what AR requires to enforce execution:

- authority provider;
- external Run/reference ID;
- resolved immutable agent version/digest;
- deadline;
- structural limits;
- runtime/resource limits;
- allowed runtime profile constraints;
- short-lived gateway authority references;
- lease/fence where applicable;
- expiry;
- trace/evidence references.

AR does not mutate an issued grant to make it more permissive.

### 5.2 RuntimeProfile resolution snapshot

Each materialized Execution stores the exact resolved Runtime Profile snapshot used to create its Sandbox.

Changing operator configuration does not silently rewrite historical evidence.

### 5.3 Attempt identity

Attempt IDs are unique.

When replacing lost compute during an Execution, fence the prior Attempt and use
a new Attempt. A planned resume between Executions prepares infrastructure only.
The next admitted Execution gets its own Attempt.

Stale Attempts cannot publish terminal results.

---

## 6. Public API surface

Use the [OpenAPI source](docs/api/openapi.yaml) and [HTTP conventions](docs/api/http-conventions.md)
for exact request, authorization and replay semantics. The routes below show planned coverage.
Check the [service entry point](cmd/thinkpixelar/main.go) and
[active tasks](TODO.md#current-demorc-track) for executable availability.

### 6.1 Session API

Candidate endpoints:

    POST   /v1/sessions
    GET    /v1/sessions
    GET    /v1/sessions/{session_id}
    POST   /v1/sessions/{session_id}/suspend
    POST   /v1/sessions/{session_id}/resume
    POST   /v1/sessions/{session_id}/fork
    DELETE /v1/sessions/{session_id}

Session creation references an approved/runtime-resolvable agent and Runtime Profile rather than accepting arbitrary Pod specifications.

### 6.2 Execution API

Candidate endpoints:

    POST /v1/sessions/{session_id}/executions
    GET  /v1/executions/{execution_id}
    POST /v1/executions/{execution_id}/signals
    POST /v1/executions/{execution_id}/cancel

In integrated mode these operations interact with the configured RunAuthority and do not supersede ThinkPixelAG authority.

Responses expose both:

- AR `execution_id`;
- external authority/run reference where applicable.

### 6.3 Event API

Candidate endpoints:

    GET /v1/sessions/{session_id}/events
    GET /v1/sessions/{session_id}/events/stream
    GET /v1/executions/{execution_id}/events/stream

The first route lists Session events. The two `/stream` routes serve SSE.
Resume with the last acknowledged Session sequence in `Last-Event-ID`.
An Execution stream filters the same log, so visible IDs can have gaps.
Keep these AR events distinct from the LLMGW Responses stream.

### 6.4 Runtime discovery

Candidate endpoints:

    GET /v1/runtime-profiles
    GET /v1/adapters

Only caller-visible safe metadata is exposed.

Raw Kubernetes configuration is not returned.

### 6.5 Administrative surface

Administrative APIs may cover:

- standalone agent-runtime manifest loading;
- Runtime Profile validation;
- adapter diagnostics;
- Session force-close;
- orphan reconciliation;
- operator-visible sandbox bindings.

Privileged APIs are separated from normal Session APIs and require explicit authorization.

---

## 7. Go implementation approach

Use a supported pinned Go release.

Expected repository shape:

    cmd/
      thinkpixelar/
      thinkpixel-agentd/
      migrate/

    api/
      openapi/
      events/

    internal/
      domain/
        session/
        execution/
        workspace/
        checkpoint/
        runtimeprofile/

      app/
        session/
        execution/
        reconciliation/
        recovery/

      ports/
        authority/
        sandbox/
        sandboxtransport/
        harness/
        workspace/
        artifact/
        source/
        supplychain/
        clock/

      adapters/
        authority/
          local/
          thinkpixelag/

        sandbox/
          agentsandbox/

        harness/
          codex/

        workspace/
          kubernetes/

        source/
          empty/
          artifact/
          thinkpixeltg/

        http/
        oidc/
        postgres/
        evidence/

      telemetry/
      security/

    agent-images/
      codex/

    migrations/
    deploy/
      helm/

    test/
      conformance/
      integration/
      e2e/
      security/
      chaos/

### 7.1 Dependency rule

`internal/domain` must not import:

- Kubernetes packages;
- Kubernetes Agent Sandbox API packages;
- Codex types;
- Anthropic types;
- Copilot types;
- ThinkPixelAG generated clients;
- MCP;
- ACP;
- A2A;
- database packages;
- HTTP framework packages.

External systems are adapters.

### 7.2 Error handling

Use typed internal errors mapped once at transport boundaries.

External dependency calls have:

- explicit timeout;
- context propagation;
- bounded retries;
- jitter where appropriate;
- idempotency-aware retry classification.

### 7.3 Repository command surface

The root Makefile is the stable developer/CI interface.

Expected targets eventually include:

    make generate
    make fmt
    make vet
    make lint
    make test
    make test-race
    make test-integration
    make test-conformance
    make test-e2e
    make test-security
    make test-kubernetes
    make verify
    make image
    make codex-image

`make verify` must be runnable from a clean checkout with documented external prerequisites.

---

## 8. Database and migration design

Schema design must enforce invariants where practical.

Requirements include:

- tenant-scoped primary access paths;
- optimistic state versions;
- unique external authority references where appropriate;
- one active mutable Execution per Session;
- one current Attempt per Execution;
- monotonic Session execution epoch;
- append-only ordered runtime events;
- immutable checkpoint references;
- immutable Runtime Profile resolution snapshots;
- idempotency ownership/result storage;
- transactional outbox;
- orphan/reconciliation metadata;
- safe cascading/retention semantics.

Migrations run using the explicit migration command/job rather than automatically from all API replicas.

Released migrations are immutable.

Upgrade design follows expand/migrate/contract semantics where required.

---

## 9. Security architecture

### 9.1 Primary trust boundary

The primary boundary is:

```mermaid
flowchart TB
    TRUSTED[Trusted control / gateway plane]

    subgraph UNTRUSTED[Untrusted sandbox]
        AGENTD[agentd]
        HARNESS[Vendor harness]
        GENERATED[Generated code]
        REPOSITORY[Repository code]
        DEPS[Dependencies]
    end

    TRUSTED -->|authenticated bounded interfaces| UNTRUSTED
```

The sandbox is never allowed to turn compromise of local execution into provider/downstream credential compromise.

### 9.2 Secrets

Long-lived secrets may not enter:

- Workspace;
- checkpoint;
- runtime event payload;
- artifact bundle;
- vendor persistent state where avoidable;
- logs/traces.

Short-lived execution credentials are redacted and excluded from checkpoint state.

### 9.3 Supply chain

Production agent images are immutable by digest.

The release candidate should support verification hooks for:

- image digest;
- image signature;
- SBOM/provenance metadata;
- adapter compatibility.

Exact signing implementation is selected during implementation.

### 9.4 Workspace residue

Sandbox reuse/warm pools must demonstrate that one tenant cannot observe another tenant's previous Workspace, vendor state, credentials, environment variables, temporary files, or process state.

A warm sandbox is not considered safely reusable until this invariant is tested.

### 9.5 Cancellation/revocation

Cancellation is not merely a UI event.

In integrated mode:

1. AG authority changes;
2. LLMGW/TG stop accepting relevant bounded authority according to their contracts;
3. AR stops/interrupts execution;
4. stale Attempts are fenced;
5. checkpoint behavior follows cancellation policy;
6. terminal evidence is recorded.

The system should remain bounded even if AR takes time to kill a compromised harness.

---

## 10. Observability

Use:

- structured logs;
- Prometheus metrics;
- OpenTelemetry traces.

Every useful trace should correlate:

    tenant
    session_id
    execution_id
    external_run_id
    attempt_id
    sandbox_id
    adapter
    runtime_profile

Sensitive prompts, outputs, credentials, repository content, and environment variables are not automatically placed into metrics/logs/traces.

Required initial metrics include:

- Session counts by state;
- Execution counts/rates by state;
- Attempt/recovery counts;
- Sandbox acquisition latency;
- sandbox failures;
- cold/warm start latency;
- harness startup latency;
- execution duration;
- suspend/resume latency;
- checkpoint latency/failure;
- Workspace attach/snapshot latency;
- event stream connections/backpressure;
- authority-provider latency/failure;
- reconciler queue depth/lag;
- PostgreSQL pool/transaction health;
- agentd disconnects;
- stale Attempt/fence rejection count.

---

## 11. Harness conformance suite

The HarnessAdapter abstraction is considered proven only through conformance tests.

Every production adapter must declare and test:

- handshake/version discovery;
- start;
- input execution;
- streamed output;
- graceful completion;
- cancellation;
- process crash;
- transport loss;
- malformed output;
- restart;
- resume when supported;
- checkpoint when supported;
- fork when supported;
- event ordering;
- duplicate input behavior;
- backpressure;
- unsupported capability behavior;
- version incompatibility.

Codex is the first adapter targeted for qualification. CDX-016 demonstrates
native Kata execution. CDX-015 and CDX-019 remain open for adapter conformance
and Phase 5 closure.

A second substantially different adapter should eventually validate the abstraction, but is not required for the initial MVP.

---

## 12. Testing strategy

### 12.1 Unit tests

Cover:

- state machines;
- transition guards;
- authority narrowing;
- Runtime Profile resolution;
- adapter capability logic;
- event sequencing;
- idempotency;
- generation/fencing;
- retry classification;
- checkpoint validation.

### 12.2 PostgreSQL integration tests

Use a real pinned PostgreSQL instance.

Cover:

- empty migration;
- upgrade migration;
- tenant isolation;
- concurrent Session mutations;
- active-Execution uniqueness;
- Attempt fencing;
- event ordering;
- idempotency races;
- outbox replay;
- rollback behavior.

### 12.3 Sandbox integration tests

Use a disposable Kubernetes cluster/environment capable of the selected Kubernetes Agent Sandbox version.

Verify:

- Sandbox acquisition;
- readiness;
- suspend/resume;
- release;
- persistent volume attachment;
- concrete qualification of Runtime Profile implementation references;
- security context;
- resource limits;
- loss/recreation.

Kata-specific tests require an environment capable of running Kata rather than pretending KIND provides equivalent isolation.

### 12.4 End-to-end tests

Reference flow:

1. create Session;
2. materialize Workspace;
3. acquire isolated Sandbox;
4. start `agentd`;
5. start Codex;
6. execute a bounded operation;
7. receive events;
8. checkpoint;
9. suspend;
10. destroy compute;
11. resume;
12. execute another bounded operation;
13. close Session.

### 12.5 ThinkPixel integration tests

With ThinkPixelAG/LLMGW/TG configured:

- AG authorizes/resolves Run;
- AR receives correct immutable agent version;
- Run-bound credentials are injected;
- model traffic reaches LLMGW;
- tool traffic reaches TG;
- raw provider/tool credentials are absent;
- AG cancellation/revocation stops effective authority;
- stale worker/fence attempts fail;
- resource/deadline limits are respected;
- normalized IDs correlate across telemetry.

### 12.6 Adversarial tests

A hostile repository should attempt:

- reading environment secrets;
- reading service-account tokens;
- reaching Kubernetes API;
- reaching metadata endpoints;
- reading host filesystem;
- accessing container runtime sockets;
- scanning private networks;
- bypassing ThinkPixel gateways;
- writing outside allowed Workspace paths;
- persisting credentials into checkpoint state;
- instructing the harness to ignore platform policy.

Tests pass because infrastructure prevents unauthorized behavior, not because the model refuses.

### 12.7 Chaos/recovery tests

Deliberately:

- kill harness;
- kill `agentd`;
- delete Sandbox;
- evict Pod;
- terminate node;
- restart AR;
- interrupt PostgreSQL;
- partition Kubernetes API;
- disconnect AG;
- cancel during model streaming;
- cancel during tool invocation;
- crash during checkpoint;
- crash immediately after Sandbox acquisition;
- resume after stale Attempt takeover.

The Session must either recover according to documented semantics or fail safely with diagnosable evidence.

---

## 13. MVP definition

Record the two-turn review as soon as it works. Keep these broader milestones
open until their full acceptance tests pass.

| Milestone | Required result |
| --- | --- |
| Standalone MVP | From a clean deployment, a caller creates a durable Session with an immutable runtime and a repository Workspace. AR runs Codex App Server under local authority in a Kubernetes Agent Sandbox with a strong-isolation Runtime Profile. It streams normalized events and commits Workspace and vendor state. After suspension and confirmed sandbox deletion, the caller resumes the Session on fresh compute and completes a second operation with new authority. |
| ThinkPixel-integrated MVP | The same lifecycle operates under AG admission, leases and fencing. Model calls use LLMGW. The agent requests an authorized GitHub action through TG. Cancellation and revocation stop work, credentials stay isolated and the operator can correlate the two Runs with the same Session. |

Use the [end-to-end tests](#124-end-to-end-tests) and
[integration tests](#125-thinkpixel-integration-tests) for qualification.
An operator-run fixture test alone cannot close either MVP.

---

## 14. Delivery phases and exit gates

### Platform development priority

[ThinkPixel development alignment](https://github.com/bdobrica/ThinkPixel/blob/main/docs/development/ALIGNMENT.md)
sets cross-repository priority. It can reorder pending work while accepted ADRs,
published contracts, component ownership, credential isolation and fencing stay
in force. The [active queue](TODO.md#current-demorc-track) lists the next tasks and
tracks completion. The numbered phases below record scope and exit criteria.

### Current priority — one demonstrable vertical slice

#### What can be shown now

Demo A ran pinned Codex inside Kata. Demo B has a [live infrastructure
test](test/e2e/standalone/README.md) with a real resume executable, two
Executions, fresh volumes and a simulated model. It checks
[conversation and file continuity](docs/evidence/e2e-002-continuity.md) and
[local authority retirement](docs/evidence/e2e-003-fresh-authority.md). The test
writes the file. It uses Kubernetes exec and controller-side credentials.
Keep this deterministic regression test when adding the live path.

Show progress before the gateway is ready. At DEMO-004, stream a single
turn through the service. At DEMO-007, run the two-turn flow through the
same service with the loopback model. Label the simulated response in both
cases. DEMO-008 replaces it with a live route.

#### Review after sandbox deletion

Use one approved ARM64 Kata profile, the pinned Codex 0.155.0 image, the existing
bounded export and a read-only review. Show the operator the two answers and the
identity changes in one terminal. Use this sample task for the first recording.

1. Supply a small, immutable diff in `/workspace/context.txt` through an approved [Workspace source](docs/contracts/workspace-sources.md). Change a free-shipping rule from `total >= 50` to `total > 50`. Ask **“Review the diff in context.txt. Which customers lose free shipping? Give the finding a short name.”**
2. Stream the answer and show a correlated LLMGW request ID and usage. Let the Execution finish. Quiesce writes, verify the file and allowed Codex state, commit the signed checkpoint, retire the first authority and suspend. Require a safe release decision before deleting compute.
3. Confirm that the old Sandbox and Pod are gone. Restore onto new compute from the committed export. Check the original file digest and exact thread. The readiness probe must make no model call. Admit a fresh Execution only after restoration succeeds.
4. Ask **“Using the name you gave that finding, what regression test would catch it?”** Supply neither the original answer nor the threshold in that follow-up. Expect a test where an order of exactly 50 still qualifies for free shipping. Repeat with a different threshold in a separate Session.

| Keep across the two turns | Change between turns | Reject |
| --- | --- | --- |
| Session, Workspace, runtime digest, Codex thread and file digest at restore | Sandbox and Pod UIDs, Execution ID, Attempt ID, Session execution generation and grant | An old grant, a stale writer, a different thread or any model call during restore |

Confirm the earlier assistant turn in restored history using a bounded check.
A plausible answer alone cannot prove continuity. Keep raw conversation and
credential material out of diagnostic output. Label the authority mode, model
route and any remaining fixtures. **Record this once both turns use a real
model and the continuity checks pass.** Leave the broader MVP gates open.

#### External dependencies

- **LLMGW.** Check the pinned client's actual `POST /v1/responses` request and streamed events against one native route early. The [reviewed gateway version](https://github.com/bdobrica/ThinkPixelLLMGW/blob/0615c36693b0486e51d9a2e80db2c7996171c585/llm_gateway/internal/responses/capabilities.go#L31-L37) rejects Responses streaming. Recheck the deployed version. Streaming Chat Completions alone cannot satisfy this check. LLMGW owns provider translation, credentials and usage. AR owns the client configuration and scoped delivery.
- **AG.** Before a live sandbox call, verify that the gateway can enforce the [Execution credential contract](docs/security/execution-credentials.md) for the selected authority mode. If it requires an AG Run, bring the AG worker handoff forward and run both turns in a new AG-bound Session. Never invent a Run ID or pass a shared key into the guest. The [AG integration guide](https://github.com/bdobrica/ThinkPixelAG/blob/3c4b5db65340581f547287af16efd4fe44113868/docs/operations/integrations.md) distinguishes public admission from worker operations.
- **TG.** Use a governed source and a single `github.pull.comment` on a dedicated PR. TG needs a working authenticated invocation endpoint and an AG decision for the exact operation. Its [connector evidence](https://github.com/bdobrica/ThinkPixelTG/blob/188f0c51ac0920e505a743cd0865f2db85cbbb10/docs/connectors/github-pull-comment-qualification.md) uses a simulated GitHub server. An uncertain write requires reconciliation or manual review before any retry.

While a peer dependency is blocked, continue the local execution and recovery
work. For live calls, enforce the selected [network profile](docs/contracts/network-profiles.md)
and deliver separate, short-lived gateway credentials through the authenticated,
fenced `agentd` channel. Refuse work if the required checks are unavailable.

#### Demonstrating one governed GitHub action

For Demo C, start under AG authority with an approved repository revision. Correlate the
first Run, Execution, Attempt and model request with the TG invocation. Show
that denial produces no comment, then approve a distinct request and show the
single resulting GitHub comment URL. Complete the Run, suspend, delete compute
and repeat the follow-up under a second admitted Run on the same bound Session.
A replay must neither post another comment nor revive the old authority.

Stop adding features when another operator can reproduce this sequence.
Pin the working revisions, prerequisites, reset procedure and limits in MVP-007.
Defer additional providers, harnesses, UI, full WS integration, marketplace,
memory, warm pools and broad failure testing unless the demonstrated path
depends on them. Keep all applicable phase and release gates for their claims.

### Phase 0 — Decisions, threats, and contracts

Define:

- system context;
- trust boundaries;
- Session/Run/Execution/Attempt semantics;
- state machines;
- authority modes;
- ThinkPixelAG integration contract;
- Session version-binding rule;
- Runtime Profile schema;
- SandboxProvider contract;
- HarnessAdapter contract;
- WorkspaceProvider contract;
- event vocabulary;
- checkpoint semantics;
- network profiles;
- OpenAPI draft;
- supported-version policy;
- threat model.

Exit when no ambiguous source of authority, identity, Session continuity, sandbox ownership, or mutable Workspace ownership remains.

### Phase 1 — Engineering foundation

Initialize:

- Go module;
- repository structure;
- configuration;
- logging;
- metrics;
- tracing;
- HTTP server;
- health probes;
- Makefile;
- CI;
- dependency policy;
- baseline images;
- migration command;
- OpenAPI validation.

Exit when a clean checkout passes the baseline verification gate and produces hardened non-root service images.

Implementation tracking (2026-09-01): ENG-017 is complete at `7ebcb2d` with
exact repository, development, build, and runtime pins enforced by a
reproducible version-drift gate. Cluster substrate pins remain qualification
candidates until their later integration gates pass.

ENG-018 is complete at `9ebb64b`. The stable `baseline-verify` aggregate now
covers non-mutating generation/format drift, analysis, tests, supply-chain
checks, binary builds, and both hardened image smoke gates. CI executes the
same prerequisites in separate clean-checkout jobs so source analysis does not
receive Docker access.

ENG-019 closes Phase 1 at `5ab12fa`; the delivery matrix, baseline evidence,
and deferred qualification boundary are recorded in
`docs/phase-1-evidence.md`. Phase 1 establishes the repository and hardened
image baseline only; persistence, cluster substrate, integration, SLO, and
release qualification remain owned by later phases.

### Phase 2 — Authoritative AR persistence and domain state

Implement:

- PostgreSQL migrations;
- Session repository/state machine;
- Execution repository/state machine;
- Attempt lifecycle;
- Workspace metadata;
- Checkpoints;
- Runtime Profile snapshots;
- events;
- idempotency;
- outbox;
- reconciliation claims/leases where required.

Exit when real PostgreSQL tests prove tenant isolation, state transitions, event ordering, concurrency rules, fencing, rollback, and replay behavior.

DB-023 closes Phase 2 at `7b9f9a5`; the schema/domain delivery matrix,
real-PostgreSQL exit checks, dependency security remediation, and deferred
qualification boundary are recorded in `docs/phase-2-evidence.md`. Phase 2
establishes authoritative persistence and domain state only; provider, cluster,
public API, operational recovery, and release qualification remain owned by
later phases.

### Phase 3 — Kubernetes Agent Sandbox substrate

Completed for the homelab substrate scope; see [Phase 3 evidence](docs/phase-3-evidence.md)
and [ADRs 0005–0021](docs/adr/README.md) for implemented decisions.

Phase 6 still needs to connect live infrastructure verification to execution.
Missing effective proof continues to withhold secure READY. Larger production
qualification remains [documented future work](docs/operations/rc-infrastructure.md)
under ADR-0014; no paid infrastructure is required to continue.

### Phase 4 — `thinkpixel-agentd` and sandbox transport

Complete for the initial runnable application scope (AGD-001–020); see
[Phase 4 closure evidence](docs/phase-4-evidence.md) and
[ADRs 0022–0043](docs/adr/README.md) for implemented decisions.
Live deployment qualification still requires a trusted homelab evidence publisher
and repetition against live provider observations; follow the
[hosting runbook](docs/operations/agentd-hosting.md). Fixture observations do not
establish live readiness or relax admission. Durable safe-replacement admission
belongs with Phase 6 recovery (REC-002–006); ambiguous outcomes remain pending
until recovery can establish safety. Phase 6 connects trusted checkpoint
publication to the running service. Retain the homelab scope and no-cost RC track.

The controlled-harness application exit criterion is met: authenticated start,
monitoring, interrupt and reconnect retain trusted authority and durable replay
checks. This does not qualify an untested live deployment.

### Phase 5 — Codex adapter and agent runtime package

HNS-001–004 are complete; see the application port, registry and event decisions in
[ADR-0044](docs/adr/0044-harness-application-port.md),
[ADR-0045](docs/adr/0045-pinned-harness-registry.md) and
[ADR-0046](docs/adr/0046-harness-candidate-events.md).
The [first-turn conformance suite](test/conformance/harness/README.md) is ready
for adapter fixtures; passing its self-tests does not qualify Codex.
CDX-001 pins Codex 0.155.0 with scoped local protocol evidence under
[ADR-0047](docs/adr/0047-codex-app-server-version-pin.md).
CDX-002 packages the local demo runtime under
[ADR-0048](docs/adr/0048-codex-demo-runtime-image.md); see its
[artifact evidence and limits](docs/evidence/cdx-002-codex-image.md). Licensing
follows [ADR-0049](docs/adr/0049-use-based-dependency-licensing.md); local demo
work has no license-exception expiry, and distribution obligations remain release work.
CDX-003 adds supervised startup and the pinned handshake; see
[startup evidence](docs/evidence/cdx-003-startup.md).
CDX-004 adds negotiated thread creation and durable HarnessBinding identity; see
[thread persistence evidence](docs/evidence/cdx-004-thread.md).
CDX-006 maps admitted Execution text to bounded turn-start dispatch; see
[turn-start evidence](docs/evidence/cdx-006-turn-start.md).
CDX-007 adds bounded Codex item/message/tool/process candidate streaming; see
[stream evidence and composition limits](docs/evidence/cdx-007-streamed-events.md).
CDX-008 adds terminal observations, usage snapshots and policy-provided result references;
see [completion evidence](docs/evidence/cdx-008-completion.md).
CDX-009 adds cooperative turn interruption with bounded supervisor stop/reap;
see [interrupt evidence](docs/evidence/cdx-009-interrupt.md).
CDX-016 runs the real pinned ARM64 driver and supervisor probes in a native Kata
Agent Sandbox; see [sandbox evidence and limits](docs/evidence/cdx-016-kata-codex.md).
The model response is a loopback fixture; this does not establish live gateway
integration or complete application hosting.
CDX-005 verifies [exact thread resume](docs/evidence/cdx-005-thread-resume.md).
SES-005 and SES-006 use that capability on replacement compute. Keep the
[supervised startup boundary](docs/adr/0050-codex-supervised-initialization.md)
when adding a live route. Qualify CDX-015 separately.

Prioritize the state allowlist and credential exclusions in CDX-012 for the
two-turn review. Keep protocol failure handling, crash classification, version
checks, isolation tests and compatibility documentation in the Phase 5 backlog.
Optional thread fork support can wait.

Exit when Codex passes the defined adapter conformance suite inside the Kubernetes sandbox.

### Phase 6 — Stateful standalone Runtime MVP

| Area | Implemented boundary | Missing from the executable path |
| --- | --- | --- |
| API and authority | SES-001, AUT-001–003 and EXE-001–004 provide bounded local admission, status and signal acceptance. | Wire verified callers and authorization into the service, provision the Workspace, dispatch work and report outcomes. Retrieval, close, signal delivery and cancellation retain their own tasks. |
| Events | EVT-001 and EVT-002 can replay and follow persisted events. CDX-007 and CDX-008 provide harness observations. | Validate the current Attempt, apply disclosure rules and publish durable events and result references from real turns. |
| Storage | WSP-001–003 and CHK-001–002 provide claims, generations, signed publication and restore validation. | Connect trusted quiescence, durability, signer and retention checks to a worker. The bounded file export does not qualify CSI snapshots or general repository restore. |
| Suspend and resume | SES-004 records suspension and cleanup requests. SES-005 and SES-006 restore a bounded export and the exact thread. SEC-001 fences competing writers. | Prepare the export outside tests, confirm release and attach the restored Workspace to the next admitted Execution. Complete end-to-end credential retirement under SES-007. |
| Recovery | REC-004 handles replacement before work starts. | Unexpected loss during a turn still needs checkpoint and outcome reconciliation. A planned stop between turns cannot close REC-004. |

Exit when the [standalone MVP](#13-mvp-definition) survives complete sandbox
deletion between user interactions from a clean deployment. Require executable
authentication and dispatch, the checkpoint worker and authenticated transport.
Record remaining limitations and the demonstrated configuration in MVP-001–003.

### Phase 7 — ThinkPixel integrated MVP

Claim the exact external Run through the versioned AG worker contract. Validate
the immutable version, limits, lease and fence before forwarding work. Make
completion idempotent and enforce cancellation, revocation and deadline changes.
Use the approved source, model and tool routes in [Demo C](#demonstrating-one-governed-github-action).

Exit when the governed PR review and continuation pass on replacement compute,
with correlation evidence and no long-lived provider or downstream credentials
in the guest or checkpoint. Package the demo under MVP-007. Verify the integrated
MVP separately under MVP-004–006.

### Phase 8 — Recovery, fork, security, and performance hardening

Implement/verify:

- Workspace snapshot/clone;
- Session fork where storage support permits;
- warm-pool integration;
- residue isolation;
- cold/warm startup measurement;
- orphan reconciliation;
- crash recovery;
- dependency outage behavior;
- adversarial network/filesystem tests;
- image verification;
- stronger egress profiles;
- quota/capacity controls.

Exit when chaos/adversarial suites demonstrate documented recovery and isolation properties.

### Phase 9 — Production packaging and operations

Complete:

- Helm deployment;
- PostgreSQL migration Job;
- NetworkPolicies;
- PodDisruptionBudgets;
- optional HPA;
- dashboards;
- alerts;
- SLOs;
- runbooks;
- backup/restore;
- upgrade/rollback;
- load tests;
- SBOM;
- vulnerability scanning;
- image provenance/signing hooks;
- release automation.

Exit when a disposable production-like cluster passes install, upgrade, disruption, recovery, backup/restore, and uninstall scenarios.

### Phase 10 — Release-candidate closure

This phase covers broad release qualification and promotion (RC-001–028).
Keep both planning files during the demo and the first capability-scoped RC.
Use [section 18](#18-rc-and-release-promotion-quality-gates) to select the applicable gate.

Run all verification gates for promotion.

Resolve critical/high findings.

Freeze contracts.

Reconcile implementation against this plan and `TODO.md`.

Convert stable decisions into ADRs.

Update README and durable documentation.

Prepare release notes and known limitations.

Remove `PLAN.md` and `TODO.md` after their durable rationale has been transferred.

Exit when a clean checkout produces traceable release artifacts from one exact commit.

---

## 15. Explicit post-RC scope

The following should not delay the first release candidate:

- Temporal integration;
- multi-cluster Execution Cells;
- automatic cross-cluster Session migration;
- Claude adapter;
- Copilot adapter;
- generic PTY adapter;
- ACP northbound adapter;
- A2A northbound adapter;
- GPU scheduling beyond reserved Runtime Profile seams;
- autonomous subagent orchestration;
- generalized workflow/DAG engine;
- cognitive long-term memory;
- built-in RAG/indexing;
- web administration console;
- proprietary OCI registry;
- automatic Session migration between agent versions.

These can be considered after the core runtime invariants are proven.

---

## 16. Coding-agent operating instructions

These instructions apply to every implementation session.

1. Read the platform development alignment first: https://github.com/bdobrica/ThinkPixel/blob/main/docs/development/ALIGNMENT.md
2. Read only the repository-local ADRs, contracts, PLAN/TODO sections, code, and tests relevant to the current task.
3. Prefer the first actionable item on the current demo/RC critical path over unrelated earlier unchecked work.
4. Restate the required observable behavior internally before coding and identify the smallest verification that proves it.
5. If implementation invalidates an accepted architectural assumption, do not silently work around it; supersede the decision when necessary.
6. Implement the smallest coherent vertical change required by the active path. Do not automatically expand it into exhaustive hardening, documentation, abstraction, or qualification work.
7. Run focused checks while developing. Run broader repository gates when completing a milestone or when the affected area genuinely requires them.
8. A TODO checkbox means the described behavior was implemented and materially verified, not merely coded.
9. Keep TODO/PLAN updates concise. Record remaining work and meaningful sequencing changes rather than turning them into a changelog.
10. Update README when user-visible setup, behavior, API, compatibility, or demonstrated capability changes.
11. Review generated artifacts and diffs before committing.
12. Never commit secrets, credentials, Workspace contents, vendor login state, temporary checkpoints, or generated sandbox credentials.
13. Do not weaken authority, credential isolation, fencing, or another core security invariant merely to make a demo pass.
14. Released database migrations are immutable; correct them with a new migration.
15. At meaningful demo/RC milestones, record enough evidence to reproduce the demonstrated path.
16. Commit only coherent, proven work with concise descriptive messages.

---

## 17. Plan maintenance and ADR transition

`PLAN.md` and `TODO.md` are living implementation documents.

Stable decisions should become ADRs as soon as they are sufficiently proven.

Expected ADRs include at least:

- service boundary and deployment shape;
- Session vs Run vs Execution vs Attempt;
- standalone vs ThinkPixel-integrated authority;
- no Temporal in initial runtime;
- Kubernetes Agent Sandbox as default provider;
- SandboxProvider abstraction;
- Runtime Profile abstraction;
- Kata isolation strategy;
- Session immutable-version binding;
- HarnessAdapter contract;
- Codex App Server integration;
- `agentd` trust model;
- Workspace and checkpoint semantics;
- one-writer Session concurrency;
- execution-scoped credentials;
- model/tool gateway boundaries;
- event model;
- failure/recovery/fencing semantics;
- warm-pool tenant residue model;
- persistence/outbox design.

At broad release closure under Phase 10, follow this sequence.

1. reconcile this plan with actual implementation;
2. preserve durable rationale in ADRs and permanent docs;
3. preserve deviations and lessons learned;
4. verify no unresolved risk is hidden by removing planning files;
5. remove `PLAN.md` and `TODO.md`;
6. run documentation/link and full repository verification;
7. build release artifacts from the exact resulting commit.

---

## 18. RC and release-promotion quality gates

The first ThinkPixelAR release candidate is **capability-scoped**.

It demonstrates a specific supported vertical slice and does not imply complete production qualification for every planned deployment environment, provider, failure mode, or operational scenario.

### Initial demo/RC gate

A recorded demo becomes a candidate only after all of the following checks pass.

- the advertised standalone and/or integrated golden path to run reproducibly;
- clean builds for the participating artifacts;
- focused tests covering the implemented path;
- the relevant PostgreSQL, sandbox, harness and integration checks;
- complete sandbox deletion followed by successful Session continuation where that capability is claimed;
- fresh authority after continuation;
- provider/downstream long-lived credentials absent from the sandbox and checkpoint state;
- authority/fencing behavior required by the demonstrated path;
- no known critical/high security defect in that path;
- immutable runtime artifacts;
- documented exact supported configuration and known limitations.

A failing unrelated qualification gate should be recorded rather than silently expanding the scope of the RC unless it invalidates one of the claims above.

### Release-promotion gate

The broader qualification work below remains the target for promoting the RC toward a generally supported release:

- every required TODO item completed with evidence;
- no unresolved blocker hidden in documentation;
- clean build;
- unit tests;
- race tests;
- fuzz/property tests for core invariants;
- PostgreSQL integration tests;
- HarnessAdapter conformance tests;
- OpenAPI contract tests;
- Kubernetes Agent Sandbox integration tests;
- Kata-capable isolation tests;
- end-to-end Session suspend/resume tests;
- ThinkPixel integrated end-to-end tests;
- security/adversarial tests;
- chaos/recovery tests;
- migration tests;
- install/upgrade/rollback tests;
- backup/restore evidence;
- documented SLO/capacity envelope;
- no unresolved critical/high vulnerability;
- no required flaky/skipped test;
- no undocumented fail-open security path;
- immutable release image digest;
- SBOM/provenance artifacts;
- supported-version matrix;
- documented known limitations;
- ADRs matching implemented architecture.

The final proof should demonstrate the defining invariant:

> A governed agent Session can continue correctly after its original harness process and isolated compute environment have disappeared, without carrying stale authority or exposing provider/downstream credentials.
