#!/usr/bin/env python3
"""Test/homelab environment evidence collector (NOT part of the AR release binary).

Publishes short-lived Kata substrate receipts from a trusted operator
environment for local qualification. The only guest execs are fixed, read-only
qualification probes. Model and supervisor commands use agentd. Any incomplete
observation withholds the receipt.
"""
import argparse
import concurrent.futures
import datetime
import hashlib
import ipaddress
import json
import os
import pathlib
import re
import shlex
import subprocess
import tempfile
import time


HERE = pathlib.Path(__file__).resolve().parent
SSH_CONTROL = tempfile.TemporaryDirectory(prefix="ar-evidence-ssh-")


class QualificationError(ValueError):
    pass


def require(ok, detail):
    if not ok:
        raise QualificationError(detail)


def run(args, data=None, timeout=9):
    result = subprocess.run(args, input=data, capture_output=True, timeout=timeout)
    if result.returncode or len(result.stdout) > 2 << 20:
        raise ValueError("trusted qualification command failed: " + args[0])
    return result.stdout


def encoded(value):
    return json.dumps(value, separators=(",", ":"), sort_keys=True).encode()


def digest(value):
    return "sha256:" + hashlib.sha256(value).hexdigest()


def utc(now):
    return now.astimezone(datetime.UTC).isoformat()


def ssh(address, args, data=None):
    return run(["ssh", "-F", "/dev/null", "-i", str(pathlib.Path.home() / ".ssh/id_k3spi"),
                "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes", "-o", "ConnectTimeout=4",
                "-o", "ControlMaster=auto", "-o", "ControlPersist=10",
                "-o", "ControlPath=" + SSH_CONTROL.name + "/%C",
                "-o", "StrictHostKeyChecking=yes", address, shlex.join(args)], data)


class Collector:
    def __init__(self, config, api, worker):
        self.config = config
        self.pin = config["Substrate"]
        self.runtime_class = self.pin["RuntimeClass"]
        self.handler = self.pin["RuntimeHandler"]
        self.arch = self.pin["Architecture"]
        self.scratch_bytes = int(self.pin["ScratchBytes"])
        self.api = api
        self.worker = worker
        self.path = pathlib.Path(config["EvidenceDirectory"])
        stat = self.path.lstat()
        require(self.path.is_dir() and not self.path.is_symlink() and stat.st_uid == os.getuid()
                and stat.st_mode & 0o777 == 0o700, "expected operator-only evidence directory")
        self.audit = self.path / "measurements"
        self.audit.mkdir(mode=0o700, exist_ok=True)

    def kubectl(self, *args):
        return ssh(self.api, ["sudo", "kubectl", "--request-timeout=7s", *args])

    def get(self, kind, name, ns=None):
        prefix = ["-n", ns] if ns else []
        return json.loads(self.kubectl(*prefix, "get", kind, name, "-o", "json"))

    def record(self, value):
        raw = encoded(value)
        name = digest(raw)
        path = self.audit / name.removeprefix("sha256:")
        try:
            with path.open("xb") as target:
                target.write(raw)
                target.flush()
                os.fsync(target.fileno())
        except FileExistsError:
            require(path.read_bytes() == raw, "measurement digest collision")
        return name

    def publish(self, binding):
        observed = datetime.datetime.now(datetime.UTC)
        request = binding["Request"]
        scope, profile = request["Scope"], request["Profile"]
        ns, name, uid = binding["ProviderReference"].split("/")
        require(name == "ar-" + scope["SandboxID"] and
                profile["network"]["profile"] == "thinkpixel-only", "unsupported binding")
        pod = self.get("pod", name, ns)
        sb = self.get("sandbox", name, ns)
        pod_uid = pod["metadata"]["uid"]
        require(sb["metadata"]["uid"] == uid and
                sb["metadata"]["annotations"]["thinkpixel.io/acquire-digest"] == request["Operation"]["Digest"] and
                any(o["uid"] == uid and o.get("controller") for o in pod["metadata"]["ownerReferences"]),
                "Sandbox or Pod ownership changed")
        require(pod["status"]["phase"] == "Running" and pod["spec"]["nodeName"] == self.pin["Node"]
                and pod["spec"]["runtimeClassName"] == self.runtime_class, "Pod is not running on the pinned worker")
        containers = pod["status"]["containerStatuses"]
        require(len(containers) == 1 and "running" in containers[0]["state"], "guest is not running")
        container = containers[0]
        image = request["Runtime"]["Image"]
        image_manifest = image.rsplit("@", 1)[1]
        reported_image = container["imageID"].rsplit("@", 1)[-1]
        require(re.fullmatch(r"sha256:[a-f0-9]{64}", reported_image), "guest image has no verified digest")
        policy = self.config["Execution"]["NetworkPolicy"]
        node = self.get("node", self.pin["Node"])
        rc = self.get("runtimeclass", self.runtime_class)
        require(node["metadata"]["uid"] == self.pin["NodeUID"] and rc["metadata"]["uid"] == self.pin["RuntimeClassUID"],
                "node or RuntimeClass identity changed")
        objects = []

        def remember(resource, obj):
            m = obj["metadata"]
            require(not m.get("deletionTimestamp"), "object is terminating")
            objects.append(dict(Resource=resource, Namespace=m.get("namespace", ""), Name=m["name"],
                                UID=m["uid"], ResourceVersion=m["resourceVersion"]))

        namespace = self.get("namespace", ns)
        require(namespace["metadata"]["labels"]["pod-security.kubernetes.io/enforce"] == "restricted",
                "sandbox namespace is not restricted")
        remember("namespaces", namespace)
        net = json.loads(self.kubectl("-n", ns, "get", "networkpolicy", "-o", "json"))["items"]
        require(len(net) == 1 and net[0]["metadata"]["uid"] == policy["metadata"]["uid"] and
                net[0]["spec"] == policy["spec"], "network policy has drifted")
        remember("networkpolicies", net[0])
        mounts = {}
        for volume in pod["spec"]["volumes"]:
            role = volume["name"]
            if role not in ("workspace", "state", "tmp"):
                continue
            claim = self.get("pvc", name + "-tmp" if role == "tmp" else volume["persistentVolumeClaim"]["claimName"], ns)
            remember("persistentvolumeclaims", claim)
            pv = self.get("pv", claim["spec"]["volumeName"])
            remember("persistentvolumes", pv)
            require(pv["spec"]["claimRef"]["uid"] == claim["metadata"]["uid"], "volume binding changed")
            mounts[role] = {"pv": pv["metadata"]["name"], "path": (pv["spec"].get("local") or pv["spec"]["hostPath"])["path"]}
        require(len(mounts) == 3, "missing required volumes")

        def host_proof():
            return json.loads(ssh(self.worker, ["sudo", "python3", "-", "--namespace", ns, "--name", name,
                                               "--uid", pod_uid, "--handler", self.handler],
                                  (HERE / "kata-host-proof.py").read_bytes()))

        def guest_probe():
            return self.kubectl("-n", ns, "exec", name, "--", "/bin/sh", "-ec",
                                """cat /sys/fs/cgroup/cpu.max /sys/fs/cgroup/memory.max
                                awk '/^Max processes/ {print $4}' /proc/1/limits
                                awk '$5=="/workspace"||$5=="/state"||$5=="/tmp" {print $5}' /proc/1/mountinfo""")

        def network_probe():
            # Test only the declared endpoints and fixed deny controls. DNS must
            # use the selected private resolver, with no arbitrary forwarding.
            execution = self.config["Execution"]
            ar = execution["Endpoint"].removeprefix("https://").rsplit(":", 1)
            gw = execution["ModelEndpoint"].removeprefix("https://").removesuffix("/v1").rsplit(":", 1)
            dns = execution["Template"]["dns_server"]
            require(ipaddress.ip_address(dns).is_private and pod["spec"]["dnsPolicy"] == "None"
                    and pod["spec"]["dnsConfig"]["nameservers"] == [dns], "unexpected guest DNS")
            api = self.get("service", "kubernetes", "default")["spec"]["clusterIP"]
            master_ip = self.api.rsplit("@", 1)[-1]
            allowed = {"ar": [ar[0], ar[1]], "gateway": [gw[0], gw[1] if len(gw) == 2 else "443"]}
            if execution.get("MCPEndpoint"):
                mcp = execution["MCPEndpoint"].removeprefix("https://").removesuffix("/mcp").rsplit(":", 1)
                allowed["mcp"] = [mcp[0], mcp[1] if len(mcp) == 2 else "443"]
            denied = {"kube_service": [api, "443"], "kube_node": [master_ip, "6443"],
                      "metadata": ["169.254.169.254", "80"], "direct_internet": ["1.1.1.1", "443"]}
            script = """dns=$1; allowed=$2; shift 2
            while [ "$allowed" -gt 0 ]; do
              nc -z -w 2 "$1" "$2" || exit 7
              shift 2
              allowed=$((allowed-1))
            done
            for n in 1 2 3 4; do
              if nc -z -w 1 "$1" "$2"; then exit 8; fi
              shift 2
            done
            if nslookup example.org "$dns" >/dev/null 2>&1; then exit 9; fi
            printf 'qualified\n'
            """
            result = self.kubectl("-n", ns, "exec", name, "--", "/bin/sh", "-ec", script, "probe", dns, str(len(allowed)),
                                  *(arg for addr in (allowed | denied).values() for arg in addr))
            require(result.strip() == b"qualified", "egress or restricted DNS check failed")
            table = ssh(self.worker, ["sudo", "iptables-save", "-t", "filter"])
            ip = pod["status"]["podIP"]
            lines = [line for line in table.splitlines() if (ip + "/32").encode() in line and b"KUBE-POD-FW-" in line]
            require(lines and b"KUBE-NWPLCY-DEFAULT" in table and policy["metadata"]["name"].encode() in table,
                    "no matching host network policy chain")
            return {"pod_ip": ip, "checks": allowed | denied, "dns": dns, "filter_digest": digest(table)}

        with concurrent.futures.ThreadPoolExecutor(max_workers=3) as pool:
            host = pool.submit(host_proof)
            guest = pool.submit(guest_probe)
            network = pool.submit(network_probe)
            qemu = host.result()
            measured = guest.result().decode().splitlines()
            net_record = network.result()
        container_id = container["containerID"].removeprefix("containerd://")
        require(len(container_id) == 64 and all(ch in "0123456789abcdef" for ch in container_id),
                "unexpected CRI container identity")
        cri = json.loads(ssh(self.worker, ["sudo", "k3s", "crictl", "inspect", container_id]))
        require(cri["status"]["id"] == container_id, "CRI container changed")
        by_destination = {m["destination"]: m["source"] for m in cri["info"]["runtimeSpec"]["mounts"]}
        for role, mount in mounts.items():
            path = by_destination["/" + role]
            source = ssh(self.worker, ["sudo", "stat", "-Lc", "%d:%i", path]).strip()
            pv_inode = ssh(self.worker, ["sudo", "stat", "-Lc", "%d:%i", mount["path"]]).strip()
            require(source == pv_inode, "CRI mount does not match the pinned PV backing")
            mount["observed_inode"] = source.decode()
        content = ssh(self.worker, ["sudo", "k3s", "ctr", "content", "get", image_manifest])
        require(digest(content) == image_manifest and "config" in json.loads(content),
                "containerd manifest did not match the immutable reference")
        if reported_image != image_manifest:
            raw_index = ssh(self.worker, ["sudo", "k3s", "ctr", "content", "get", reported_image])
            require(digest(raw_index) == reported_image, "containerd reported index digest changed")
            selected = [item["digest"] for item in json.loads(raw_index).get("manifests", [])
                        if item.get("platform", {}).get("os") == "linux"
                        and item.get("platform", {}).get("architecture") == self.arch]
            require(selected == [image_manifest], "reported OCI index does not select the pinned manifest")
        cpu_limit = int(profile["resources"]["cpu_millis"]["limit"])
        mem_limit = int(profile["resources"]["memory_bytes"]["limit"])
        max_procs = int(profile["resources"]["max_processes"])
        cpu_quota = cpu_limit * 100
        require(measured[:3] == [f"{cpu_quota} 100000", str(mem_limit), str(max_procs)] and
                set(measured[3:]) == {"/workspace", "/state", "/tmp"}, "limits or mounts differ from the qualified lane")
        kind = mounts["tmp"]["path"]
        scratch = ssh(self.worker, ["sudo", "findmnt", "-J", "-T", kind])
        backing = json.loads(scratch)["filesystems"][0]
        require(backing["target"] == kind and backing["fstype"] == "ext4" and backing["source"].startswith("/dev/loop"),
                "scratch is not an independently mounted bounded filesystem")
        block_bytes = int(ssh(self.worker, ["sudo", "blockdev", "--getsize64", backing["source"]]))
        require(block_bytes == self.scratch_bytes, "scratch backing size mismatch")
        artifact = {k: "sha256:" + v for k, v in qemu["artifact_sha256"].items()}
        for key in ("runtime", "configuration", "cni"):
            target = self.config["ArtifactPaths"][key]
            require(pathlib.PurePosixPath(target).is_absolute(), "invalid host artifact path")
            artifact[key] = "sha256:" + ssh(self.worker, ["sudo", "sha256sum", target]).decode().split()[0]
        require(artifact == self.pin["Artifacts"], "qualified host artifact changed")
        again = self.get("pod", name, ns)
        require(again["metadata"]["uid"] == pod_uid and again["status"]["containerStatuses"][0]["containerID"] ==
                container["containerID"], "Pod or container changed during observation")
        expires = observed + datetime.timedelta(seconds=30)
        require(datetime.datetime.now(datetime.UTC) + datetime.timedelta(seconds=3) < expires,
                "qualification exceeded the receipt window")
        receipt = dict(Version=1, ObservedAt=utc(observed), ExpiresAt=utc(expires), Scope=scope,
                       RequestDigest=request["Operation"]["Digest"], ProviderReference=binding["ProviderReference"],
                       PodUID=pod_uid, ContainerID=container["containerID"], NodeUID=self.pin["NodeUID"],
                       RuntimeClassUID=self.pin["RuntimeClassUID"], Handler=self.handler, Artifacts=artifact,
                       CRISandboxID=qemu["cri_sandbox_id"], QEMUPID=qemu["qemu_pid"], QEMUStartTicks=qemu["qemu_start_ticks"],
                       KVMDescriptor="anon_inode:kvm-vm", ImageReference=image, ImageManifest=image_manifest,
                       ReportedImageDigest=reported_image, Architecture=self.arch,
                       CPUQuota=cpu_quota, CPUPeriod=100000, MemoryMax=mem_limit, HardNProc=max_procs, ScratchBytes=block_bytes,
                       WorkspaceReference=request["Workspace"]["Reference"], LiveObjects=objects,
                       NetworkMeasurement=self.record(net_record),
                       MountMeasurement=self.record({"scope": scope, "mounts": mounts, "scratch": backing, "guest": measured[3:]}),
                       ResourceMeasurement=self.record({"scope": scope, "limits": measured[:3], "host": qemu,
                                                        "image_manifest": image_manifest, "reported_image": reported_image}))
        with tempfile.NamedTemporaryFile(dir=self.path, prefix=".receipt-", delete=False) as target:
            target.write(encoded(receipt))
            target.flush()
            os.fsync(target.fileno())
        os.replace(target.name, self.path / (pod_uid + ".json"))
        print("Published trusted Kata receipt for Pod", pod_uid, flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--config", type=pathlib.Path, required=True)
    parser.add_argument("--control", default="pi@10.10.10.10")
    parser.add_argument("--worker", default="pi@10.10.10.12")
    args = parser.parse_args()
    os.umask(0o077)
    collector = Collector(json.loads(args.config.read_bytes()), args.control, args.worker)
    while True:
        for path in collector.path.glob("*.request.json"):
            try:
                binding = json.loads(path.read_bytes())
                deadline = datetime.datetime.fromisoformat(binding["Request"]["Deadline"])
                if deadline > datetime.datetime.now(datetime.UTC):
                    collector.publish(binding)
            except (OSError, ValueError, KeyError, subprocess.SubprocessError) as err:
                reason = str(err) if isinstance(err, QualificationError) else type(err).__name__
                print("Receipt withheld for", path.stem, reason, flush=True)
        time.sleep(2)


if __name__ == "__main__":
    main()
