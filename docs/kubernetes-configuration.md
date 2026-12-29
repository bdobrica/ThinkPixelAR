# Kubernetes control-plane connection

ThinkPixelAR loads Kubernetes control-plane settings either from the optional
`kubernetes` object in `THINKPIXELAR_CONFIG_FILE` or from environment variables
(with environment variables taking precedence). HTTP-only startup does not
require cluster access; enabling the Workspace or agentd runtime workers
requires a valid Kubernetes configuration.

| JSON field under `kubernetes` | Environment variable | Meaning |
| --- | --- | --- |
| `mode` | `THINKPIXELAR_KUBERNETES_MODE` | `in-cluster` (default) or `development` |
| `namespace` | `THINKPIXELAR_KUBERNETES_NAMESPACE` | Required single namespace |
| `kubeconfig` | `THINKPIXELAR_KUBERNETES_KUBECONFIG` | Required explicit file in development; forbidden in-cluster |
| `context` | `THINKPIXELAR_KUBERNETES_CONTEXT` | Optional explicit context in development; forbidden in-cluster |
| `api_timeout` | `THINKPIXELAR_KUBERNETES_API_TIMEOUT` | Go duration; default `15s`, positive and at most `1m` |
| `qps` | `THINKPIXELAR_KUBERNETES_QPS` | Client QPS rate limit; default `50`, range `1`–`500` |
| `burst` | `THINKPIXELAR_KUBERNETES_BURST` | Client burst limit; default `100`, range `1`–`1000` |

In-cluster mode uses the AR control-plane ServiceAccount, never a sandbox
ServiceAccount. Development files are trusted operator input and may invoke
credential plugins. Neither mode falls back to another credential source.
TLS verification is required. No credentials should be committed or printed.

The official client is pinned to `v0.36.4`. Requests are rate limited by the
configured QPS/burst settings and bounded by an HTTP timeout and caller context.
Cluster RBAC must scope the caller to its intended resources; the namespace
configuration alone is not authorization. Native API errors are translated by
consuming adapters before crossing the neutral provider boundary.
