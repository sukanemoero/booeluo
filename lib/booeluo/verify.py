"""Static security-baseline auditor for rendered Quadlets, NATS ACLs, and PG configs."""

from __future__ import annotations

import re
from pathlib import Path

from .constants import FORBIDDEN_QUADLET_SUBSTRINGS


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
        if len(images) != 1 or "@sha256:" not in images[0]:
            errors.append(f"{name}: Image must be single @sha256-pinned reference, got {images!r}")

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
                if not (is_ingress and allow_non_loopback_ingress):
                    errors.append(f"{name}: non-loopback PublishPort forbidden without explicit override: {pp}")

        # PG major-version mount path invariant
        if "io.booeluo.role=postgres" in c.get("Label", []):
            vols_joined = "\n".join(c.get("Volume", []) + c.get("Tmpfs", []))
            exec_joined = " ".join(c.get("Exec", []))
            if "/var/lib/postgresql/18/docker" in exec_joined:
                if ":/var/lib/postgresql:" not in vols_joined and "Tmpfs=/var/lib/postgresql:" not in vols_joined:
                    errors.append(f"{name}: PG18 must mount data at /var/lib/postgresql (not /data)")
            elif ":/var/lib/postgresql/data:" not in vols_joined and "Tmpfs=/var/lib/postgresql/data:" not in vols_joined:
                errors.append(f"{name}: PG17 must mount data at /var/lib/postgresql/data")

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

    # Verify PostgreSQL pg_hba rejects plaintext everywhere
    for hf in sorted(cfg_dir.glob("postgres-*/pg_hba.conf")):
        htxt = hf.read_text(encoding="utf-8")
        if "hostnossl" not in htxt or "reject" not in htxt:
            errors.append(f"{hf}: pg_hba.conf must explicitly reject hostnossl connections")

    return errors
