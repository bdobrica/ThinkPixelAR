# thinkpixelar

This command runs the AR control-plane HTTP server. Configuration is loaded as
documented in [`docs/configuration.md`](../../docs/configuration.md). The current
baseline exposes `/livez`, `/readyz`, `/metrics`, and `/authorityz`. Explicit local
API authentication is available in development/test on a loopback listener;
production rejects it. Application routes deny unauthenticated requests by default.
Session/Execution service and lifecycle worker composition remains pending, so
authenticated application requests currently return `503`.
