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
