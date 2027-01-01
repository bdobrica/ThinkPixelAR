# Local Codex review and continuation

Use the development loopback API, LocalAuthority, and one isolated
`coding-homelab-arm64` deployment. An empty source runs a single turn. An
approved review artifact can also trigger a signed checkpoint, suspend,
and bounded resume through `thinkpixel-session-resume`.

## Set up the execution lane

1. Apply migrations with `cmd/migrate` and configure the local Session service
   with one tenant, one runtime approval, and a short-lived loopback API
   credential. Use an ARM64 Codex 0.180.0 image pinned to its manifest digest,
   with `/usr/local/bin/thinkpixel-agentd` as the immutable entrypoint.
   [Session and Workspace setup](../../cmd/thinkpixelar/README.md)
2. Set `network.profile` to `thinkpixel-only` and
   `implementation.network_policy_ref` to `homelab-llmgw-v1` in the
   homelab profile and recompute its canonical digest. Use the same
   `CodingTemplateConfig` object as the approved profile implementation and
   the listener's `Execution.Template`. Pin its runtime class, exact node selectors,
   capability digest, UID/GID 65532, 32 MiB bounded scratch class, and the
   dedicated DNS Service IP in `dns_server`.
3. Use a single approved NetworkPolicy in the restricted sandbox namespace.
   Deny ingress and permit only the AR mTLS listener, the gateway HTTPS data
   Service, and the dedicated DNS Pod on their exact ports and selectors. The
   dedicated resolver answers only the demo service names. Prepare fresh
   bounded scratch slots for the first turn, offline probe, and second turn.
   [Agentd hosting and qualification](agentd-hosting.md)
4. In the protected agentd configuration, add `Execution` with
   `Endpoint`, `ServerCA`, `AgentdBuildDigest`, `Template`,
   `NetworkPolicy`, `Model`, `ModelEndpoint`, `ModelCAFile`, `GatewayAdminURL`, and
   `GatewayAdminTokenFile`. Use the live NetworkPolicy's exact UID and spec.
   `Endpoint` is the mTLS listener's HTTPS name and port.
   `ModelEndpoint` is the HTTPS model Service URL ending in `/v1`.
   The separate admin URL accepts HTTPS or an authenticated loopback tunnel.
   Set the admin JWT file to mode `0600`. Keep both AR private keys and the
   gateway admin credential in trusted storage.
5. In the Workspace configuration select the SSD-backed `zfs-local`
   StorageClass. Record its live UID in `StorageClassUID` and set
   `StorageProvisioner` to `org.democratic-csi.local`. Create a fresh Session
   to verify CSI provisioning on the selected Kata worker. Add `Artifact` with the opaque
   `Reference`, `Digest` (`sha256:` prefix), `Bytes` (maximum 64 KiB),
   `SecretName`, `SecretUID`, and `File` set to `context.txt` for this exercise. The named immutable Opaque Secret holds
   just `context.txt`. Add `Checkpoint` with an operator-owned mode `0700`
   `Directory` and a mode `0600` `SigningKeyFile` containing a PKCS#8 Ed25519
   private key. The approved artifact digest is checked by AR and the
   initializer before the file becomes visible to Codex.
6. Run the evidence collector from the trusted operator environment with
   access to the listener's private evidence directory. Give it a protected
   JSON file with the same `EvidenceDirectory`, `Substrate`, and `Execution`
   observations as the listener, plus the reviewed host file paths under
   `ArtifactPaths.runtime`, `ArtifactPaths.configuration`, and
   `ArtifactPaths.cni`. The collector withholds the receipt when a check
   fails. [Evidence collector](../../test/security/publish-homelab-evidence.py)

## Run the review

```sh
python3 scripts/demo-local.py --token-file /protected/ar-local.token \
  --artifact review-file --digest "$APPROVED_ARTIFACT_DIGEST" \
  --prompt 'Read /workspace/context.txt and identify the most important regression risk.'
```

The CLI shows the Session and Execution IDs, approved assistant text, outcome,
and usage. When checkpointing is enabled, the worker reaps the child, revokes
its model key, and verifies the bounded export before signing the manifest and
suspending the Session. The demo mounts a writable Workspace. Its export accepts
exactly one regular file, `context.txt`, and AR verifies its digest against the
approved input at checkpoint time. A changed file or an unexpected Workspace
entry prevents checkpoint publication. Check the original Sandbox and Pod are
absent before resuming.

For the offline restore probe, use a temporary deny-all policy in the
dedicated sandbox namespace during the maintenance window. Keep the approved
policy object identity so you can restore its original spec before the second
Execution. Copy the protected `<checkpoint-id>/resume-input.json` into an
operator configuration and add `Version: 1`, `Enabled: true`, a finite
`ExpiresAt`, `Handoff: true`, and the protected `SSH`, `Namespace`,
`NamespaceUID`, `Image`, `ProofScript`, `ProofScriptDigest`, and
`ScratchRoot` settings. The command restores the exact state without a model
key, verifies the thread, and records the probe's deletion before AR accepts a
second Execution. [Standalone resume configuration](../../cmd/thinkpixel-session-resume/README.md)

```sh
thinkpixel-session-resume -config /protected/resume.json > /protected/resumed.json
# Restore the approved thinkpixel-only policy before the next request.
python3 scripts/demo-local.py --token-file /protected/ar-local.token \
  --after-resume /protected/resumed.json \
  --prompt 'Continue your review. Use the earlier conclusion and reread /workspace/context.txt.'
```

The second Execution mounts the verified restored claims on a new Sandbox.
Agentd rechecks the file digest and resumes the exact Codex thread. AR issues
a different gateway key for that Execution. Correlate gateway usage via the
key's `execution_id` tag and the Execution ID shown by the CLI.

## Diagnose an interrupted turn

Follow the agentd Pod logs during each turn and retain them in operator storage
before the Sandbox is deleted. Match the guest and controller logs by Execution,
Attempt, Sandbox, and connection epoch.

- `Codex event stream failed` gives the adapter failure category, the size and
  category of a rejected frame, and the last mapped event and local handoff
  sequence numbers. `Codex terminal event observed` records when agentd sees a
  turn outcome before it sends the observation to AR.
- `agentd control stream ended` gives the control stage and transport failure
  category. The controller also logs locally rejected turn events and transport
  faults.
- `harness process reaped` gives the OS exit status or signal and whether the
  supervisor had requested a stop. A nearby output capture message identifies
  a capture-triggered kill.

These logs contain no raw Codex payloads. Gateway request accounting establishes
model activity. A successful Execution still requires a terminal turn
observation and the STOP acknowledgement for its current Attempt.
