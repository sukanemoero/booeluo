"""Static security-baseline auditor for rendered Quadlets, NATS ACLs, and PG configs."""

from __future__ import annotations

import re
from pathlib import Path

from .constants import FORBIDDEN_QUADLET_SUBSTRINGS, LOCAL_IMAGE_ID_RE

ALLOWED_PODMAN_ARGS = {
    "--network-alias", "--read-only-tmpfs", "--ulimit", "--pids-limit", "--memory", "--memory-swap", "--cpus",
    "--stop-timeout", "--stop-signal", "--entrypoint", "--image-volume",
}


def _parse_unit(text: str) -> dict[str, dict[str, list[str]]]:
    sections: dict[str, dict[str, list[str]]] = {}
    cur = ""
    for raw in text.splitlines():
        line = raw.strip()
        if not line or line.startswith("#") or line.startswith(";"):
            continue
        if line.startswith("[") and line.endswith("]"):
            cur = line[1:-1]
            sections.setdefault(cur, {})
            continue
        if "=" in line and cur:
            k, v = line.split("=", 1)
            sections[cur].setdefault(k.strip(), []).append(v.strip())
    return sections


def verify_rendered_dir(rendered_dir: Path, *, allow_non_loopback_ingress: bool = False) -> list[str]:
    """Return list of security/contract violation messages (empty list == PASS)."""
    errors: list[str] = []
    quadlet_dir = rendered_dir / "quadlet"
    if not quadlet_dir.is_dir():
        return [f"missing quadlet directory: {quadlet_dir}"]

    container_files = sorted(quadlet_dir.glob("*.container"))
    if not container_files:
        errors.append("no .container Quadlet units found")

    for cf in container_files:
        raw = cf.read_text(encoding="utf-8")
        name = cf.name
        for bad in FORBIDDEN_QUADLET_SUBSTRINGS:
            if bad in raw:
                errors.append(f"{name}: forbidden directive/string {bad!r}")

        unit = _parse_unit(raw)
        c = unit.get("Container", {})

        images = c.get("Image", [])
        if len(images) != 1 or ("@sha256:" not in images[0] and not LOCAL_IMAGE_ID_RE.match(images[0])):
            errors.append(f"{name}: Image must be single immutable @sha256 digest or local sha256 image ID, got {images!r}")

        if c.get("Pull") != ["never"]:
            errors.append(f"{name}: expected Pull=never for digest-pinned deterministic startup")

        users = c.get("User", [])
        if not users or users[0] in ("0", "0:0", "root", "root:root"):
            errors.append(f"{name}: container must run as non-root User=, got {users!r}")

        if c.get("ReadOnly") != ["true"]:
            errors.append(f"{name}: ReadOnly=true required")

        if c.get("DropCapability") != ["ALL"]:
            errors.append(f"{name}: DropCapability=ALL required")

        if c.get("NoNewPrivileges") != ["true"]:
            errors.append(f"{name}: NoNewPrivileges=true required")

        podman_args = " ".join(c.get("PodmanArgs", []))
        for arg in podman_args.split():
            if arg.partition("=")[0] not in ALLOWED_PODMAN_ARGS:
                errors.append(f"{name}: PodmanArgs {arg} is not allowed")
        if "--ulimit=core=0:0" not in podman_args:
            errors.append(f"{name}: --ulimit=core=0:0 required in PodmanArgs")
        if "--pids-limit=" not in podman_args:
            errors.append(f"{name}: --pids-limit= required in PodmanArgs")
        if "--memory=" not in podman_args:
            errors.append(f"{name}: --memory= required in PodmanArgs")

        # Never mount root CA private key
        for vol in c.get("Volume", []):
            if "root.key" in vol or "unseal" in vol:
                errors.append(f"{name}: sensitive key material must never be mounted: {vol}")

        # Loopback-only published ports (except optional non-loopback ingress)
        is_ingress = "io.booeluo.service=ingress" in c.get("Label", [])
        for pp in c.get("PublishPort", []):
            if not (pp.startswith("127.0.0.1:") or pp.startswith("[::1]:")):
                if not is_ingress or not allow_non_loopback_ingress:
                    errors.append(f"{name}: non-loopback PublishPort forbidden without explicit override: {pp}")

        # The images declare a volume at this path; mounting elsewhere would lose the data silently
        if "io.booeluo.role=postgres" in c.get("Label", []):
            targets = {v.split(":")[1] for v in c.get("Volume", [])} | {t.split(":")[0] for t in c.get("Tmpfs", [])}
            want = "/var/lib/postgresql" if "/var/lib/postgresql/18/docker" in " ".join(c.get("Exec", [])) else "/var/lib/postgresql/data"
            if want not in targets:
                errors.append(f"{name}: PostgreSQL data must be mounted at {want}")

        for net in c.get("Network", []):
            if net != "none" and not net.endswith(".network"):
                errors.append(f"{name}: Network must be none or a Quadlet .network unit, got {net!r}")
        # Environment variables show up in `podman inspect`, so only rendered configuration may use them.
        for env_file in c.get("EnvironmentFile", []):
            if "/configs/" not in env_file:
                errors.append(f"{name}: EnvironmentFile must be a rendered configuration file, got {env_file}")
        for env in c.get("Environment", []):
            key, _, value = env.strip('"').partition("=")
            if re.search(r"(PASSWORD|SECRET|TOKEN|_KEY)$", key) and value:
                errors.append(f"{name}: {key} must come from a mounted file, not from the unit")

        # ClamAV / scan / decode isolation invariant
        if any(name.endswith(sfx) for sfx in ("-core-clamd.container", "-core-scan.container", "-core-decode.container")):
            if c.get("Network") != ["none"]:
                errors.append(f"{name}: ingestion security worker MUST use Network=none")

    # Verify NATS JetStream security invariants across all rendered nats-server.conf files
    cfg_dir = rendered_dir / "configs"
    for nf in sorted(cfg_dir.glob("nats-*/nats-server.conf")):
        ntxt = nf.read_text(encoding="utf-8")
        if "verify_and_map: true" not in ntxt:
            errors.append(f"{nf}: TLS verify_and_map: true required")
        if "cipher: aes" not in ntxt:
            errors.append(f"{nf}: JetStream encryption cipher: aes required")
        for m_http in re.finditer(r"^(?:http|http_port):\s*(\S+)", ntxt, flags=re.MULTILINE):
            val = m_http.group(1).strip('"\'')
            if not val.startswith("127.0.0.1:"):
                errors.append(f"{nf}: NATS monitoring {m_http.group(0)!r} must bind strictly to 127.0.0.1")
        # Ensure only nats_provision carries $JS.API.> (CVE-2026-33222)
        blocks = re.split(r"\n\s*\{\s*\n\s*user:", ntxt)
        for blk in blocks[1:]:
            user_line = blk.splitlines()[0].strip()
            if '"CN=nats_provision,' not in user_line:
                for forbidden_js in ("$JS.API.>", "STREAM.CREATE", "STREAM.DELETE", "STREAM.UPDATE", "STREAM.PURGE"):
                    if forbidden_js in blk:
                        errors.append(f"{nf}: non-provision user {user_line} must not have {forbidden_js} (CVE-2026-33222)")

    # No PostgreSQL client may connect without TLS, or with an unlisted method
    for hf in sorted(cfg_dir.glob("postgres-*/pg_hba.conf")):
        htxt = hf.read_text(encoding="utf-8")
        rules = [line.split() for line in htxt.splitlines() if line.strip() and not line.startswith("#")]
        if ["hostnossl", "all", "all", "all", "reject"] not in rules:
            errors.append(f"{hf}: pg_hba.conf must explicitly reject hostnossl connections")
        for rule in rules:
            ok = (rule[0] == "local" and rule[-1] == "peer") or rule[-1] == "reject" or (
                rule[0] == "hostssl" and (rule[4] == "cert" or rule[4] == "scram-sha-256"))
            if not ok:
                errors.append(f"{hf}: rule {' '.join(rule)!r} does not enforce TLS with cert or scram-sha-256")

    return errors
