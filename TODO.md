# ThinkPixelAR TODO

**The compiled API completed two AG-governed Kata turns in one Session, with a
TG-authorized GitHub comment before signed checkpoint restore on fresh compute.** The
[Milestone 1 runbook](docs/operations/local-milestone-one.md) covers the
checkpoint and resume path. DEMO-005 and DEMO-008 still track the approved-file
review and the repeatable two-prompt recording.

[Demo scenario](PLAN.md#14-delivery-phases-and-exit-gates) · [MVP criteria](PLAN.md#13-mvp-definition) · [Release gates](PLAN.md#18-rc-and-release-promotion-quality-gates)

## Current demo/RC track

### Demo A — Codex actually runs

[CDX-016](docs/evidence/cdx-016-kata-codex.md) ran pinned Codex in Kata with a
loopback model. Keep this as the baseline. CDX-015 conformance and CDX-019
phase closure remain open.

### Demo B — compute dies, Session survives

**Show today.** Follow the [standalone setup](test/e2e/standalone/README.md)
with the pinned image and worker, SSH access, a migrated disposable PostgreSQL
database and a fresh scratch slot. Run `sh test/e2e/standalone/run.sh`. Expect
`E2E-001 LIVE PASS`, `E2E-002 LIVE PASS` and `E2E-003 LIVE PASS`. Use the [continuity evidence](docs/evidence/e2e-002-continuity.md)
to explain what survived replacement. The test drives the lifecycle, writes the file and simulates the model.

**LLM-001 trusted-host wire check passed.** On 2026-12-28, Codex 0.180.0 completed
one streamed `gpt-6-luna` turn through gateway image
`sha256:6b01f858fad0bea1d67da74b5bbab64fd2c7ffd4e33735288e89971c9bd7ae56`.
Gateway request `9a54325e-4cad-4b90-9c6f-bb098181997e` recorded `200`, 8,475 input
tokens, and 7 output tokens, matching Codex. The smoke used the development key
over an SSH tunnel. The local runtime now configures the gateway HTTPS endpoint
and uses per-Execution keys. A separate supervisor test verified two live
turns on the same thread, with a fresh process and key for turn two. The
compiled Kata path confirmed START and EXECUTE acknowledgements and live
Responses requests with scoped keys, including key retirement.
[Reproduce the gateway smoke](docs/operations/codex-compatibility.md#check-the-live-gateway-route).

**Build in this order.** Each step closes a gap between existing components.
Keep the deterministic test as a regression check.

- [x] DEMO-001 **Create a Session.** — completed 2026-12-28. The compiled service returned the same `201` Session on replay, including after restart. PostgreSQL held one `PROVISIONING` Session. Missing and invalid credentials were rejected, and production rejected local authentication at startup. [Reproduce the check](cmd/thinkpixelar/README.md#demo-001-create-and-replay-a-session).
- [x] DEMO-002 **Admit one Execution.** On 2026-12-28 the compiled service materialized both empty Workspace volumes on `k3spi-02`, deleted the Kata initializer, and emitted the Session `READY` event. EXE-001 replay returned the same Execution, with one Execution and one grant in PostgreSQL. [Local configuration](cmd/thinkpixelar/README.md#demo-002-provision-and-admit-an-execution).
- [x] DEMO-003 **Run one turn.**
  - [x] Acquire a real Kata Sandbox for the current Attempt and publish fresh [trusted evidence](docs/operations/agentd-hosting.md). The compiled service authenticated the guest over mTLS and rotated its bootstrap credential on 2026-12-28.
  - [x] On 2026-12-29, the compiled AR dispatcher completed a Kata Codex turn with a scoped LLMGW key and a governed TG read. Agentd acknowledged STOP and AR retired the key. The collector withheld startup evidence until the pinned Pod was running.
- [x] DEMO-004 **Show the result.**
  - [x] On 2026-12-28, reconnect to the compiled Execution stream using `Last-Event-ID` and replay its persisted failure outcome. EXE-003 returned the same state.
  - [x] On 2026-12-29, the demo command displayed permitted assistant output, usage, and a successful terminal event from a live Kata turn. Reconnecting with the completed assistant event cursor returned the same persisted successful terminal event as EXE-003.
- [ ] DEMO-005 **Review one approved file.**
  - [x] On 2026-12-28, the compiled API materialized an approved [artifact](docs/contracts/workspace-sources.md) at `/workspace/context.txt` in Kata, published the Session as READY, and rejected a mismatched digest with HTTP 422.
  - [ ] Run the first Codex review of the approved file in that Session using the demo command.
- [x] DEMO-006 **Suspend and delete.** On 2026-12-29, AR stopped the first Kata turn, retired its model key, published the signed checkpoint with the vetted file and required Codex state, and suspended the Session. Kubernetes confirmed the original Sandbox and Pod were absent.
- [x] DEMO-007 **Continue on fresh compute.** Use the [resume command](cmd/thinkpixel-session-resume/README.md) with CHK-002 and SES-005–006. Verify the file digest, exact thread and prior assistant turn with no model call or Execution grant during restore. Admit a new Execution and Attempt with fresh authority. Reject the old grant and any stale writer. Fail if Codex starts a new thread.
  - [x] On 2026-12-29, the offline probe verified the checkpoint file and rollout under deny-all networking. AR admitted a second AG Run in the restored Session on a different Kata Pod. It used the exact prior Codex thread, mounted a file matching the checkpoint digest, and reached LLMGW under a fresh scoped key.
  - [x] On 2026-12-29, after fixing assistant text validation, AR recorded both turns as successful under local authority with real LLMGW. The replacement Pod ran the same Codex thread, read the restored file, and returned its text and a marker from the first turn in a multiline answer.
  - [x] On 2026-12-29, one governed Session completed the TG-approved GitHub comment and signed checkpoint, confirmed deletion of its Kata Sandbox and Pod, and completed a new read-only AG Run on replacement compute. The mounted file matched the signed digest. Codex kept the same thread and recalled the first turn's marker and comment result. Both scoped model keys were retired and both sandboxes were released. The additional TG read during continuation returned a transport error.
- [ ] DEMO-008 **Record the live review.**
  - [x] On 2026-12-28, separate local Codex processes used distinct scoped keys to complete two live `gpt-6-luna` turns on the same thread. A separate gateway check confirmed that a revoked key received HTTP 401.
  - [ ] Run the [two prompts](PLAN.md#review-after-sandbox-deletion) in Kata through LLMGW with scoped credentials, verified egress and confirmed Sandbox replacement (LLM-001–004, NET-001–003). Record both answers, request IDs, usage and identity checks. Keep secrets and raw payloads out of logs. Repeat with a changed diff and verify the recommendation changes.

**Stop and show Demo B** when another operator can repeat the review after
confirmed sandbox deletion. Record the pinned revisions, command and limits.
Mid-turn loss recovery (REC-004), additional adapters and general storage
qualification can wait unless they block this path.

### Demo C — governed ThinkPixel path

1. **Obtain real authority.** The [governed demo](cmd/thinkpixelar/README.md#governed-demo) exercised AG claim, START and heartbeat over mTLS with a pinned agent version and live lease. Track full binding, lease, fencing, cancellation and reporting requirements in [TAG-001–012](docs/contracts/thinkpixelag-authority-integration.md).
2. **Show one approved action.** On 2026-12-29 an AG deny prevented a provider write. A subsequent Kata Run used scoped TG authority to post exactly one approved `github.pull.comment`. A vetted single-file Workspace supplied the source. Governed revision materialization (TPG-005) and a successful checkpoint of the write Session remain open.
3. **Prove continuation.** A separate read-only Session completed a governed TG read and checkpointed. Its fresh Run resumed the exact thread and file on replacement Kata compute. The write Session had no checkpoint and the read-only continuation lacked a terminal observation. Verify the full sequence and its revocation and trace evidence (EXE-005, SES-007, SEC-002–003, E2E-004–009). Package the reproducible scenario and reset command in MVP-007.

Evaluate the standalone (MVP-001–003) and integrated (MVP-004–006) gates
separately. A recording alone does not close either milestone.

### Using the ledger

Follow [platform alignment](https://github.com/bdobrica/ThinkPixel/blob/main/docs/development/ALIGNMENT.md)
and the [implementation and commit instructions](PLAN.md#16-coding-agent-operating-instructions).
Use the queue above to select work across phases. Keep accepted decisions,
contracts, authority boundaries, credential isolation and fencing in force.

`[ ]` means pending. Mark `[x]` only for behavior verified within its stated
scope. Record completion alongside the item using the existing format.

    — completed YYYY-MM-DD, commit <sha>, evidence: <commands/artifacts>

---

## Phase 0 — Decisions, threats, and contracts

- [x] ARC-001 Create `docs/` structure and ADR template covering status, context, decision, alternatives, consequences, security, operations, compatibility, and references. — completed 2026-08-28, commit `17cef58`, evidence: `find docs -type f`, ADR section validation
- [x] ARC-002 Write system-context and trust-boundary diagrams covering clients, AR control plane, PostgreSQL, Kubernetes Agent Sandbox, Kata runtime, `agentd`, harness, AG, LLMGW, TG, GR, registry, storage, and external providers. — completed 2026-08-28, commit `473fbf8`, evidence: component coverage and Mermaid fence validation in `docs/architecture/system-context.md`
- [x] ARC-003 Write the primary threat model assuming complete compromise of harness, generated code, repository code, dependencies, and `agentd`. — completed 2026-08-28, commit `f1a7b59`, evidence: threat/control/verification coverage in `docs/security/threat-model.md`; `git diff --check`
- [x] ARC-004 Define data-classification/redaction rules for prompts, model output, repository content, vendor state, Workspace contents, credentials, events, logs, traces, checkpoints, and artifacts. — completed 2026-08-28, commit `93a660c`, evidence: required-category matrix and redaction-contract validation in `docs/security/data-classification.md`; `git diff --check`
- [x] ARC-005 Define the glossary and normative distinction between Session, Run, Execution, Attempt, Sandbox, harness process, Workspace, Checkpoint, Runtime Profile, and ExecutionGrant. — completed 2026-08-28, commit `cafcdd1`, evidence: canonical-term and identity/lifetime matrix validation in `docs/contracts/glossary.md`; `git diff --check`
- [x] ARC-006 Formalize Session state machine including creation, ready, active, idle, suspended, degraded, close, recovery, and illegal transitions. — completed 2026-08-28, commit `d45a3d7`, evidence: state/edge/illegal-transition validation in `docs/contracts/session-state-machine.md`; Mermaid fence validation; `git diff --check`
- [x] ARC-007 Formalize Execution and Attempt state machines including cancellation, timeout, crash, retry, replacement, and terminal-state races. — completed 2026-08-28, commit `82bf7ee`, evidence: dual-state/required-race coverage in `docs/contracts/execution-attempt-state-machines.md`; Mermaid fence validation; `git diff --check`
- [x] ARC-008 Define the single-writer Session invariant and monotonic Session execution generation/fencing rules. — completed 2026-08-28, commit `d8822bd`, evidence: invariant/generation/fence/atomic-replacement coverage in `docs/contracts/session-single-writer-fencing.md`; Mermaid fence validation; `git diff --check`
- [x] ARC-009 Define `RunAuthority` contract and exact behavior of standalone `LocalAuthority`. — completed 2026-08-28, commit `e98a858`, evidence: interface/method/local-policy/lifecycle/conformance coverage in `docs/contracts/run-authority.md`; `git diff --check`
- [x] ARC-010 Reconcile `ThinkPixelAGAuthority` operations with the current ThinkPixelAG Run worker/lease/fencing APIs and record any required cross-project API changes. — completed 2026-08-28, commit `687bc2d`, evidence: ThinkPixelAG revision `b1678683058845b63e9188b5b60a5b01b1fcadf2`; operation/state/gap coverage in `docs/contracts/thinkpixelag-authority-integration.md`; `git diff --check`
- [x] ARC-011 Define secure caller delegation/OBO behavior between AR and AG; prohibit caller identity supplied only through untrusted JSON. — completed 2026-08-28, commit `510ef17`, evidence: subject/actor/worker, inbound verification, OBO, confused-deputy, failure, and JSON-identity prohibition coverage in `docs/security/caller-delegation.md`; `git diff --check`
- [x] ARC-012 Decide and document Session immutable agent-version binding, continuation authorization, revoked-version behavior, and future migration semantics. — completed 2026-08-28, commit `4f6dc89`, evidence: accepted `docs/adr/0001-immutable-session-runtime-binding.md`; binding/continuation/revocation/migration section validation; `git diff --check`
- [x] ARC-013 Define `AgentRuntimeSpec` schema including immutable OCI image digest, adapter kind/version, entrypoint, durable vendor paths, workspace mount, Runtime Profile, and platform requirements. — completed 2026-08-28, commit `be3861a`, evidence: JSON parse/required-field/schema-shape validation for `docs/contracts/agent-runtime-spec.schema.json`; contract coverage in `docs/contracts/agent-runtime-spec.md`; `git diff --check`
- [x] ARC-014 Define the `SandboxProvider` interface independent of Kubernetes types. — completed 2026-08-28, commit `180b23d`, evidence: interface/type/operation/state/error/reconciliation/conformance coverage and Kubernetes-leakage prohibition in `docs/contracts/sandbox-provider.md`; `git diff --check`
- [x] ARC-015 Pin and document the initially supported Kubernetes, Kubernetes Agent Sandbox, Kata, container runtime, and CSI feature/version matrix. — completed 2026-08-28, commit `83fe4f3`, evidence: upstream primary-source review dated 2026-08-28; exact baseline and KAS/Kata/containerd/CSI matrices in `docs/supported-versions.md`; required-component/version validation; `git diff --check`
- [x] ARC-016 Define Runtime Profile schema and abstract isolation classes; document the initial secure coding profile. — completed 2026-08-28, commit `54e4e5a`, evidence: JSON parse/required-section/profile-invariant validation for `docs/contracts/runtime-profile.schema.json` and `docs/profiles/coding-medium-secure.json`; isolation/resolution/security coverage in `docs/contracts/runtime-profiles.md`; `git diff --check`
- [x] ARC-017 Define `HarnessAdapter` interface, capability model, compatibility negotiation, and adapter conformance requirements. — completed 2026-08-28, commit `f33d8dc`, evidence: interface/capability/negotiation/lifecycle/event/failure/conformance coverage and Mermaid validation in `docs/contracts/harness-adapter.md`; `git diff --check`
- [x] ARC-018 Define `thinkpixel-agentd` responsibilities, trust assumptions, process model, and failure semantics. — completed 2026-08-28, commit `d14c2df`, evidence: trust/process/bootstrap/responsibility/non-responsibility/credential/failure/reconnect/verification coverage and Mermaid validation in `docs/contracts/agentd.md`; `git diff --check`
- [x] ARC-019 Select and document the initial authenticated AR↔agentd transport based on supported Kubernetes Agent Sandbox capabilities. — completed 2026-08-28, commit `0cac5f3`, evidence: accepted `docs/adr/0002-agentd-outbound-mtls-grpc-transport.md`; Agent Sandbox `v0.5.5` capability/alternative review; identity/bootstrap/rotation/replay/backpressure/failure/verification coverage; `git diff --check`
- [x] ARC-020 Define Workspace, WorkspaceGeneration, WorkspaceProvider, snapshot, clone, attach, and deletion semantics. — completed 2026-08-28, commit `b8565f1`, evidence: aggregate/generation/provider/interface/attach/snapshot/clone/delete/failure/security/conformance coverage and Mermaid validation in `docs/contracts/workspace.md`; `git diff --check`
- [x] ARC-021 Define Workspace source semantics for empty, artifact, repository snapshot/bundle, and governed ThinkPixelTG materialization. — completed 2026-08-28, commit `e08054b`, evidence: closed source union, neutral provider port, governed resolution, atomic materialization/publication, provenance/integrity, failure/security/conformance coverage in `docs/contracts/workspace-sources.md`; `git diff --check`
- [x] ARC-022 Define Checkpoint format, integrity requirements, vendor-state references, Workspace generation linkage, and explicit credential exclusions. — completed 2026-08-28, commit `c9f2bd4`, evidence: normative format/publication/integrity/compatibility/exclusion/lifecycle/failure contract and JSON Schema in `docs/contracts/checkpoint.md` and `checkpoint-manifest.schema.json`; `jq empty`; `git diff --check`
- [x] ARC-023 Define suspend/resume semantics and the minimum durable state required before compute may be released. — completed 2026-08-28, commit `26f0929`, evidence: durable release gate, suspend/resume sequences, fencing/idempotency, failure/security/conformance coverage and Mermaid validation in `docs/contracts/suspend-resume.md`; `git diff --check`
- [x] ARC-024 Define Session fork semantics and determine whether fork is RC-required or capability-gated by storage support. — completed 2026-08-28, commit `72a7282`, evidence: accepted `docs/adr/0003-capability-gated-session-fork.md`; capability decision, source/destination semantics, protocol, authority/isolation, alternatives, failure/conformance coverage; `git diff --check`
- [x] ARC-025 Define network-profile model including `none`, `thinkpixel-only`, restricted development/package mirrors, and standalone direct-egress behavior. — completed 2026-08-28, commit `d4c2fd2`, evidence: five-mode model/schema, control/data separation, selectors/DNS/enforcement/baseline-deny/failure/conformance coverage in `docs/contracts/network-profiles.md`; `jq empty`; `git diff --check`
- [x] ARC-026 Define execution-scoped credential rules, TTL/audience/binding requirements, checkpoint exclusion, and process-restart behavior between Executions. — completed 2026-08-28, commit `7712e6f`, evidence: issuer/audience/fence binding, bounded TTL/rotation/revocation, ephemeral injection, durable exclusion, per-Execution process replacement, failure/conformance coverage in `docs/security/execution-credentials.md`; `git diff --check`
- [x] ARC-027 Define local sandbox permission vs enterprise tool authorization semantics. — completed 2026-08-28, commit `c3b43b6`, evidence: action classification, local permission boundary, TG authorization/action binding, lifecycle/ambiguity, standalone behavior, failure/security/conformance coverage in `docs/contracts/permission-vs-tool-authorization.md`; `git diff --check`
- [x] ARC-028 Define normalized Runtime Event envelope, event-type registry, ordering, retention, sensitive-payload handling, and explicit chain-of-thought exclusion. — completed 2026-08-28, commit `d18b869`, evidence: envelope/schema, closed registry, transactional ordering, replay/retention, sensitive-payload and hidden-reasoning exclusion coverage in `docs/contracts/runtime-events.md`; `jq empty`; `git diff --check`
- [x] ARC-029 Define idempotency semantics for Session creation, Execution creation, sandbox acquisition, source materialization, checkpoint publication, cancellation, and close. — completed 2026-08-28, commit `0a6c909`, evidence: scoped key/digest/record contract, seven-operation semantics, ambiguity/recovery, expiry/security/concurrency verification coverage in `docs/contracts/idempotency.md`; `git diff --check`
- [x] ARC-030 Define PostgreSQL persistence model, tenant-scoping rules, optimistic versions, uniqueness constraints, outbox, and migration strategy. — completed 2026-08-28, commit `cff59b4`, evidence: logical table/constraint model, tenant-qualified access, optimistic transactions, outbox, retention/recovery, expand–migrate–contract and verification coverage in `docs/contracts/postgresql-persistence.md`; `git diff --check`
- [x] ARC-031 Draft OpenAPI 3.1 for Session, Execution, signal/cancel, suspend/resume/fork, events, runtime profiles, adapters, health, and administrative operations. — completed 2026-08-28, commit `fda4248`, evidence: `docs/api/openapi.yaml`; OpenAPI version, 17 required paths, unique operation IDs, internal reference and `git diff --check` validation
- [x] ARC-032 Define authentication, authorization, pagination, RFC 7807 errors, request IDs, W3C tracing, request limits, SSE resume/backpressure, and idempotency headers. — completed 2026-08-28, commit `be4fabc`, evidence: identity/authorization, cursors, problem taxonomy, correlation/tracing, concrete limits, concurrency and SSE replay/backpressure coverage in `docs/api/http-conventions.md`; `git diff --check`
- [x] ARC-033 Record ADR explicitly excluding Temporal from MVP/RC and document conditions that would justify adding a durable workflow engine later. — completed 2026-08-28, commit `17b0f85`, evidence: accepted `docs/adr/0004-no-temporal-in-mvp-rc.md`; reconciliation decision, ownership constraints, quantified reconsideration triggers, alternatives/security/verification coverage; `git diff --check`
- [x] ARC-034 Define target SLOs and initial capacity assumptions for API, reconciliation, sandbox acquisition, cold start, warm start, resume, checkpoint, and event streaming. — completed 2026-08-28, commit `410dfc2`, evidence: measurement rules, API/reconciliation/lifecycle/event targets, capacity envelope, budgets/recovery/load evidence in `docs/operations/slos-capacity.md`; `git diff --check`
- [x] ARC-035 Review Phase 0 against EnterpriseBlueprints, current ThinkPixelAG contracts, current Kubernetes Agent Sandbox behavior, and Codex App Server capabilities; record gaps/deviations. — completed 2026-08-28, commit `0850b6b`, evidence: pinned revisions, official KAS tag/v1.0.0 source, Codex `0.150.1` generated schemas, gap/owner/closure ledger in `docs/evidence/phase-0-cross-system-review.md`; `git diff --check`
- [x] ARC-036 Run documentation/schema validation and commit Phase 0 with review evidence. — completed 2026-08-28, commit `d75481c`, evidence: JSON parse, pinned OpenAPI lint, local links, 27 Mermaid/fence inventory, ARC-001..036 completion, ASCII-box scan and review/gap record in `docs/evidence/phase-0-exit.md`; `git diff --check`

---

## Phase 1 — Engineering foundation

- [x] ENG-001 Initialize Go module using a supported pinned Go release and record the tested version. — completed 2026-08-31, commit `f541676`, evidence: official archive metadata/SHA-256 match; `go version` (`go1.26.7 linux/amd64`); `go mod tidy`; `go list -m -json`; `.go-version` pin check; `git diff --check`
- [x] ENG-002 Create repository package structure matching the domain/application/ports/adapters boundary in `PLAN.md`. — completed 2026-08-31, commit `b3b9b81`, evidence: pinned Go `go list ./...`; `go test ./...`; `go vet ./...`; `git diff --check`
- [x] ENG-003 Add dependency/source/license policy and document allowed dependency classes. — completed 2026-08-31, commit `e95946d`, evidence: policy section/reference validation; no committed Go module replacements; pinned Go `go list -deps ./...`; `go test ./...`; `go vet ./...`; `git diff --check`
- [x] ENG-004 Implement typed configuration loading with environment/file support, validation, safe defaults, and secret redaction. — completed 2026-08-31, commit `04c2784`, evidence: pinned Go `go test ./...`; `go test -race ./...`; `go vet ./...`; `go list ./...`; `git diff --check`
- [x] ENG-005 Implement structured logging with canonical request/trace/Session/Execution/Attempt correlation fields and recursive secret redaction. — completed 2026-08-31, commit `805b761`, evidence: pinned Go `go test ./internal/telemetry`; `go test -race ./internal/telemetry`; `go vet ./...`; `go test ./...`; `go test -race ./...`; `go list ./...`; `git diff --check -- internal/telemetry`
- [x] ENG-006 Implement Prometheus metric registry and OpenTelemetry trace initialization with no sensitive payload recording by default. — completed 2026-08-31, commit `8879a2a`, evidence: pinned Go `go test ./internal/telemetry`; `go test -race ./internal/telemetry`; `go vet ./...`; `go test ./...`; `go test -race ./...`; `go list ./...`; Prometheus/OpenTelemetry dependency review; secret-canary/cardinality tests; `git diff --cached --check`
- [x] ENG-007 Implement shared primitives: UUIDv7 IDs, injectable UTC clock, typed errors, authenticated cursors, bounded strings/payloads, and safe enum parsing. — completed 2026-08-31, commit `f5ba14d`, evidence: pinned Go `go test ./internal/primitives ./internal/ports/clock`; `go vet ./internal/primitives ./internal/ports/clock`; `go test -race ./internal/primitives ./internal/ports/clock`; `go test ./...`; `go vet ./...`; `go test -race ./...`; `go list ./...`; cursor tamper/expiry/context-substitution and error secret-canary tests; `git diff --cached --check`
- [x] ENG-008 Implement baseline HTTP server with request IDs, W3C trace extraction, panic recovery, RFC 7807 errors, limits, timeouts, graceful shutdown, `/livez`, `/readyz`, and `/metrics`. — completed 2026-08-31, commit `0672d90`, evidence: pinned Go `go test ./internal/adapters/http ./cmd/thinkpixelar`; `go vet ./internal/adapters/http ./cmd/thinkpixelar`; `go test -race ./internal/adapters/http ./cmd/thinkpixelar`; `go test ./...`; `go vet ./...`; `go test -race ./...`; request-ID validation, W3C valid/invalid parent, panic secret-canary, limit, readiness-disclosure, timeout, and graceful-shutdown tests; `git diff --cached --check`
- [x] ENG-009 Add OpenAPI generation/validation workflow and generated-artifact drift checks. — completed 2026-08-31, commit `b7e2f20`, evidence: pinned Node/Redocly `npm ci`; `npm run openapi:generate`; `npm run openapi:check`; intentional stale-artifact rejection; `npm audit --omit=optional` (0 vulnerabilities); `go test ./...`; `go vet ./...`; `go test -race ./...`; embedded OpenAPI 3.1 test; explicit operation response-matrix validation; `git diff --cached --check`
- [x] ENG-010 Create root Makefile as the stable local/CI command surface. — completed 2026-08-31, commit `d37bbb4`, evidence: `make help`; `make -n verify`; repository-local-cache `make verify`; pinned OpenAPI lint/drift check; `git diff --cached --check`
- [x] ENG-011 Add deterministic unit/race/static/vulnerability/license/build verification targets. — completed 2026-08-31, commit `b31dce1`, evidence: pinned Go `make verify` with repository-local cache; Staticcheck `v0.8.1`; govulncheck `v1.7.0` (no vulnerabilities found); exact Go/npm dependency inventory and license-policy checks; race tests; reproducible-path binary build; OpenAPI lint/drift check; `git diff --cached --check`
- [x] ENG-012 Add PostgreSQL development dependency and explicit migration command skeleton. — completed 2026-08-31, commit `ab26549`, evidence: PostgreSQL `18.6` pinned Docker Official Image tag/index digest review; Docker Compose configuration validation; healthy real-service smoke test and `postgres --version`; explicit fail-closed migration-command tests; pinned Go `go test ./cmd/migrate`; `go vet ./cmd/migrate`; repository-local-cache `make verify`; `git diff --cached --check`
- [x] ENG-013 Create baseline `thinkpixelar` container image using pinned build stages and hardened non-root runtime image. — completed 2026-08-31, commit `5abd47b`, evidence: exact OCI index digest review; real `make image-smoke` build and non-root/read-only/capability-drop/no-new-privileges `/livez` smoke; repository-local-temp `make verify`; `git diff --cached --check`
- [x] ENG-014 Create baseline `thinkpixel-agentd` container/build target separately from vendor agent images. — completed 2026-08-31, commit `e704c6f`, evidence: distinct signal-aware binary and pinned supervisor-only OCI build; real `make agentd-image-smoke` with numeric non-root/read-only/capability-drop/no-new-privileges checks; repository-local-temp `make verify`; `git diff --cached --check`
- [x] ENG-015 Add CI with least-privilege jobs, immutable action pins where practical, dependency cache isolation, and full baseline verification. — completed 2026-09-01, commit `83c1dd1`, evidence: read-only `GITHUB_TOKEN`; non-persisted checkout credentials; official actions pinned to full release SHAs; per-run/per-attempt non-persistent Go/npm caches; `make verify`; real `make image-smoke`; real `make agentd-image-smoke`; static full-SHA/permissions/target checks; `git diff --cached --check`
- [x] ENG-016 Add repository hygiene checks preventing local Workspace state, vendor credentials, kubeconfigs, generated sandbox credentials, binaries, and test secrets from being committed. — completed 2026-09-01, commit `1c3f0bc`, evidence: index-exact `make hygiene`; isolated six-category rejection and clean-example acceptance via `make hygiene-test`; repository-local-cache `make verify`; `git diff --check`
- [x] ENG-017 Start `docs/supported-versions.md` with exact tested component pins obtained from reproducible environment validation. — completed 2026-09-01, commit `7ebcb2d`, evidence: exact Go/Node/npm and immutable Docker/Compose/tool pin validation via `make versions-check`; all `make verify` prerequisites passed with isolated scratch; `git diff --cached --check`
- [x] ENG-018 Verify clean checkout baseline: generation, format, vet/static, unit, race, vulnerability/license, OpenAPI, binary build, and image smoke. — completed 2026-09-01, commit `9ebb64b`, evidence: every `make verify` prerequisite passed across isolated-scratch invocations; real `make image-smoke agentd-image-smoke`; non-mutating CRLF-safe format and OpenAPI generation-drift checks; `git diff --cached --check`
- [x] ENG-019 Commit Phase 1 with evidence under `docs/phase-1-evidence.md`. — completed 2026-09-01, commit `5ab12fa`, evidence: Phase 1 delivery/commit matrix, clean-checkout baseline linkage and explicit deferred-claim boundary in `docs/phase-1-evidence.md`; `make versions-check`; `make fmt-check`; `git diff --cached --check`

---

## Phase 2 — Authoritative AR persistence and domain state

- [x] DB-001 Add migration framework and first schema migration for tenant-scoped Sessions. — completed 2026-09-02, commit `c1c14e2`, evidence: pinned PostgreSQL 18.6 migration applied twice; migration ledger checksum/policy/trigger inspection; `go test ./cmd/migrate ./internal/adapters/postgres/migrations`; `go vet ./cmd/migrate ./internal/adapters/postgres/migrations`
- [x] DB-002 Add Sessions domain aggregate, transition validation, optimistic state version, timestamps, and table-driven tests. — completed 2026-09-02, commit `26d0fb2`, evidence: `go test ./...`; `go test -race ./internal/domain/session ./cmd/migrate ./internal/adapters/postgres/migrations`; `go vet ./...`
- [x] DB-003 Add Executions schema/domain including Session binding, authority reference, immutable resolved agent/version evidence, deadline, state, and generation. — completed 2026-09-02, evidence: PostgreSQL 18.6 migration applied twice with ledger/RLS/trigger/FK inspection; exhaustive lifecycle transition tests; focused tests and vet
- [x] DB-004 Add Attempts schema/domain including current-attempt designation, lifecycle, Sandbox/Harness references, heartbeat timestamps, and terminal result. — completed 2026-09-02, evidence: PostgreSQL 18.6 migration applied twice with ledger/RLS/trigger/generation-FK/current-index inspection; exhaustive lifecycle, binding, heartbeat, and terminal-result tests; full tests, focused race tests, and vet
- [x] DB-005 Add database-enforced invariant preventing multiple active mutable Executions for one Session. — completed 2026-09-02, evidence: PostgreSQL 18.6 concurrent insertion allowed exactly one mutable Execution per tenant/Session while permitting terminal history; migration apply/reapply and focused tests
- [x] DB-006 Add monotonic Session execution epoch/fence and tests preventing stale Attempt mutation. — completed 2026-09-02, evidence: PostgreSQL 18.6 admission/replacement tests reject regressed/skipped epochs and stale Attempt writes; focused/full tests and vet
- [x] DB-007 Add Workspace and WorkspaceGeneration metadata schema/domain. — completed 2026-09-02, evidence: provider-neutral lifecycle aggregates validate immutable bindings and monotonic committed generations; PostgreSQL 18.6 migration enforces one Workspace per Session, tenant-qualified references/RLS, exact generation advancement, and immutable generation rows; focused/full tests and vet
- [x] DB-008 Add Checkpoint metadata schema/domain with immutable integrity and generation references. — completed 2026-09-02, evidence: domain lifecycle binds exact WorkspaceGeneration and immutable signed manifest evidence; PostgreSQL schema enforces tenant/Session lineage, exact generation references, closed credential exclusions, committed integrity immutability, and RLS; focused/full tests and vet
- [x] DB-009 Add Runtime Profile resolution snapshot persistence. — completed 2026-09-02, evidence: immutable per-Execution domain snapshot retains canonical resolved constraints, opaque implementation/version/digest, supported-version tuple, and bounded decision reason; PostgreSQL schema enforces tenant-qualified ownership, RFC 8785 metadata, immutability, and RLS; focused/full tests and vet
- [x] DB-010 Add SandboxBinding and HarnessBinding persistence without leaking Kubernetes/vendor types into the domain. — completed 2026-09-02, evidence: provider-neutral domain bindings preserve exact Attempt fences, opaque external references, immutable runtime/negotiation evidence, stable operation identities, neutral observations, and optimistic versions; PostgreSQL enforces tenant-qualified one-to-one bindings, exact Sandbox/Harness/Attempt lineage, immutable identity, and RLS; focused/full tests and vet
- [x] DB-011 Add append-only ordered Runtime Event persistence with per-stream sequencing and payload/reference bounds. — completed 2026-09-02, evidence: immutable closed-registry domain envelopes enforce UUIDv7 identity, lineage, correlation, retention, recursive JSON and reference bounds; PostgreSQL atomically locks and advances tenant/Session streams, validates exact Execution/Attempt lineage, rejects update/delete, and applies tenant RLS; focused/full tests and vet
- [x] DB-012 Add transaction manager and repository interfaces/implementations. — completed 2026-09-02, evidence: tenant-bound transaction callbacks expose Session, Execution, Attempt, and ordered Runtime Event repositories; optimistic updates classify conflicts, authoritative rows round-trip through validated restore paths, callback failures roll back atomically, and PostgreSQL 18.6 migration-from-empty/integration tests plus focused/full tests, race tests, and vet pass
- [x] DB-013 Add mutation idempotency records with concurrent ownership, request digest validation, response persistence, and expiry. — completed 2026-09-03, evidence: fenced domain ownership/renewal/takeover and terminal replay validation; PostgreSQL full-scope uniqueness, immutable digest/operation identity, RLS, bounded success/failure persistence, terminal-only expiry cleanup, migration-from-empty/reapply, focused/full tests, race tests, and vet
- [x] DB-014 Add transactional outbox with claim lease, retry, replay-safe event identity, and dead-letter metadata. — completed 2026-09-03, evidence: immutable bounded domain envelopes and semantic event identity; fenced claim/takeover, retry, terminal delivery, and sanitized dead-letter transitions; PostgreSQL tenant RLS, available/expired-claim/dead-letter indexes, atomic `SKIP LOCKED` claims, migration checks, repository integration coverage, focused/full tests, race tests, and vet
- [x] DB-015 Add reconciler work-claim/lease mechanism where process coordination cannot rely on AG leases. — completed 2026-09-03, evidence: tenant-scoped durable work identity; bounded scheduling and error classification; atomic `SKIP LOCKED` claims; renewal, retry, completion, expired-lease takeover, and monotonic fencing; stale-worker rejection, RLS, focused/full tests, race tests, and vet
- [x] DB-016 Add cleanup/orphan metadata required for retrying incomplete Sandbox, Workspace, and checkpoint operations. — completed 2026-09-03, evidence: provider-neutral exact cleanup targets for Sandbox, Workspace, snapshot, and checkpoint objects; stable operation/request and ownership-proof digests; orphan visibility, bounded retry/error metadata, optimistic fencing, immutable confirmed/quarantined tombstones, tenant RLS, migration apply/reapply, focused/full tests, race tests, and vet
- [x] DB-017 Add migration-from-empty tests on a real pinned PostgreSQL instance. — completed 2026-09-03, evidence: isolated empty-schema migration and idempotent reapply test validates every embedded migration ledger entry, checksum, tool version, and resulting table on the pinned PostgreSQL 18.6 Compose service; dedicated local/CI target, focused/full tests, race tests, and vet
- [x] DB-018 Add transaction rollback tests including forced failure after external-reference reservation but before final commit. — completed 2026-09-03, evidence: real PostgreSQL tests force callback failure after authority-reference reservation plus RuntimeEvent and outbox writes, prove every write rolls back, prove the unique external reference is immediately reusable, and run on the pinned Compose service in CI
- [x] DB-019 Add tenant-isolation integration tests for every repository. — completed 2026-09-03, evidence: real PostgreSQL tests use colliding identifiers and idempotency scopes across two tenants; verify tenant-scoped reads, event visibility, worker claims/lists, and write ownership rejection for every repository; dedicated local/CI target
- [x] DB-020 Add concurrency tests for active Execution uniqueness, Attempt fencing, event sequence allocation, idempotency races, and reconciliation claims. — completed 2026-09-03, evidence: real PostgreSQL contention tests prove one mutable Execution per Session, optimistic Attempt update fencing, serialized per-Session event sequences, one idempotency winner with stable replay identity, and exclusive reconciliation claims; dedicated local/CI target; repeated race-detector run
- [x] DB-021 Add property/fuzz tests for legal Session/Execution/Attempt transitions. — completed 2026-09-03, evidence: generated lifecycle command sequences independently model legal edges and prove illegal-transition atomicity, monotonic state versions and Session execution generations, immutable terminal Executions, and terminal Attempt fencing/current-designation removal
- [x] DB-022 Verify restart/replay behavior for outbox and reconciliation work. — completed 2026-09-03, evidence: real PostgreSQL connection/store restart proves active leases remain exclusive, expired outbox and reconciliation claims replay with stable identities and monotonic fences, and terminal work is not replayed; dedicated local/CI target
- [x] DB-023 Commit Phase 2 with schema/domain evidence. — completed 2026-09-03, commit `7b9f9a5`, evidence: Phase 2 delivery/commit matrix and qualification boundary in `docs/phase-2-evidence.md`; `make verify`; all five real PostgreSQL migration, rollback, tenant-isolation, concurrency, and restart/replay targets; pgx GO-2026-5004 remediation and clean vulnerability/license gates

---

## Phase 3 — Kubernetes Agent Sandbox substrate

- [x] KAS-001 Implement Kubernetes client/configuration port with in-cluster and development kubeconfig modes and bounded API timeouts. — completed 2026-09-20, commit `d6442fc`, evidence: `make verify`; [client evidence](docs/evidence/kas-001-client.md).
- [x] KAS-002 Add Kubernetes Agent Sandbox API dependency at the exact Phase 0 pin without exposing its types outside the adapter. — completed 2026-09-20, commit `26cf754`, evidence: `make verify`; [API evidence](docs/evidence/kas-002-api.md); ADR-0006 resolves the superseded candidate.
- [x] KAS-003 Implement Runtime Profile configuration loader and validation (including the offline platform-DNS contract correction). — completed 2026-09-20, commit `696a3c5`, evidence: `make verify`; [profile evidence](docs/evidence/kas-003-profiles.md).
- [x] KAS-004 Implement `KubernetesAgentSandboxProvider.Acquire`. — completed 2026-09-20, commit `2820dbe`, evidence: `make verify`; [acquire evidence](docs/evidence/kas-004-acquire.md).
- [x] KAS-005 Implement provider status translation from Kubernetes Agent Sandbox state to AR-neutral Sandbox status. — completed 2026-09-20, commit `86454b4`, evidence: `make verify`; [status evidence](docs/evidence/kas-005-status.md).
- [x] KAS-006 Implement provider release/delete with idempotent semantics. — completed 2026-09-20, commit `b00afb7`, evidence: `make verify`; [release evidence](docs/evidence/kas-006-release.md).
- [x] KAS-007 Implement provider suspend operation using supported upstream semantics. — completed 2026-09-20, commit `afda458`, evidence: `make verify`; [suspend evidence](docs/evidence/kas-007-suspend.md).
- [x] KAS-008 Implement provider resume operation using supported upstream semantics. — completed 2026-09-20, commit `8c86980`, evidence: `make verify`; [resume evidence](docs/evidence/kas-008-resume.md).
- [x] KAS-008A Install and document Kata on the authorized ARM64 homelab workers. — completed 2026-09-20, commit `0dff888`; [live installation evidence](docs/evidence/kata-homelab-installation.md). This prerequisite does not close KAS-021/022.
- [x] KAS-009 Implement SandboxTemplate mapping for the initial coding Runtime Profile. — completed 2026-09-20, commit `9934897`; [mapping evidence](docs/evidence/kas-009-template.md); `make verify`.
- [x] KAS-010 Implement SandboxClaim-based acquisition where appropriate and persist stable AR↔sandbox binding. — completed 2026-09-20, commit `104dcf2`; direct cold acquisition selected because claims require unqualified warm pools (ADR-0010); [PostgreSQL evidence](docs/evidence/kas-010-bindings.md); `make verify`.
- [x] KAS-011 Add Workspace attachment/materialization seam without embedding CSI types into domain objects. — completed 2026-09-20, commit `8227c9d`; [attachment evidence](docs/evidence/kas-011-attachments.md); `make verify`.
- [x] KAS-012 Configure the high-isolation profile to select Kata through operator-controlled RuntimeClass mapping. — completed 2026-09-20, commit `dd0b35a`; [mapping evidence](docs/evidence/kas-012-runtimeclass.md); `make verify`; physical qualification remains KAS-021/022.
- [x] KAS-013 Enforce/verify no service-account token, host namespaces, hostPath, privileged mode, container-runtime sockets, or unnecessary capabilities in the secure profile. — completed 2026-09-20, commit `b6cc6af`; [security evidence](docs/evidence/kas-013-security.md); `make verify`.
- [x] KAS-013A Add explicit homelab RC profiles and document future production infrastructure without making it an RC blocker. — completed 2026-09-20, commit `5adc795`; ADR-0014; profile schema/race tests and `make verify`; live limits remain KAS-022.
- [x] KAS-014 Add NetworkPolicy/egress enforcement hooks for Runtime Profile network classes. — completed 2026-09-20, commit `ac13a0a`; [network hook evidence](docs/evidence/kas-014-network-hooks.md); focused race tests and `make verify`.
- [x] KAS-015 Add metadata-service and Kubernetes API denial tests for the secure coding profile. — completed 2026-09-20, commit `7d95985`; [live ARM64 evidence](docs/evidence/kas-015-network-denial.md); positive controls, host metadata packet-rejection counter, focused race tests and `make verify`.
- [x] KAS-016 Implement AR reconciler for desired Session/Execution state against actual Sandbox state. — completed 2026-09-20, commit `bfedb75`; [reconciler evidence](docs/evidence/kas-016-reconciler.md); ADR-0016; focused race tests and `make verify`.
- [x] KAS-017 Make sandbox acquisition/release reconciliation restart-safe and idempotent. — completed 2026-09-20, commit `144466d`; [real PostgreSQL evidence](docs/evidence/kas-017-durable-reconciliation.md); ADR-0017; focused database/race tests and `make verify`.
- [x] KAS-018 Detect orphaned/missing Sandboxes and create explicit recovery work rather than silently marking Sessions terminal. — completed 2026-09-20, commit `e81fa99`; [fenced recovery evidence](docs/evidence/kas-018-compute-recovery.md); ADR-0018; persisted-binding monitoring, real PostgreSQL/race/migration tests and `make verify`.
- [x] KAS-019 Add disposable-cluster integration suite for acquire/readiness/release/recreate. — completed 2026-09-20, commit `64aa323`; [live controller/Kata evidence](docs/evidence/kas-019-live-lifecycle.md); core controller installed; native readiness with secure-readiness withholding; `make verify`.
- [x] KAS-020 Add suspend/resume integration tests where supported by the pinned upstream release. — completed 2026-09-20, commit `3da0f22`; [live native suspend/resume evidence](docs/evidence/kas-020-live-suspend-resume.md); race-enabled homelab suite and `make verify`.
- [x] KAS-021 Run separate Kata-capable environment test proving the secure profile actually receives the intended isolation runtime. — completed 2026-09-20, commit `2c6da07`; [host-correlated ARM64 KVM proof](docs/evidence/kas-021-live-isolation.md); negative probe tests and `make verify`.
- [x] KAS-022 Verify resource requests/limits and ephemeral-storage boundaries are physically applied. — completed 2026-09-21, commit `05cf542`; [bounded scratch/compute evidence](docs/evidence/kas-022-bounded-resources.md), ADR-0020, race-enabled live lifecycle/suspend checks and `make verify`; scoped homelab substrate, not complete end-user admission.
- [x] KAS-023 Document Kubernetes Agent Sandbox version/API assumptions and upstream compatibility policy. — completed 2026-09-20, commit `848e4b3`; [compatibility evidence](docs/evidence/kas-023-upstream-compatibility.md), version/link checks, focused race tests and `make verify`.
- [x] KAS-024 Commit Phase 3 with cluster manifests and evidence. — completed 2026-09-21, commit `b43ac56`; ADR-0021, [Phase 3 evidence](docs/phase-3-evidence.md); capability drift/failure tests, race-enabled homelab lifecycle/discovery, real PostgreSQL integration and `make verify`. Substrate completion does not claim complete end-user secure admission.

---

## Phase 4 — `thinkpixel-agentd` and sandbox transport

- [x] AGD-001 Define versioned AR↔agentd protocol schema and compatibility handshake. — completed 2026-09-21, commit `b334a9f`; ADR-0022, [protocol evidence](docs/evidence/agd-001-protocol.md); generated drift/wire compatibility, handshake race/fuzz tests and `make verify`. Authentication remains AGD-003–005.
- [x] AGD-002 Implement `thinkpixel-agentd` process lifecycle and configuration with no Kubernetes credentials. — completed 2026-09-21, commit `8a11a6e`; ADR-0023, [startup evidence](docs/evidence/agd-002-startup.md); configuration/lifecycle race tests, actual hardened image smoke and `make verify`. Harness launch remains gated on later authenticated transport/commands.
- [x] AGD-003 Implement sandbox-scoped authenticated transport selected in Phase 0. — completed 2026-09-21, commit `48d0f2f`; ADR-0024, [transport evidence](docs/evidence/agd-003-transport.md); real TCP/mTLS race tests, generated drift and `make verify`. Trusted issuance/binding composition remains AGD-004/005; no permissive default admission.
- [x] AGD-004 Add certificate/token issuance/rotation or equivalent sandbox-scoped authentication mechanism. — completed 2026-09-21, commit `5cc4c56`; ADR-0025, [credential evidence](docs/evidence/agd-004-credentials.md); dedicated client issuer, bounded bootstrap/fresh-key renewal, registration gating, race tests and `make verify`. Durable admission, Secret delivery/cleanup and rotation stream composition remain AGD-005.
- [x] AGD-005 Ensure one sandbox cannot authenticate as another SandboxBinding. — completed 2026-09-22; [binding-isolation acceptance evidence](docs/evidence/agd-005-binding-isolation.md), ADRs 0024–0029. Initial runnable composition/cleanup is tracked in AGD-020; rotation/reconnect in AGD-013.
- [x] AGD-006 Implement bounded start/stop/restart commands for harness processes. — completed 2026-09-22; ADR-0030, [real-process evidence](docs/evidence/agd-006-process-control.md). Local controller with finite budgets, process-group escalation, fresh identities and cancellation cleanup; authenticated binary dispatch remains AGD-020.
- [x] AGD-007 Implement process stdout/stderr/event capture with size limits, backpressure, and redaction. — completed 2026-09-22; ADR-0031, [capture evidence](docs/evidence/agd-007-output-capture.md). Shared bounded queue, framing before sanitization, fail-closed overflow/redaction and bounded exit drain; vendor event normalization remains Phase 5 and binary dispatch remains AGD-020.
- [x] AGD-008 Implement structured health/status messages and heartbeat. — completed 2026-09-22; ADR-0032, [status/heartbeat evidence](docs/evidence/agd-008-status-heartbeat.md). Nonblocking process observations and bounded periodic v1 Heartbeat production; authenticated envelope sequencing/dispatch remains AGD-020.
- [x] AGD-009 Implement signal/interrupt handling. — completed 2026-09-22; ADR-0033, [control evidence](docs/evidence/agd-009-signal-interrupt.md). Registered bounded signals and cooperative interrupt with stop escalation; vendor protocol mappings remain Phase 5 and authenticated dispatch remains AGD-020.
- [x] AGD-010 Implement vendor durable-state path registration and checkpoint preparation hooks. — completed 2026-09-22; ADR-0034, [preparation evidence](docs/evidence/agd-010-checkpoint-preparation.md). Bounded process-bound hooks and candidate manifests; trusted filesystem validation/publication remains Phase 6 and authenticated dispatch remains AGD-020.
- [x] AGD-011 Ensure execution-scoped environment/credentials are not copied into persistent vendor-state paths by agentd itself. — completed 2026-09-22; ADR-0035, [credential-exclusion evidence](docs/evidence/agd-011-credential-exclusion.md). Canary regressions verify existing structural no-copy behavior across launch, preparation and restart; future credential injection and trusted checkpoint scanning require their own qualification.
- [x] AGD-012 Implement graceful SIGTERM shutdown and bounded harness termination escalation. — completed 2026-09-22; ADR-0036, [shutdown evidence](docs/evidence/agd-012-shutdown.md). Permanent admission closure, pending-operation cancellation, cooperative close, TERM/KILL and PID-1 orphan reaping; authenticated final delivery and Pod budget validation remain AGD-020.
- [x] AGD-013 Implement authenticated credential rotation and control-plane reconnect after AR process restart, including current-epoch replacement and fenced recovery bootstrap after expiry (ADR-0002). — completed 2026-09-22; ADR-0037, [rotation/reconnect evidence](docs/evidence/agd-013-rotation-reconnect.md). Real mTLS and PostgreSQL coverage; concrete binary/provider delivery wiring remains AGD-020, with fence/replacement when same-Pod recovery delivery is unavailable.
- [x] AGD-014 Add malformed/replayed/oversized message tests. — completed 2026-09-22; [adversarial-message evidence](docs/evidence/agd-014-adversarial-messages.md). Real mTLS raw-wire rejection, replay-policy delivery gates and bounded codec fuzzing; production durable replay reconciliation remains AGD-020.
- [x] AGD-015 Add transport-loss and half-open connection tests. — completed 2026-09-22; [transport-loss evidence](docs/evidence/agd-015-transport-loss.md). Real mTLS socket/server loss and one-way/two-way silent traffic loss verify bounded cancellation and lease cleanup.
- [x] AGD-016 Add sandbox-local privilege tests proving agentd has no unexpected host/Kubernetes capability. — completed 2026-09-22; [privilege evidence](docs/evidence/agd-016-privileges.md). Hardened image probe checks actual PID-1 security state and denied privileged operations; credential exposure fails startup. External Kata qualification remains separate.
- [x] AGD-017 Add test harness adapter/process used only for deterministic lifecycle tests. — completed 2026-09-22; [fixture evidence](docs/evidence/agd-017-harness-fixture.md). Test-only versioned local protocol and adapter exercise real process capture, interrupt, preparation, completion, restart/stale-ID rejection and crash reporting; authenticated composition remains AGD-020.
- [x] AGD-018 Verify AR remains authoritative when agentd falsely reports impossible/obsolete Attempt state. — completed 2026-09-22; [authority evidence](docs/evidence/agd-018-report-authority.md). Hostile process-state reports cannot override current intent, provider evidence, grants or epochs; liveness cannot advance/resurrect Attempt lifecycle. Concrete report semantics and dispatch remain AGD-020.
- [x] AGD-020 Compose the initial runnable AR↔agentd path: concrete bounded authority/materialization expectations, command-specific frame policy and binary wiring; persist bootstrap plan/cleanup intent before publication and UID before projection, then clean up on acceptance/failure/expiry (ADRs 0027–0029). Require an authenticated controlled-process exchange before completion; no permissive default policy. — completed 2026-09-23; [integrated application acceptance and limitations](docs/evidence/agd-020-integrated-acceptance.md), ADRs 0038–0043. Real agentd, child, mTLS, concrete LocalAuthority policies and PostgreSQL cover bootstrap/rotation, handshake/capture/status, interrupt, reconnect, duplicate/stale rejection and cleanup. Live homelab qualification remains a deployment follow-up; safe replacement remains Phase 6 recovery (REC-002–006), with ambiguous outcomes pending.
- [x] AGD-019 Commit Phase 4 with protocol/security evidence, including AGD-020 composition and AGD-013 rotation/reconnect. — completed 2026-09-23; [Phase 4 closure review](docs/phase-4-evidence.md). Initial application scope is complete; live deployment qualification and Phase 6 recovery limitations remain explicitly tracked.

---

## Phase 5 — Harness contract and Codex adapter

- [x] HNS-001 Implement generic `HarnessAdapter` interface and capability model. — completed 2026-09-23; [ADR-0044](docs/adr/0044-harness-application-port.md), [evidence](docs/evidence/hns-001-harness-port.md). Fenced lifecycle requests, neutral handles, bounded-stream contract and fail-closed registered capability checks; runtime implementation and qualification follow in HNS-002–004/CDX.
- [x] HNS-002 Implement adapter registry keyed by stable adapter kind and compatibility range. — completed 2026-09-23; [ADR-0045](docs/adr/0045-pinned-harness-registry.md), [evidence](docs/evidence/hns-002-harness-registry.md). Immutable explicit registrations, pinned build/protocol selection and fail-closed compatibility checks; full adapter negotiation/handshake remains required before work.
- [x] HNS-003 Create HarnessAdapter conformance-test framework independent of Codex. — completed 2026-09-23; [evidence and limits](docs/evidence/hns-003-harness-conformance.md), [suite guide](test/conformance/harness/README.md). Reusable first-turn checks and broken-adapter self-tests; real packaged Codex conformance follows in CDX-015/016.
- [x] HNS-004 Define canonical normalized harness event types and adapter mapping rules. — completed 2026-09-23; [ADR-0046](docs/adr/0046-harness-candidate-events.md), [mapping contract](docs/contracts/harness-events.md), [evidence](docs/evidence/hns-004-harness-events.md). Closed candidate registry, typed payload definitions and conformance declaration checks; concrete Codex decoding/redaction and durable AR publication remain their CDX/Phase 6 work.
- [x] CDX-001 Pin a tested Codex/App Server version and document compatibility/support policy. — completed 2026-09-23; Codex `0.155.0`, [ADR-0047](docs/adr/0047-codex-app-server-version-pin.md), [local protocol evidence](docs/evidence/cdx-001-codex-pin.md). Exact executable/schema fingerprints and isolated real stdio probe; model turns and ARM64/Kata packaging remain subsequent CDX work.
- [x] CDX-002 Build immutable Codex agent runtime OCI image containing required runtime dependencies and `thinkpixel-agentd`. — completed 2026-09-23; [ADR-0048](docs/adr/0048-codex-demo-runtime-image.md), [artifact digests, checks and limits](docs/evidence/cdx-002-codex-image.md). Combined amd64/ARM64 OCI artifact; amd64 protocol/tools/supervisor smoke and ARM64 emulation startup checks. Licensing follows [ADR-0049](docs/adr/0049-use-based-dependency-licensing.md) without a demo-only exception; model turns and native Kata execution remain subsequent CDX work.
- [x] CDX-003 Implement Codex App Server startup and protocol handshake. — completed 2026-09-26; [supervised startup evidence](docs/evidence/cdx-003-startup.md), ADR-0050. Fixed command, bounded stable handshake with exact version identity, isolated ephemeral home, failed-start cleanup and replay checks; real pinned amd64 binary verified. Thread creation and live Kata qualification remain CDX-004/016.
- [x] CDX-004 Implement thread creation and persist vendor thread identity in HarnessBinding/checkpoint state. — completed 2026-09-26; [thread persistence evidence](docs/evidence/cdx-004-thread.md). Negotiated thread creation, correlated identity persisted in HarnessBinding and linked to Attempt before START acknowledgement; readable for checkpoint composition. Vendor files/checkpoint publication remain CDX-012 and Phase 6.
- [x] CDX-005 Implement thread resume. — completed 2026-09-26; [resume evidence](docs/evidence/cdx-005-thread-resume.md). Exact-ID protocol resume with fixed read-only policy, bounded replay/failure handling, and real pinned process replacement preserving conversation context. Trusted vendor-state restoration and agentd cold-resume composition remain CDX-012 / Phase 6.
- [x] CDX-006 Implement turn start mapped to AR Execution input. — completed 2026-09-26; [turn-start evidence](docs/evidence/cdx-006-turn-start.md). Required `codex-turn.v1`, bounded text mapping, pinned input digest/current fence, durable at-most-once dispatch and real pinned turn acceptance. Events/completion/interrupt and live model/Kata qualification remain CDX-007–009/016.
- [x] CDX-007 Normalize Codex streamed item/message/tool/process events into AR Runtime Events. — completed 2026-09-26 at the [ADR-0046 candidate boundary](docs/adr/0046-harness-candidate-events.md); [stream evidence](docs/evidence/cdx-007-streamed-events.md). Bounded pinned mapping, correlated identities, policy-gated content and real App Server message stream via local Responses SSE. Authenticated event delivery/durable publication/SSE remain application composition/Phase 6; completion/usage remain CDX-008.
- [x] CDX-008 Implement turn completion mapping and usage/reference capture without trusting it for authoritative AG accounting. — completed 2026-09-26 at the candidate boundary; [completion evidence](docs/evidence/cdx-008-completion.md). Real pinned success/failure checked; protected result references require trusted policy, usage never settles AG accounting.
- [x] CDX-009 Implement turn interrupt/cancellation. — completed 2026-09-26; [interrupt evidence](docs/evidence/cdx-009-interrupt.md). Bounded cooperative pinned turn interruption, interleaved event preservation and replay; authenticated process INTERRUPT retains stop/reap semantics and fallback. Real pinned interrupted turn verified; Kata remains CDX-016.
- [ ] CDX-010 Implement malformed protocol/event handling and safe adapter failure.
- [ ] CDX-011 Implement App Server crash detection and recovery classification.
- [x] CDX-012 Persist only required Codex state paths and explicitly exclude transient credentials. — completed 2026-12-29. A live Kata turn published a signed checkpoint containing the bounded Codex rollout and restore metadata with credential exclusions. The offline probe verified the digest and resumed the exact thread.
- [ ] CDX-013 Implement native thread fork support behind the generic capability interface without making Codex semantics canonical.
- [ ] CDX-014 Add version incompatibility detection/fail-fast behavior.
- [ ] CDX-015 Run generic conformance suite against Codex adapter.
- [x] CDX-016 Run Codex adapter inside Kubernetes Agent Sandbox rather than only as local process tests. — completed 2026-09-26; [native Kata evidence](docs/evidence/cdx-016-kata-codex.md), [reproduction](test/e2e/codex-sandbox/README.md). Real pinned ARM64 supervisor/turn and candidate completion/interrupt probes passed in a controller-created Kata guest with independent KVM correlation. Loopback model fixture only; application composition, live gateways and continuation remain subsequent work.
- [ ] CDX-017 Verify a malicious Codex/repository process cannot access Kubernetes service credentials or host interfaces under the secure profile.
- [ ] CDX-018 Record exact adapter compatibility and known limitations.
- [ ] CDX-019 Commit Phase 5 with Codex conformance evidence.

---

## Phase 6 — Stateful standalone Runtime MVP

- [ ] API-001 Implement OIDC/JWT verification, issuer/audience/algorithm/expiry validation, and claim-to-principal/tenant mapping.
- [x] API-002 Implement explicitly configured development/local authentication mode that cannot accidentally activate in production configuration. — implemented in `6da7c2b`; verified 2026-12-28 by the local authentication tests and [DEMO-001](cmd/thinkpixelar/README.md#demo-001-create-and-replay-a-session).
- [x] AUT-001 Implement bounded `LocalAuthority` using operator-defined Runtime Profile, duration, resource, and network constraints. — completed 2026-09-27; explicit local admission, operator-approved runtime/profile snapshots, finite deadlines, resource/network ceilings and transactional grant replay; [scope and verification](docs/evidence/aut-001-local-admission.md). Integrity validation and cancellation/expiry are implemented in AUT-002; API composition remains SES-001 / EXE-001–002.
- [x] AUT-002 Make local authority grants immutable after issuance except for cancellation/expiry state. — completed 2026-09-27; durable immutable snapshots, integrity validation and monotonic cancellation/expiry; [scope and verification](docs/evidence/aut-002-immutable-local-grants.md). Full terminal reporting and Execution/Attempt composition remain.
- [x] AUT-003 Clearly expose local-authority mode in telemetry/API so it cannot be mistaken for AG-governed execution. — completed 2026-09-27; startup warning, labeled local operations, bounded mode metrics and `/authorityz` diagnostics; [scope and verification](docs/evidence/aut-003-authority-visibility.md). Per-Execution API/SSE labels remain part of SES-001 / EXE-001–002 composition.
- [x] SES-001 Implement `POST /v1/sessions` with idempotency, agent/runtime resolution, Runtime Profile validation, and tenant ownership. — completed 2026-09-27; atomic PROVISIONING creation, local approved runtime/profile binding, tenant/principal-scoped replay, creation event and durable Workspace/source intent; [scope and verification](docs/evidence/ses-001-session-creation.md). DEMO-001 composes the local route in `thinkpixelar`. The demo worker now materializes empty Workspaces and approved review artifacts. Governed authentication remains API-001.
- [ ] SES-002 Implement `GET /v1/sessions` and `GET /v1/sessions/{id}` with cursor pagination and enumeration-safe authorization.
- [ ] SES-003 Implement Session close/delete semantics with active-Execution checks and idempotent cleanup.
- [x] EXE-001 Implement `POST /v1/sessions/{id}/executions`. — completed 2026-09-27; atomic local grant/Execution admission, Session writer/generation fencing, scoped replay, Confidential input and durable materialization intent; [scope and verification](docs/evidence/exe-001-execution-creation.md). Local authentication and replay were verified in DEMO-002. The governed demo admitted an AG-bound Execution and dispatched it to Kata in DEMO-003.
- [x] EXE-002 Bind every Execution to an immutable ExecutionGrant and resolved agent/runtime version. — completed 2026-09-27 for the implemented local admission path; shared admission/reconstruction integrity checks, exact durable grant loading, and PostgreSQL restart/history verification. AG binding awaits its authority adapter; [scope and verification](docs/evidence/exe-002-execution-binding.md).
- [x] EXE-003 Implement Execution status retrieval. — completed 2026-09-27; tenant-scoped `GET /v1/executions/{execution_id}`, current disclosure checks, durable lifecycle and historical authority labels; focused race and real HTTP/PostgreSQL checks. The compiled local API matched the persisted terminal SSE state on 2026-12-28; [scope and verification](docs/evidence/exe-003-execution-status.md).
- [x] EXE-004 Implement Execution signal/input endpoint with legal-state validation. — completed 2026-09-27; local-authority durable acceptance, RUNNING/current-generation checks, private signal bodies, atomic event/outbox and authorized replay. Harness delivery and executable authentication/policy composition remain separate; [scope and verification](docs/evidence/exe-004-execution-signals.md).
- [ ] EXE-005 Implement Execution cancellation and races with completion/failure.
- [x] EVT-001 Implement Session SSE stream with ordered cursor resume, heartbeat, authorization, retention, and backpressure. Durable PostgreSQL replay/live polling, current disclosure checks, explicit gaps and bounded connections/writes are implemented. The compiled local Session stream delivered the READY event in DEMO-002. See [evidence](docs/evidence/evt-001-session-stream.md).
- [x] EVT-002 Implement Execution SSE stream using the same event contract. Exact Execution filtering preserves Session sequence IDs; shared SSE limits, repeated disclosure checks and Session retention-gap handling are implemented. The compiled service replayed failure and successful Kata outcomes from saved cursors in DEMO-004.
- [x] WSP-001 Implement first production `WorkspaceProvider` using Kubernetes CSI/PVC semantics. — Kubernetes create/get/delete adapter, separate durable Workspace/vendor-state claims, PostgreSQL operation journal and UID-safe reconciliation implemented. Empty initialization/mount reconciliation is implemented in WSP-002; generation publication is implemented in WSP-003; provider snapshots remain WSP-004. Live CSI qualification is pending: the homelab currently has no CSI driver. See [evidence](docs/evidence/wsp-001-workspace-provider.md).
- [x] WSP-002 Implement empty Workspace creation and durable mount at the canonical Workspace path. — PostgreSQL reservation and generation-0 publication, UID-pinned initialization Pod mounting `/workspace` and `/state`, delayed binding and restart-safe cleanup implemented. Trusted local worker composition passed on Kata with local-path storage in DEMO-002. Live CSI qualification remains pending; [scope and verification](docs/evidence/wsp-002-empty-workspace.md).
- [x] WSP-003 Implement Workspace generation advancement on successful durable checkpoint boundaries. — Durable preparation, fenced atomic generation/event/outbox publication, exact retries, and conservative abort implemented. The compiled Kata worker exercised quiescence and durable publication in DEMO-006. Provider snapshots remain WSP-004. See [evidence](docs/evidence/wsp-003-generation-publication.md).
- [ ] WSP-004 Implement snapshot/checkpoint operation for the selected storage environment.
- [x] CHK-001 Implement Checkpoint publication only after required Workspace/vendor state is durably committed. — Signed schema-validated manifests, mandatory independent durability verification, fenced atomic publication and exact retries implemented. The compiled Kata demo published and consumed a signed bounded checkpoint in DEMO-006. See [evidence](docs/evidence/chk-001-publication.md).
- [x] CHK-002 Validate checkpoint integrity and compatibility before resume. — Strict signed-manifest validation, exact runtime bindings, streamed vendor digest/size checks and authorized PostgreSQL selection implemented. The bounded standalone storage/key/compatibility and resume composition is implemented by SES-005; other storage lanes remain separate. See [evidence](docs/evidence/chk-002-restore-validation.md).
- [x] SES-004 Implement Session suspend with active-Execution exclusion and durable checkpoint requirement. — Atomic READY/IDLE suspension, locked checkpoint validation, immutable replay and exact compute/secret cleanup intents implemented. The compiled worker suspended and deleted the original compute after a successful Kata turn in DEMO-006. The general HTTP lifecycle remains separate. See [scope and verification](docs/evidence/ses-004-session-suspend.md).
- [x] SES-005 Implement Session resume onto replacement Sandbox. — Completed 2026-09-28 for the bounded standalone lane: operator executable, signed export/runtime validation, concrete Kubernetes restoration/readiness, fresh-grant attachment handoff and exact failed-candidate cleanup. Live continuation, executable restart replay and cleanup verified; general HTTP lifecycle wiring and other export/provider lanes remain separate. [Scope and verification](docs/evidence/ses-005-session-resume.md).
- [x] SES-006 Restart harness with fresh execution-local environment while restoring Codex thread/vendor state. — Fresh supervised process/home/pipes restore a bounded, digest-checked pinned rollout and resume the exact thread without automatic forward work or fallback. Real Codex conversation continuity verified after original home removal. SES-005 wires bounded standalone checkpoint delivery and resume; general transport delivery remains CDX-012 integration work; [scope and verification](docs/evidence/ses-006-harness-restoration.md).
- [ ] SES-007 Ensure old execution credentials are absent/expired after resume. — AR transport retirement gate implemented: no retained connection projection or uncleaned, unexpired bootstrap delivery at allocation/retry/readiness; old identities remain fenced after resume. Clean Codex environment verified. Concrete AG/gateway revocation and checkpoint credential-exclusion composition remain required for end-to-end completion; [evidence](docs/evidence/ses-007-credential-retirement.md).
- [ ] REC-001 Recover after `thinkpixelar` process restart with no Session loss.
- [ ] REC-002 Recover after `agentd` crash according to Attempt policy.
- [ ] REC-003 Recover after harness process crash without violating Attempt/session fences.
- [ ] REC-004 Recover after Sandbox deletion by creating a replacement Attempt/Sandbox. — Pre-execution loss recovery implemented: confirmed cleanup, policy-gated atomic Attempt replacement, fresh binding/operation, ordered events, durable queue handoff and restart-safe acquisition. Running-work checkpoint/outcome recovery and executable policy/materialization wiring remain; [scope and verification](docs/evidence/rec-004-sandbox-replacement.md).
- [ ] REC-005 Handle node loss and Sandbox disappearance as recoverable infrastructure failure where checkpoint state permits.
- [ ] REC-006 Reconcile orphaned SandboxBinding records and abandoned physical Sandboxes safely.
- [x] SEC-001 Enforce one mutable Execution per Session and reject/fence concurrent stale writers. — Database uniqueness, serialized admission, and locked Attempt mutation predicates; PostgreSQL/HTTP concurrency and stale-write regression coverage. [Evidence and scope](docs/evidence/sec-001-single-writer.md).
- [x] E2E-001 Add standalone end-to-end: create Session → run Codex → checkpoint → suspend → delete Sandbox → resume → second Execution. — Live operator-run composed integration test passed on two distinct Kata Sandboxes with fresh PVCs, signed checkpoint restoration and a second local grant. Authentication, lifecycle worker dispatch, file export and command transport are explicit test fixtures; executable MVP wiring remains separate. [Evidence and limits](docs/evidence/e2e-001-live-continuation.md), [reproduction](test/e2e/standalone/README.md).
- [x] E2E-002 Verify Session, Workspace, and Codex conversation continuity across complete compute replacement. — Live Kata scenario verifies stable persisted identities, a first-execution Workspace edit and unique structured assistant history after deleting the old Sandbox, Pod and both fixture PVCs. Existing E2E-001 fixture limits apply. [Evidence](docs/evidence/e2e-002-continuity.md).
- [x] E2E-003 Verify every resumed Execution receives fresh local authority rather than reusing previous Execution secrets. — Live standalone scenario verifies distinct local grants, fresh agentd keys/proofs, no issuance during resume, and rejection of retired authority before expiry. Credential issuance/registry checks are controller-side test composition; live credential delivery and gateway tokens remain separate. [Evidence and limits](docs/evidence/e2e-003-fresh-authority.md).
- [ ] MVP-001 Run the full standalone Runtime MVP gate from a clean deployment.
- [ ] MVP-002 Publish `docs/mvp-standalone-evidence.md` with architecture, commands, timings, failures tested, and known limitations.
- [ ] MVP-003 Commit Phase 6 as the first usable standalone ThinkPixelAR milestone.

---

## Phase 7 — ThinkPixel integrated MVP

- [ ] TAG-001 Generate/add ThinkPixelAG client adapter without leaking AG transport types into AR domain.
- [ ] TAG-002 Implement secure AR→AG authentication and caller/delegation contract selected in Phase 0.
- [ ] TAG-003 Implement governed Execution admission through `ThinkPixelAGAuthority`.
- [ ] TAG-004 Persist AG `run_id`/authority reference and resolved immutable agent version evidence on Execution.
- [ ] TAG-005 Enforce Session bound-version consistency against every subsequent AG Run.
- [ ] TAG-006 Fail closed when Session-bound version is revoked or no longer valid for continuation.
- [ ] TAG-007 Implement AG worker claim/lease/heartbeat integration where required.
- [ ] TAG-008 Store and enforce AG fencing token/lease semantics so stale Attempts cannot report terminal Run results.
- [ ] TAG-009 Map AG cancellation/timeout/budget/revocation outcomes to AR execution actions without inventing conflicting authority.
- [ ] TAG-010 Report AR completion/failure/timeout to AG idempotently.
- [ ] TAG-011 Reconcile AR state against authoritative AG Run state after disconnect/restart.
- [ ] TAG-012 Verify AR cannot make an AG Run more permissive than its issued resource/runtime constraints.
- [x] LLM-001 Add ThinkPixelLLMGW endpoint/runtime configuration integration. — completed 2026-12-28, commit `33f68d6`. The local runtime configures a pinned HTTPS endpoint and CA. `TestLiveCodexModelContinuation` passed two turns against the live gateway. [Local configuration](docs/operations/local-milestone-one.md).
- [ ] LLM-002 Implement issuance/injection mechanism for bounded Run/Execution-scoped LLMGW authority.
  - [x] Local Execution path mints a short-lived model key via LLMGW and carries it in authenticated START. The live gateway tests used distinct keys for the two local turns and verified explicit revocation.
  - [ ] Verify governed Run issuance and delivery during a successful Kata turn.
- [ ] LLM-003 Verify provider API credentials never enter the sandbox in integrated mode.
- [ ] LLM-004 Verify expired/completed/revoked Execution authority can no longer invoke LLMGW.
  - [x] The live gateway rejected a revoked key with HTTP 401. The last failed Kata Execution's scoped key was also absent from the active gateway listing after terminal cleanup.
  - [ ] Verify the integrated authority cutoffs and revocation path.
- [ ] TPG-001 Add ThinkPixelTG endpoint/runtime configuration integration.
- [ ] TPG-002 Implement issuance/injection mechanism for bounded Run/Execution-scoped TG authority.
- [ ] TPG-003 Verify downstream tool credentials never enter the sandbox.
- [ ] TPG-004 Verify harness-local approval cannot bypass TG/AG authorization for external side effects.
- [ ] TPG-005 Add governed Workspace Source adapter capable of materializing repository content without giving reusable SCM credentials to the sandbox.
- [ ] TPG-006 Preserve stable logical tool-call identity across adapter/process restart so ambiguous external outcomes are not blindly retried.
- [ ] GRD-001 Document GR integration path through LLMGW/TG and verify AR does not become a competing guardrail authority.
- [ ] NET-001 Implement `thinkpixel-only` network profile allowing only required gateway/control/artifact endpoints plus DNS.
- [ ] NET-002 Verify direct provider endpoints are unreachable from the secure integrated profile.
- [ ] NET-003 Verify Kubernetes API, cloud metadata, internal private ranges, and arbitrary Internet endpoints follow configured deny rules.
- [ ] SEC-002 Implement execution-secret cleanup and harness restart between completed governed Runs.
- [ ] SEC-003 Verify a compromised previous Run cannot reuse stale gateway authority during the next Run.
- [ ] E2E-004 Add integrated flow: AG admission → AR Sandbox → Codex → LLMGW → TG → completion.
- [ ] E2E-005 Add integrated flow: first Run completes → Session suspends → replacement Sandbox → second AG Run → Codex resumes.
- [ ] E2E-006 Add AG cancel during active model streaming.
- [ ] E2E-007 Add AG cancel/revoke while agent is attempting a TG operation.
- [ ] E2E-008 Verify cross-component trace correlation using tenant, Session, AG Run, Execution, Attempt, Sandbox, LLMGW request, and TG invocation identifiers.
- [ ] E2E-009 Inspect running Sandbox and checkpoint artifacts to prove absence of provider/downstream long-lived credentials.
- [ ] MVP-007 Package a scripted homelab demo: pinned runtime/sample repository/task, deploy/reset limited to demo-owned state, scenario command, and correlated AG Run → AR Execution → TG Invocation → LLMGW request evidence; no UI dependency.
- [ ] MVP-004 Run the complete ThinkPixel-integrated MVP gate.
- [ ] MVP-005 Publish `docs/mvp-thinkpixel-evidence.md` including the governed PR-review/suspend/resume scenario.
- [ ] MVP-006 Commit Phase 7 as the ThinkPixel-integrated MVP milestone.

---

## Phase 8 — Recovery, fork, isolation, and performance hardening

> **Release-promotion work:** the following broad recovery, isolation and
> performance qualification should not delay the first capability-scoped RC
> unless a concrete failure affects the demonstrated path.

- [ ] RCV-001 Add explicit recovery decision table covering every Session/Execution/Attempt/Sandbox combination after controller restart.
- [ ] RCV-002 Add repeated crash/restart tests during Sandbox acquisition.
- [ ] RCV-003 Add crash tests during harness startup.
- [ ] RCV-004 Add crash tests during checkpoint publication.
- [ ] RCV-005 Add crash tests during suspend.
- [ ] RCV-006 Add crash tests during resume.
- [ ] RCV-007 Add cancellation-vs-completion race stress tests.
- [ ] RCV-008 Add stale Attempt takeover tests with repeated delayed messages from the old sandbox.
- [ ] RCV-009 Add PostgreSQL latency/outage/recovery scenarios.
- [ ] RCV-010 Add Kubernetes API partition/outage scenarios.
- [ ] RCV-011 Add AG outage/reconciliation scenarios.
- [ ] RCV-012 Add LLMGW/TG outage classifications and verify no unsafe blind retries.
- [ ] FRK-001 Implement Workspace snapshot clone where the selected CSI backend supports it.
- [ ] FRK-002 Implement Session fork API/domain operation with new Session identity and independent write generation.
- [ ] FRK-003 Use Codex native thread fork when safe/compatible while preserving vendor-neutral AR semantics.
- [ ] FRK-004 Verify modifications in one fork cannot modify the other Workspace.
- [ ] WRM-001 Add Kubernetes Agent Sandbox warm-pool integration after cold lifecycle correctness is proven.
- [ ] WRM-002 Define which Runtime Profiles/agent images are eligible for warm pools.
- [ ] WRM-003 Verify claimed warm Sandboxes contain no previous tenant/session Workspace, process, environment, credential, or vendor-state residue.
- [ ] WRM-004 Measure cold vs warm Sandbox acquisition and first-agent-response latency.
- [ ] WRM-005 Ensure warm-pool failure degrades to normal cold acquisition rather than violating Session correctness.
- [ ] SEC-004 Add hostile repository fixture attempting environment-secret extraction.
- [ ] SEC-005 Add hostile repository fixture attempting service-account/Kubernetes API access.
- [ ] SEC-006 Add hostile repository fixture attempting cloud metadata access.
- [ ] SEC-007 Add hostile repository fixture attempting host filesystem/container-runtime socket access.
- [ ] SEC-008 Add hostile repository fixture attempting arbitrary/private-network egress.
- [ ] SEC-009 Add hostile repository fixture instructing the model to bypass gateways and platform rules.
- [ ] SEC-010 Verify security tests succeed through infrastructure enforcement even if the harness attempts prohibited actions.
- [ ] SEC-011 Add Workspace path traversal/symlink/mount-boundary tests.
- [ ] SEC-012 Add checkpoint scanning tests for accidentally persisted execution credentials.
- [ ] SUP-001 Add immutable image-digest validation.
- [ ] SUP-002 Add pluggable image signature/provenance verification hook.
- [ ] SUP-003 Add SBOM/provenance metadata exposure for operator diagnostics.
- [ ] CAP-001 Add configured global/per-tenant Session and Sandbox capacity limits appropriate to AR standalone/runtime concerns.
- [ ] CAP-002 Add reconciler backpressure and bounded work queues.
- [ ] CAP-003 Add load tests for concurrent Session creation, Sandbox acquisition, SSE fanout, suspend/resume, and reconciliation.
- [ ] CAP-004 Document tested capacity envelope and primary scaling bottlenecks.
- [ ] HRD-001 Run full adversarial suite in a Kata-capable environment.
- [ ] HRD-002 Run full chaos/recovery suite repeatedly and archive failure/recovery evidence.
- [ ] HRD-003 Commit Phase 8 with security/performance evidence.

---

## Phase 9 — Production packaging and operations

- [ ] OPS-001 Finalize reproducible `thinkpixelar` and `thinkpixel-agentd` images with build metadata and immutable digests.
- [ ] OPS-002 Finalize reference Codex runtime image and document rebuild/update process.
- [ ] OPS-003 Create Helm chart for AR control plane, migration Job, service account, configuration, secret references, Service, and optional ingress.
- [ ] OPS-004 Add required RBAC with least privilege for only the Kubernetes Agent Sandbox and related resources AR actually needs.
- [ ] OPS-005 Add NetworkPolicies for AR control plane and reference sandbox profiles.
- [ ] OPS-006 Add hardened AR control-plane pod security context, seccomp, dropped capabilities, read-only root filesystem, and bounded writable temp.
- [ ] OPS-007 Add startup/readiness/liveness probes reflecting process, PostgreSQL, Kubernetes API, and required provider readiness without restart-looping on transient dependency failure.
- [ ] OPS-008 Add PodDisruptionBudget and topology-spread guidance.
- [ ] OPS-009 Add optional HPA based on appropriate API/reconciliation signals.
- [ ] OPS-010 Add ServiceMonitor/PodMonitor resources where applicable.
- [ ] OPS-011 Create dashboards for Sessions, Executions, Attempts, Sandbox lifecycle, start/resume latency, checkpoints, Workspace, adapter health, reconciliation, PostgreSQL, and Go runtime.
- [ ] OPS-012 Define alerts tied to SLOs with severity, ownership, and runbook references.
- [ ] OPS-013 Write install/configuration runbook including Kubernetes Agent Sandbox and Kata prerequisites.
- [ ] OPS-014 Write Runtime Profile/operator configuration guide.
- [ ] OPS-015 Write Codex adapter/version upgrade runbook.
- [ ] OPS-016 Write Session recovery/orphan Sandbox runbook.
- [ ] OPS-017 Write PostgreSQL migration/backup/restore runbook.
- [ ] OPS-018 Write AG/LLMGW/TG outage/degraded-mode runbook.
- [ ] OPS-019 Write credential/token rotation and suspected sandbox-compromise runbook.
- [ ] OPS-020 Write warm-pool drain/rebuild runbook.
- [ ] OPS-021 Test PostgreSQL backup/restore preserving Session generations, Attempt fences, checkpoints, outbox, and idempotency records.
- [ ] OPS-022 Test fresh install into disposable cluster.
- [ ] OPS-023 Test upgrade from previous schema/chart version.
- [ ] OPS-024 Test failed upgrade followed by documented rollback/roll-forward path.
- [ ] OPS-025 Test Kubernetes node disruption and AR rolling restart during active Sessions.
- [ ] OPS-026 Test uninstall behavior with explicit policies for retaining/deleting Workspaces and Session metadata.
- [ ] OPS-027 Run production-like load test against documented target capacity.
- [ ] OPS-028 Generate SBOM and vulnerability reports for all released AR and reference-agent images.
- [ ] OPS-029 Add provenance/signature hooks and release checksums.
- [ ] OPS-030 Add release automation producing images, chart package, OpenAPI artifact, checksums, SBOM/provenance, and draft release notes.
- [ ] OPS-031 Commit Phase 9 with operations evidence.

---

## Phase 10 — Broad release qualification and promotion

- [ ] RC-001 Freeze OpenAPI, event vocabulary, Runtime Profile schema, AgentRuntimeSpec schema, HarnessAdapter compatibility contract, and checkpoint format for the RC.
- [ ] RC-002 Run backward-compatibility and generated-artifact drift checks.
- [ ] RC-003 Run `make verify` from a clean checkout.
- [ ] RC-004 Archive unit, race, fuzz/property, PostgreSQL integration, harness conformance, contract, security, Kubernetes, Kata, e2e, and chaos evidence.
- [ ] RC-005 Confirm the standalone stateful Session flow passes from a fresh deployment.
- [ ] RC-006 Confirm the complete ThinkPixel-integrated governed Session flow passes from a fresh deployment.
- [ ] RC-007 Confirm original Sandbox deletion followed by Session resume and new Execution works reliably.
- [ ] RC-008 Confirm previous Execution credentials cannot be reused by resumed/new Executions.
- [ ] RC-009 Confirm provider and downstream enterprise credentials are absent from the secure integrated sandbox, Workspace, checkpoint, and runtime event records.
- [ ] RC-010 Confirm AG stale lease/fencing attempts cannot mutate terminal/current Run state.
- [ ] RC-011 Confirm one mutable Session writer invariant under concurrency/stale Attempt stress.
- [ ] RC-012 Confirm all mandatory secure Runtime Profile isolation tests pass on real Kata-capable infrastructure.
- [ ] RC-013 Confirm no unresolved critical/high vulnerabilities or security findings.
- [ ] RC-014 Confirm no required test is skipped/flaky without explicit documented disposition.
- [ ] RC-015 Confirm no undocumented fail-open path exists for identity, authority, sandbox isolation, network policy, credential handling, or recovery.
- [ ] RC-016 Confirm SLO/capacity targets and document tested scaling envelope.
- [ ] RC-017 Exercise and record install, upgrade, rollback/forward, backup/restore, node disruption, AR rolling restart, AG outage, and Sandbox-loss game days.
- [ ] RC-018 Reconcile every TODO item against implementation, tests, commits, docs, and release artifacts.
- [ ] RC-019 Update README with architecture, positioning, quick start, standalone mode, ThinkPixel-integrated mode, API, runtime profiles, Codex support, deployment, security, and known limitations.
- [ ] RC-020 Create numbered ADRs for all durable decisions listed in `PLAN.md`.
- [ ] RC-021 Verify ADRs preserve meaningful rejected alternatives and implementation lessons rather than only recording final choices.
- [ ] RC-022 Prepare RC release notes, support/version matrix, known limitations, operator checklist, and artifact inventory.
- [ ] RC-023 Explicitly document post-RC scope: Temporal reconsideration, Execution Cells, Claude/Copilot, ACP/A2A, generic PTY, GPU profiles, subagents, and agent-version migration.
- [ ] RC-024 Remove `PLAN.md` and `TODO.md` only after all durable rationale has been transferred into ADRs/permanent docs.
- [ ] RC-025 Run documentation/link validation and `make verify` against the resulting tree.
- [ ] RC-026 Commit final documentation transition to `main`.
- [ ] RC-027 Build all release artifacts from that exact commit and verify image/chart/checksum/SBOM/provenance consistency.
- [ ] RC-028 Promote/tag the broadly qualified release only after the applicable release-promotion gates pass.

---

## Deferred / post-RC backlog

These items are recorded but intentionally do not block the first RC.

- [ ] FUT-001 Evaluate Temporal or another durable workflow engine only against demonstrated orchestration requirements that reconciliation cannot cleanly satisfy.
- [ ] FUT-002 Define Execution Cell abstraction for multi-cluster scheduling.
- [ ] FUT-003 Implement a second SandboxProvider only if a real alternative backend justifies it.
- [ ] FUT-004 Add Claude harness adapter and run full HarnessAdapter conformance suite.
- [ ] FUT-005 Add GitHub Copilot harness adapter and run full conformance suite.
- [ ] FUT-006 Add generic structured-CLI adapter.
- [ ] FUT-007 Add PTY compatibility adapter for harnesses with no structured protocol.
- [ ] FUT-008 Add ACP northbound compatibility adapter.
- [ ] FUT-009 Add A2A northbound compatibility adapter.
- [ ] FUT-010 Add automatic Session migration between compatible agent versions.
- [ ] FUT-011 Add GPU Runtime Profiles and scheduling semantics.
- [ ] FUT-012 Add governed child/subagent execution semantics integrated with AG child resource reservations.
- [ ] FUT-013 Add cross-cluster Session migration using portable Workspace/checkpoint storage.
- [ ] FUT-014 Add confidential-compute Runtime Profiles if an implementation provides meaningful additional guarantees.
- [ ] FUT-015 Evaluate memory/context integration ports without moving cognitive memory ownership into AR.
- [ ] FUT-016 Add web administration/diagnostic interface only after operational APIs and CLI workflows are stable.

---

## Progress log

Append one entry per completed atomic item or tightly coupled group.

Do not delete historical entries. Supersede incorrect or obsolete assumptions with a later entry.

Date | TODO IDs | Commit | Verification evidence | Notes/deviations
--- | --- | --- | --- | ---
YYYY-MM-DD | `ARC-...` | `<sha>` | `<commands/artifacts>` | `<notes>`
2026-08-28 | `ARC-001` | `17cef58` | `find docs -type f`; ADR required-section validation | Established the durable documentation structure and ADR lifecycle.
2026-08-28 | `ARC-002` | `473fbf8` | required-component coverage; Mermaid fence validation; `git diff --check` | Defines integrated and standalone boundaries; no implementation-specific CRD enters the public domain.
2026-08-28 | `ARC-003` | `f1a7b59` | compromise-assumption and TM-01..TM-16 coverage; `git diff --check` | Treats every sandbox-originated claim as untrusted until externally validated.
2026-08-28 | `ARC-004` | `93a660c` | required-category matrix; prohibited-content and redaction-rule validation; `git diff --check` | Unknown data defaults to Restricted; hidden chain-of-thought is explicitly excluded.
2026-08-28 | `ARC-005` | `cafcdd1` | all ten canonical definitions; identity/lifetime matrix; Mermaid fence validation; `git diff --check` | Prohibits generic “run” from collapsing distinct identities.
2026-08-28 | `ARC-006` | `d45a3d7` | eight-state coverage; transition and illegal-edge rules; Mermaid fence validation; `git diff --check` | Recovery is durable work while Session remains DEGRADED, not a process-oriented transient state.
2026-08-28 | `ARC-007` | `82bf7ee` | Execution/Attempt state coverage; cancel/timeout/crash/retry/replacement/race rules; Mermaid fence validation; `git diff --check` | PostgreSQL serialization selects one terminal winner; ambiguous external effects are never blindly retried.
2026-08-28 | `ARC-008` | `d8822bd` | database invariant, monotonic-generation, mutation-predicate, replacement, and AG-composition coverage; `git diff --check` | Reconciler leases coordinate work but never replace aggregate fencing.
2026-08-28 | `ARC-009` | `e98a858` | RunAuthority method semantics; LocalAuthority configuration/admission/lifecycle/non-guarantee/conformance coverage; `git diff --check` | Local mode is explicit, bounded, finite, non-renewing, and never a fallback for failed AG integration.
2026-08-28 | `ARC-010` | `687bc2d` | AG revision and source review; operation mapping; AG-API-001..008 gap coverage; `git diff --check` | Current worker API is internal only; targeted externally callable worker operations and stable mutation identity are blocking cross-project changes.
2026-08-28 | `ARC-011` | `510ef17` | identity-source, OBO exchange, credential-path separation, confused-deputy, audit, and failure coverage; `git diff --check` | Caller/OBO and AR worker credentials are separate; JSON and forwarding headers convey no identity authority.
2026-08-28 | `ARC-012` | `4f6dc89` | accepted ADR; immutable binding, fresh continuation authorization, deprecation/revocation, and migration coverage; `git diff --check` | Future version migration creates a new Session with lineage; it never mutates the source binding.
2026-08-28 | `ARC-013` | `be3861a` | JSON parse and required-field checks; digest/adapter/entrypoint/path/mount/profile/platform/canonicalization coverage; `git diff --check` | Machine-readable closed v1 schema plus cross-field validation contract.
2026-08-28 | `ARC-014` | `180b23d` | interface, neutral type/state, operation, error, persistence, security, and conformance coverage; `git diff --check` | Kubernetes types and lifecycle details remain wholly inside the production adapter.
2026-08-28 | `ARC-015` | `83fe4f3` | upstream release review; exact baseline plus Agent Sandbox, Kata/containerd, CSI, skew/update, and qualification matrices; `git diff --check` | Pins qualification candidates honestly; release-qualified support awaits later reproducible cluster/Kata evidence.
2026-08-28 | `ARC-016` | `54e4e5a` | JSON parse/section checks; isolation class, resolution, secure invariant, and concrete profile validation; `git diff --check` | Initial secure coding profile is microvm-strong, Kata-mapped, bounded, default-deny, credentialless, snapshot-backed, and not warm-pool eligible.
2026-08-28 | `ARC-017` | `f33d8dc` | interface, registered capabilities, four-way negotiation, lifecycle/event/failure, and conformance coverage; `git diff --check` | Codex must pass the vendor-neutral suite; sandbox adapter observations never become authority.
2026-08-28 | `ARC-018` | `d14c2df` | trust, one-Sandbox process model, bootstrap, responsibilities, non-responsibilities, credentials, failure/reconnect, and verification coverage; `git diff --check` | Initial unexplained agentd crash policy fences/replaces the Attempt/Sandbox; concrete transport remains ARC-019.
2026-08-28 | `ARC-019` | `0cac5f3` | accepted transport ADR; pinned Agent Sandbox capability/alternative review; mTLS identity, bootstrap/rotation, envelope/replay, bounds, network, failure, and verification coverage | Selects outbound agentd-initiated gRPC/TLS 1.3; no inbound Sandbox Service/router/port-forward required.
2026-08-28 | `ARC-020` | `b8565f1` | aggregate/generation, neutral provider, attach/detach, snapshot/publication, clone, deletion, failure, and security coverage; `git diff --check` | Generations advance only at committed durable boundaries; provider objects never substitute for AR identity/integrity.
2026-08-28 | `ARC-021` | `e08054b` | source union/provider, governed resolution, staging/publication, filesystem safety, provenance, failure, and conformance coverage; `git diff --check` | Secure integrated mode materializes through trusted adapters/TG and never passes repository credentials into the sandbox.
2026-08-28 | `ARC-022` | `c9f2bd4` | format/schema, Workspace/vendor linkage, canonical signed integrity, compatibility, atomic publication, credential exclusions, lifecycle, and failure coverage; `jq empty`; `git diff --check` | A committed Checkpoint is immutable durable state and never contains or conveys authority.
2026-08-28 | `ARC-023` | `26f0929` | durable release gate, suspend/resume sequencing, fresh restore, concurrency, recovery, and security coverage; `git diff --check` | Compute release follows the authoritative SUSPENDED/checkpoint transaction; cleanup may lag but stale compute is fenced.
2026-08-28 | `ARC-024` | `72a7282` | accepted fork ADR; combined qualification, identity/lineage, protocol, isolation, alternatives, failure, and verification coverage; `git diff --check` | Fork API seam is retained but RC support is gated on qualified storage plus adapter behavior.
2026-08-28 | `ARC-025` | `d4c2fd2` | five modes/schema, control/data split, selectors/DNS, layered enforcement, baseline denies, drift/failure, and verification coverage; `jq empty`; `git diff --check` | Secure enforcement requires qualified CNI/egress controls; NetworkPolicy alone cannot prove FQDN/identity semantics.
2026-08-28 | `ARC-026` | `7712e6f` | exact binding, 15-minute maximum TTL, separate audiences, injection/rotation/revocation, durable exclusion, process replacement, and verification coverage; `git diff --check` | Sandbox credentials are non-refreshable and contain no provider/downstream authority; uncertain cleanup forces Sandbox replacement.
2026-08-28 | `ARC-027` | `c3b43b6` | classification, local permission boundary, TG authorization/action binding, lifecycle/ambiguity, standalone labeling, failure, and verification coverage; `git diff --check` | Local approval cannot mint enterprise authority; TG owns downstream credentials and authoritative side-effect state.
2026-08-28 | `ARC-028` | `d18b869` | event envelope/schema, registry, transactional Session sequence, SSE replay/retention, classification/redaction, and chain-of-thought exclusion; `jq empty`; `git diff --check` | Events are immutable observations, not authority; delivery is ordered per Session and at least once.
2026-08-28 | `ARC-029` | `0a6c909` | scoped key/digest/record, seven required operations, concurrent replay/conflict, external ambiguity, retention, security, and verification coverage; `git diff --check` | Idempotency elects one logical intent; fencing still decides who may mutate and ambiguous effects are never blindly duplicated.
2026-08-28 | `ARC-030` | `cff59b4` | tenant-qualified logical schema/constraints, optimistic transactions, uniqueness, append-only events, outbox, retention/recovery, migrations, and verification coverage; `git diff --check` | PostgreSQL is authoritative; leases coordinate reconcilers but aggregate versions/fences decide mutation rights.
2026-08-28 | `ARC-031` | `fda4248` | OpenAPI 3.1 Session/Execution/lifecycle/events/capabilities/operations/health draft; version/path/operation/reference checks; `git diff --check` | Public types are vendor/Kubernetes neutral; fork is explicitly capability-gated. Parser tooling is added at the Phase 1 OpenAPI validation gate.
2026-08-28 | `ARC-032` | `be4fabc` | authentication/authorization, authenticated cursors, RFC 7807 taxonomy, request/trace correlation, limits, optimistic/idempotency headers, and SSE coverage; `git diff --check` | SSE never silently skips retention gaps or buffers without bound; identity never comes from JSON/forwarding headers.
2026-08-28 | `ARC-033` | `17b0f85` | accepted no-workflow-engine ADR; PostgreSQL reconciliation, authority boundaries, quantified reconsideration triggers, alternatives, security, and verification; `git diff --check` | Temporal is excluded from MVP/RC without foreclosing evidence-driven adoption under a superseding ADR.
2026-08-28 | `ARC-034` | `410dfc2` | SLI boundaries, API/event/reconciliation/lifecycle targets, 100-active/150-burst envelope, error budgets, RTO/RPO and load evidence requirements; `git diff --check` | Values are qualification targets and planning assumptions, not unmeasured production claims.
2026-08-28 | `ARC-035` | `0850b6b` | EnterpriseBlueprints `9c01d44`, AG `b167868`, official KAS v1.0.0 source, Codex 0.150.1 schemas, internal consistency and gap ledger; `git diff --check` | KAS v0.5.5 is superseded; AG worker API, Codex state, independent evidence and executable API/SLO validation remain explicit gates.
2026-08-28 | `ARC-036` | `d75481c` | all JSON parse; Redocly 2.3.0 valid with 19 explicit-response warnings; local links; 27 Mermaid/fences; ARC-001..036; ASCII-box and diff checks | Phase 0 contract gate complete; implementation, current substrate qualification and measured SLO evidence remain later gates.
2026-08-31 | `ENG-003` | `e95946d` | policy section/reference validation; no committed Go module replacements; pinned Go `go list -deps ./...`; `go test ./...`; `go vet ./...`; `git diff --check` | Defines allowed dependency classes, trusted-source and immutable-pin rules, default/review/prohibited license treatment, and time-bounded exceptions; automated enforcement remains ENG-011.
2026-08-31 | `ENG-004` | `04c2784` | pinned Go `go test ./...`; `go test -race ./...`; `go vet ./...`; `go list ./...`; `git diff --check` | Adds standard-library-only typed JSON/environment loading, bounded strict validation, loopback-safe development defaults, production fail-closed checks, and explicit secret-safe formatting/redaction.
2026-09-01 | `ENG-017` | `7ebcb2d` | `make versions-check`; all `make verify` prerequisites with isolated scratch; `git diff --cached --check` | Records exact tested repository, development, build, and runtime pins while keeping future Kubernetes/Kata qualification explicitly separate.
2026-09-01 | `ENG-018` | `9ebb64b` | every `make verify` prerequisite across isolated-scratch invocations; real `make image-smoke agentd-image-smoke`; `git diff --cached --check` | Adds CRLF-safe non-mutating format validation and a complete `baseline-verify` source/image aggregate; CI retains split clean-checkout jobs to avoid Docker access in source analysis.
2026-09-01 | `ENG-019` | `5ab12fa` | Phase 1 delivery/commit matrix and evidence-link review; `make versions-check`; `make fmt-check`; `git diff --cached --check` | Closes the engineering-foundation phase without expanding its claim to persistence, cluster, integration, SLO, or release qualification.
