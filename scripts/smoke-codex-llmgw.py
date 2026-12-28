#!/usr/bin/env python3
"""Run one read-only Codex turn through a trusted ThinkPixelLLMGW endpoint."""

import hashlib
import json
import os
import shutil
import subprocess
import sys
from pathlib import Path
from tempfile import TemporaryDirectory
from urllib.parse import urlsplit


CODEX_VERSION = "0.180.0"
CODEX_EXECUTABLE_DIGESTS = {
    "046cfe6da4cb02263537141873d63f8a7b457062aabc4a47d99a08c37ccec51b",  # Linux amd64
    "d18547f82cd1c96d6610efd397cf313a64da3803bc2ee037fe20002ff65d624e",  # Linux ARM64
}


def main():
    key_name = "THINKPIXELAR_LLMGW_API_KEY"
    key = os.environ.get(key_name)
    base_url = os.environ.get("THINKPIXELAR_LLMGW_BASE_URL", "").rstrip("/")
    endpoint = urlsplit(base_url)
    if not key or not endpoint.hostname or endpoint.username is not None or endpoint.query or endpoint.fragment:
        sys.exit(f"Set {key_name} and THINKPIXELAR_LLMGW_BASE_URL to an authenticated gateway /v1 endpoint.")
    if not endpoint.path.endswith("/v1") or not (
        endpoint.scheme == "https" or (endpoint.scheme == "http" and endpoint.hostname in {"127.0.0.1", "::1"})
    ):
        sys.exit("Use a gateway /v1 endpoint over HTTPS or loopback HTTP through a trusted tunnel.")

    executable = os.environ.get("THINKPIXELAR_TEST_CODEX_BINARY") or shutil.which("codex")
    if not executable:
        sys.exit("Set THINKPIXELAR_TEST_CODEX_BINARY to the pinned Codex executable.")
    binary = Path(executable).resolve()
    with binary.open("rb") as source:
        if hashlib.file_digest(source, "sha256").hexdigest() not in CODEX_EXECUTABLE_DIGESTS:
            sys.exit(f"The gateway smoke requires a pinned Codex {CODEX_VERSION} Linux executable.")
    model = "gpt-6-luna"
    with TemporaryDirectory(prefix="thinkpixelar-llmgw-") as temp:
        env = {"HOME": temp, "CODEX_HOME": temp, "PATH": os.defpath, "LANG": "C.UTF-8"}
        version = subprocess.run([binary, "--version"], env=env, capture_output=True, timeout=10, text=True)
        if version.returncode or version.stdout.strip() != f"codex-cli {CODEX_VERSION}":
            sys.exit(f"The gateway smoke requires Codex {CODEX_VERSION}.")
        env[key_name] = key
        result = subprocess.run(
            [binary, "-a", "never",
             "-c", 'model_provider="thinkpixel"',
             "-c", 'model_providers.thinkpixel.name="ThinkPixelLLMGW"',
             "-c", f"model_providers.thinkpixel.base_url={json.dumps(base_url)}",
             "-c", 'model_providers.thinkpixel.wire_api="responses"',
             "-c", f'model_providers.thinkpixel.env_key="{key_name}"',
             "-c", "model_providers.thinkpixel.request_max_retries=0",
             "-c", "model_providers.thinkpixel.stream_max_retries=0",
             "-c", 'web_search="disabled"', "-c", "features.shell_tool=false",
             "-c", "features.unified_exec=false", "-c", "features.sleep_tool=false",
             "exec", "--ephemeral", "--json", "--skip-git-repo-check",
             "--sandbox", "read-only", "--model", model,
             "Reply with exactly TPSMOKE. Do not use any tools."],
            cwd=temp, env=env, capture_output=True, timeout=60, text=True,
        )

    if result.returncode:
        sys.exit(f"Codex did not complete the {model} turn. Check the gateway's diagnostics for the request.")
    events = [json.loads(line) for line in result.stdout.splitlines()]
    usage = next((event.get("usage", {}) for event in events if event["type"] == "turn.completed"), {})
    if any(type(usage.get(name)) is not int or usage[name] <= 0 for name in ("input_tokens", "output_tokens")):
        sys.exit("Codex did not report completed turn usage.")
    if not any(event.get("type") == "item.completed" and event.get("item", {}).get("type") == "agent_message"
               and event["item"].get("text", "").strip() == "TPSMOKE" for event in events):
        sys.exit("Codex did not return the expected smoke response.")
    print(f"Codex {CODEX_VERSION} {model} completed with {usage['input_tokens']} input and {usage['output_tokens']} output tokens.")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, subprocess.TimeoutExpired):
        sys.exit("Could not run the bounded Codex gateway smoke. Check the binary path, endpoint, and timeout.")
