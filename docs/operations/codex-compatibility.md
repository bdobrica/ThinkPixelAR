# Codex App Server demo compatibility

The selected baseline is **Codex CLI/App Server 0.180.0**, adapter kind
`codex-app-server`. Source pins are in
`internal/adapters/harness/codex/compatibility.go`; decisions are in
[ADR-0047](../adr/0047-codex-app-server-version-pin.md).

| Component | Pin / support boundary |
| --- | --- |
| CLI and bundled App Server | Exact `0.180.0`. |
| Linux amd64 executable | `x86_64-unknown-linux-musl`, SHA-256 `046cfe6da4cb02263537141873d63f8a7b457062aabc4a47d99a08c37ccec51b`. |
| Linux ARM64 executable | `aarch64-unknown-linux-musl`, SHA-256 `d18547f82cd1c96d6610efd397cf313a64da3803bc2ee037fe20002ff65d624e`. |
| Stable schema export | 335 JSON files, SHA-256 `00a7d1e78871509b605639efc9b52a2d88fff93179cdaa03180399ccb563aa7d`. Hash sorted relative paths, a NUL separator, and original bytes for each `.json` file. |
| Transport | Child stdio, newline-delimited JSON requests/responses/notifications. No remote listener. |
| Initialization | `initialize`, `initialized`; `experimentalApi: false`. |
| Thread creation | `thread/start` and matching `thread/started`; checked with a real pinned amd64 executable under the supervisor. Earlier PostgreSQL persistence evidence is in CDX-004. |
| Thread resume | `thread/resume` by exact ID from pre-restored state; local pinned amd64 process replacement preserves conversation context. [Evidence and limits](../evidence/cdx-005-thread-resume.md). |
| Turn start | `turn/start` maps bounded AR Execution text to the current thread; real pinned amd64 acceptance tested with a loopback model fixture. |
| Stream normalization | `Client.Events` maps pinned message/tool/process notifications to Confidential harness candidates. Real App Server message streaming checked with local Responses SSE; [scope and limits](../evidence/cdx-007-streamed-events.md). |
| Completion / usage | Terminal candidates, latest thread usage and trusted result references; real pinned success/failure tested with local model fixtures. [Evidence](../evidence/cdx-008-completion.md). |
| Interrupt | Pinned `turn/interrupt`, bounded acknowledgement and retained interleaved notifications; real interrupted turn checked. Supervisor keeps bounded stop/reap. [Evidence](../evidence/cdx-009-interrupt.md). |
| Next implementation surface | Application Session/Execution/event composition, trusted vendor-state restoration and agentd cold resume. |
| AR compatibility identifier | Exact `0.180.0` for this release and schema snapshot. AR adapter-contract and event versions remain separate. |
| ARM64 / OCI / Kata | [CDX-016](../evidence/cdx-016-kata-codex.md) records the historical native ARM64 Kata run on `0.155.0`. Repeat it with the updated image for native 0.180.0 qualification. |

## Reproduce the scoped check

Use an existing exact executable; do not upgrade the operator's installed CLI.
Set an absolute path, then run:

```sh
THINKPIXELAR_TEST_CODEX_BINARY=/absolute/path/to/codex \
  go test -race ./internal/adapters/harness/codex \
  -run '^TestPinnedAppServer$' -count=1 -v
```

The probe checks the executable hash before launch, verifies `--version`, exports
and fingerprints schemas, and exercises the real stdio server. Child environment
and home are isolated from operator configuration, history and credentials. It
does not create a thread, start a turn, use a model/provider credential or modify
a cluster. Temporary schema/config/state files are removed by test cleanup; raw
frames and stderr are not logged. A 30-second overall context bounds the probe.
Default `make verify` skips this opt-in test when the binary variable is absent.

## Check the live gateway route

From a trusted host with Python 3.11 or later, set `THINKPIXELAR_LLMGW_BASE_URL` to the gateway's HTTPS
`/v1` endpoint or a loopback SSH tunnel. Inject an approved
`THINKPIXELAR_LLMGW_API_KEY` scoped to `gpt-6-luna`, then run:

```sh
THINKPIXELAR_TEST_CODEX_BINARY=/absolute/path/to/codex \
  python3 scripts/smoke-codex-llmgw.py
```

The probe checks the executable fingerprint and runs one read-only synthetic
turn through `POST /v1/responses` with an isolated ephemeral home. It checks
completion and Codex token usage.
Correlate the run with the request ID and usage in the gateway's audit records.

## Upgrade and support policy

Support is for the exact artifact and the recorded test scope. Upgrades are explicit
repository changes: obtain the intended upstream artifacts,
review schema differences for consumed methods/fields, update fingerprints and
rerun this probe plus the implemented Codex conformance/integration cases. Record
new OCI/platform digests during packaging. Never silently replace an immutable
Session's runtime or infer vendor-state migration safety from a version number.

Do not enable experimental methods to make an incompatible build pass.
[Supervised startup](../evidence/cdx-003-startup.md) now enforces the pinned
initialization identity; broader version incompatibility handling remains CDX-014.
For `adapter_kind: codex-app-server`, bootstrap must use exactly:

```json
["/usr/local/bin/codex", "app-server", "--listen", "stdio://", "-c", "check_for_update_on_startup=false"]
```

The child receives a fresh ephemeral home and no inherited supervisor environment.
Its handshake is bounded by the command/startup deadline and a ten-second ceiling.
Failed initialization stops the child. With required `codex-thread.v1`, START also
creates a thread before acknowledging; without it, startup remains handshake-only.
Neither establishes AR Session readiness. See [ADR-0050](../adr/0050-codex-supervised-initialization.md).
Enable thread creation by including `codex-thread.v1` in both supported and required
capabilities on agentd and AR expectations, and supplying the selected harness
registry negotiation digest in trusted `AgentdMaterialization.HarnessNegotiationDigest`.
This is the harness negotiation digest, not the transport Welcome digest. The
local durable policy persists the correlated identity before accepting START ACK.
See [thread evidence and limits](../evidence/cdx-004-thread.md).
A missing capability fails explicitly. Resume/fork/state portability require their
own evidence, and the
example `codex/thread-v1` state format is not yet a qualified checkpoint format.
The Go verification gate scans Go dependencies. The Rust executable and image
release checks are tracked separately. See the [image guide](../../agent-images/codex/README.md).

The [official OpenAI App Server documentation](https://learn.chatgpt.com/docs/app-server)
describes initialization, stdio and version-specific schema export. This evolving
documentation is guidance; the pinned binary/schema and recorded tests determine
this repository's actual compatibility claim.

## Enable the first turn

Require `codex-turn.v1` alongside thread/process control in bootstrap and AR peer
expectations. Build a `harness.ExecuteRequest` for the bound Execution with a
stable operation ID, InputID, current fence, finite deadline and inline
`text/plain` content. Encode with `control.ExecutionInput`, compute
`control.TurnDigest(configurationDigest, handleID, payload)`, and use that digest
in the request's Operation. `agentdserver.ExecutionCommand` produces the trusted
plan entry after validating the mapping. Register the same operation ID/digest in
`AgentdMaterialization.ExecuteOperationID` / `ExecuteDigest` before admission.
Plan START before EXECUTE. Do not store prompt text in materialization/config.

This is an application composition seam; the public Execution submission service
remains Phase 6. Provider/LLMGW configuration and credentials retain their existing
work. The [CDX-006 evidence](../evidence/cdx-006-turn-start.md) establishes turn
acceptance, not a completed model turn or deployed image qualification.
