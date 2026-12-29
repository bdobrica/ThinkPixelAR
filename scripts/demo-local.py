#!/usr/bin/env python3
"""Drive the loopback ThinkPixelAR demo API, one admitted turn at a time."""
import argparse
import ipaddress
import json
import pathlib
import secrets
import time
import urllib.error
import urllib.parse
import urllib.request


TERMINAL = {"execution.completed", "execution.failed", "execution.cancelled", "execution.timed_out"}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://127.0.0.1:8080")
    parser.add_argument("--token-file", type=pathlib.Path, required=True)
    parser.add_argument("--prompt", required=True)
    parser.add_argument("--runtime", default="demo-codex")
    parser.add_argument("--profile", default="coding-medium-secure")
    parser.add_argument("--run-reference", help="previously admitted ThinkPixelAG Run ID")
    parser.add_argument("--artifact")
    parser.add_argument("--digest")
    session = parser.add_mutually_exclusive_group()
    session.add_argument("--after-resume", type=pathlib.Path, help="result JSON from thinkpixel-session-resume")
    session.add_argument("--prepared-session", type=pathlib.Path, help="READY artifact Session JSON with session_id and version")
    args = parser.parse_args()
    u = urllib.parse.urlsplit(args.url)
    if u.scheme != "http" or u.path or u.query or u.fragment or u.username or not ipaddress.ip_address(u.hostname).is_loopback:
        parser.error("--url must be a loopback address")
    if bool(args.artifact) != bool(args.digest) or ((args.after_resume or args.prepared_session) and args.artifact):
        parser.error("--artifact and --digest are used together for a new Session")
    token = args.token_file.read_text().strip()
    client = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def request(method, path, body=None, version=None, cursor=None):
        req = urllib.request.Request(args.url + path, method=method)
        req.add_header("Authorization", "Bearer " + token)
        if body is not None:
            req.data = json.dumps(body).encode()
            req.add_header("Content-Type", "application/json")
            req.add_header("Idempotency-Key", secrets.token_hex(16))
        if version is not None:
            req.add_header("If-Match", f'"{version}"')
        if cursor:
            req.add_header("Last-Event-ID", cursor)
        return client.open(req, timeout=30)

    def events(path, cursor=None):
        cutoff = time.monotonic() + 600
        while time.monotonic() < cutoff:
            try:
                with request("GET", path, cursor=cursor) as response:
                    data, event_id = None, None
                    for raw in response:
                        line = raw.decode().rstrip("\r\n")
                        if line.startswith("id: "):
                            event_id = line[4:]
                        elif line.startswith("data: "):
                            data = json.loads(line[6:])
                        elif not line and data is not None:
                            if data.get("type") == "stream.gap":
                                raise SystemExit("Event retention gap")
                            cursor = event_id or cursor
                            yield cursor, data
                            data, event_id = None, None
                        if time.monotonic() >= cutoff:
                            raise TimeoutError
            except urllib.error.HTTPError:
                raise
            except (urllib.error.URLError, ConnectionError, TimeoutError):
                time.sleep(0.25)
        raise TimeoutError

    if args.after_resume:
        resume = json.loads(args.after_resume.read_bytes())
        if resume["State"] not in ("READY", "IDLE"):
            raise SystemExit("The restore probe did not publish readiness")
        session_id, version = resume["SessionID"], resume["Version"]
    elif args.prepared_session:
        prepared = json.loads(args.prepared_session.read_bytes())
        session_id, version = prepared["session_id"], prepared["version"]
    else:
        source = {"kind": "empty"}
        if args.artifact:
            source = {"kind": "artifact", "reference": args.artifact, "digest": args.digest}
        with request("POST", "/v1/sessions", {"agent_runtime_spec_id": args.runtime,
                     "runtime_profile_id": args.profile, "source": source}) as res:
            session = json.load(res)
        session_id = session["id"]
        session_path = f"/v1/sessions/{session_id}/events/stream"
        stream = events(session_path)
        for _, event in stream:
            if event["type"] == "session.state_changed" and event["payload"]["state"] == "READY":
                version = event["aggregate_version"]
                break
        stream.close()
    print("Session", session_id, "version", version, flush=True)

    body = {"input": args.prompt}
    if args.run_reference:
        body["run_reference"] = args.run_reference
    with request("POST", f"/v1/sessions/{session_id}/executions", body, version) as res:
        execution = json.load(res)
    eid = execution["id"]
    print("Execution", eid, "generation", execution["generation"], flush=True)
    path = f"/v1/executions/{eid}"
    stream = events(path + "/events/stream")
    for _, event in stream:
        if event["type"] == "assistant.message.delta":
            print(event["payload"]["text"], end="", flush=True)
        if event["type"] in TERMINAL:
            print()
            print(event["type"], json.dumps(event["payload"], sort_keys=True), flush=True)
            break
    stream.close()
    with request("GET", path) as res:
        status = json.load(res)
    if status["state"] != "SUCCEEDED":
        raise SystemExit(f'Execution state: {status["state"]}')
    if args.artifact or args.prepared_session:
        stream = events(f"/v1/sessions/{session_id}/events/stream")
        for _, event in stream:
            if event["type"] == "session.state_changed" and event["payload"]["state"] == "SUSPENDED":
                print("Suspended at checkpoint", event["payload"]["checkpoint_id"], flush=True)
                break
        stream.close()


if __name__ == "__main__":
    try:
        main()
    except urllib.error.HTTPError as error:
        raise SystemExit(f"ThinkPixelAR returned HTTP {error.code}")
    except TimeoutError:
        raise SystemExit("ThinkPixelAR stream timed out")
