"""Explicit lifecycle orchestration (validate -> render -> pki -> pull -> provision -> migrate -> up/down/status/doctor/backup).

Design invariants:
  - External PostgreSQL and NATS instances are NEVER started, stopped, deleted, or backed up.
  - Routine `up` NEVER runs schema migrations (`migrate` is always explicit).
  - Never mounts container engine socket or runs privileged containers.
  - Security OpenBao init/unseal uses GPG-encrypted shares or delegates to security.lifecycle_command.
"""

from __future__ import annotations

import json
import os
import shutil
import ssl
import subprocess
import tarfile
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any, Callable

from . import openbao
from .constants import BACKEND_WORKER_SPECS
from .pki import init_pki
from .render_infra import render_infra
from .render_ingress import render_ingress
from .render_services import render_backend, render_core, render_frontend, render_security
from .schema import LoadedConfig
from .verify import verify_rendered_dir

Runner = Callable[..., subprocess.CompletedProcess]


def _default_run(cmd: list[str], *, check: bool = True, env: dict[str, str] | None = None, input_bytes: bytes | None = None) -> subprocess.CompletedProcess:
    proc = subprocess.run(cmd, input=input_bytes, check=False, env=env, text=input_bytes is None, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    if check and proc.returncode != 0:
        err = proc.stderr if isinstance(proc.stderr, str) else (proc.stderr or b"").decode("utf-8", errors="replace")
        out = proc.stdout if isinstance(proc.stdout, str) else (proc.stdout or b"").decode("utf-8", errors="replace")
        detail = err.strip() or out.strip() or f"exit {proc.returncode}"
        raise RuntimeError(f"command failed ({proc.returncode}): {' '.join(cmd)}\n{detail}")
    return proc


def _quadlet_dest(cfg: LoadedConfig) -> Path:
    xdg_cfg = Path(os.environ.get("XDG_CONFIG_HOME") or (Path.home() / ".config"))
    return xdg_cfg / "containers/systemd" / cfg.platform["name"]


def build_plan(cfg: LoadedConfig) -> dict[str, Any]:
    pname = cfg.platform["name"]
    pg_managed = sorted(cfg.managed_pg().keys())
    pg_external = sorted(k for k, v in cfg.pg_instances.items() if v["mode"] == "external")
    nats_managed = sorted(cfg.managed_nats().keys())
    nats_external = sorted(k for k, v in cfg.nats_instances.items() if v["mode"] == "external")

    start_order: list[str] = [f"{cfg.platform['network_name']}-network.service"]
    for pg in pg_managed:
        start_order.append(f"{pname}-pg-{pg}.service")
    for nt in nats_managed:
        start_order.append(f"{pname}-nats-{nt}.service")
    if cfg.services["security"]["enabled"]:
        start_order.append(f"{pname}-security-openbao.service")
        start_order.append(f"{pname}-security-keycloak.service")
        if cfg.services["security"]["enable_step_ca"]:
            start_order.append(f"{pname}-security-step-ca.service")
    if cfg.services["core"]["enabled"]:
        if cfg.services["core"]["direct_ingestion"]:
            start_order.extend([f"{pname}-core-clamd.service", f"{pname}-core-scan.service", f"{pname}-core-decode.service"])
        start_order.append(f"{pname}-core-app.service")
    if cfg.services["backend"]["enabled"]:
        start_order.extend([f"{pname}-backend-api.service", f"{pname}-backend-coordinator.service", f"{pname}-backend-outbox.service"])
        for w in cfg.services["backend"]["workers"]:
            start_order.append(f"{pname}-backend-{w}.service")
    if cfg.services["frontend"]["enabled"]:
        start_order.append(f"{pname}-frontend.service")
    if cfg.ingress["enabled"]:
        start_order.append(f"{pname}-caddy.service")

    images: list[str] = []
    for pg in pg_managed:
        images.append(cfg.lock.infra_ref(cfg.pg_instances[pg]["image_ref"]))
    for nt in nats_managed:
        images.append(cfg.lock.infra_ref(cfg.nats_instances[nt]["image_ref"]))
    if cfg.services["security"]["enabled"]:
        images.append(cfg.lock.infra_ref("openbao"))
        images.append(cfg.lock.service_ref("security-keycloak"))
        if cfg.services["security"]["enable_step_ca"]:
            images.append(cfg.lock.service_ref("security-step-ca"))
    if cfg.services["core"]["enabled"]:
        images.append(cfg.lock.service_ref("core"))
        if cfg.services["core"]["direct_ingestion"]:
            images.append(cfg.lock.infra_ref("clamav"))
            images.append(cfg.lock.service_ref("core-ingestion"))
    if cfg.services["backend"]["enabled"]:
        for role in ("api", "coordinator", "outbox", "migrate", *cfg.services["backend"]["workers"]):
            images.append(cfg.lock.service_ref(f"backend-{role}"))
    if cfg.services["frontend"]["enabled"]:
        images.append(cfg.lock.service_ref("frontend"))
    if cfg.ingress["enabled"]:
        images.append(cfg.lock.infra_ref("caddy"))

    return {
        "platform": pname,
        "channel": cfg.lock.channel,
        "release": cfg.lock.release,
        "managed_postgres": pg_managed,
        "external_postgres_excluded": pg_external,
        "managed_nats": nats_managed,
        "external_nats_excluded": nats_external,
        "start_order": start_order,
        "images": list(dict.fromkeys(images)),
        "warnings": cfg.warnings,
    }


def render_all(cfg: LoadedConfig, out_dir: Path | None = None) -> dict[str, Any]:
    target = out_dir or cfg.paths.config_out_dir
    if target.exists():
        # Clean only our rendered quadlet/configs subdirs safely
        for sub in ("quadlet", "configs"):
            sp = target / sub
            if sp.is_dir():
                shutil.rmtree(sp)
    target.mkdir(parents=True, exist_ok=True)
    os.chmod(target, 0o700)

    results = {
        "infra": render_infra(cfg, target),
        "security": render_security(cfg, target),
        "core": render_core(cfg, target),
        "backend": render_backend(cfg, target),
        "frontend": render_frontend(cfg, target),
        "ingress": render_ingress(cfg, target),
    }

    manifest = {
        "platform": cfg.platform["name"],
        "channel": cfg.lock.channel,
        "release": cfg.lock.release,
        "output_dir": str(target),
        "units": [u for section in results.values() for u in section["units"]],
        "configs": [c for section in results.values() for c in section["configs"]],
    }
    (target / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")

    # Always run static security baseline check immediately on render
    allow_non_lb = cfg.ingress["bind_host"] not in ("127.0.0.1", "::1")
    errors = verify_rendered_dir(target, allow_non_loopback_ingress=allow_non_lb)
    if errors:
        raise RuntimeError("rendered Quadlet security baseline failed:\n  - " + "\n  - ".join(errors))
    return manifest


def install_quadlets(cfg: LoadedConfig, *, run: Runner = _default_run) -> Path:
    src = cfg.paths.config_out_dir / "quadlet"
    if not src.is_dir():
        raise RuntimeError(f"rendered Quadlets not found at {src}; run `make render` first")
    dest = _quadlet_dest(cfg)
    dest.parent.mkdir(parents=True, exist_ok=True)
    if dest.is_symlink():
        raise RuntimeError(f"refusing to overwrite symlinked Quadlet destination: {dest}")
    if dest.exists():
        marker = dest / ".booeluo-managed"
        if not marker.is_file() or f"platform={cfg.platform['name']}" not in marker.read_text(encoding="utf-8"):
            raise RuntimeError(f"existing directory {dest} is not owned by platform {cfg.platform['name']!r}")
        shutil.rmtree(dest)
    shutil.copytree(src, dest)
    (dest / ".booeluo-managed").write_text(f"platform={cfg.platform['name']}\n", encoding="utf-8")
    run(["systemctl", "--user", "daemon-reload"], check=True)
    return dest


def pull_images(cfg: LoadedConfig, *, run: Runner | None = None) -> list[str]:
    plan = build_plan(cfg)
    images = plan["images"]
    total = len(images)
    for idx, ref in enumerate(images, start=1):
        print(f"[{idx}/{total}] podman pull {ref}", flush=True)
        if run is None:
            proc = subprocess.run(["podman", "pull", ref], check=False)
            if proc.returncode != 0:
                raise RuntimeError(f"podman pull failed ({proc.returncode}): {ref}")
        else:
            run(["podman", "pull", ref], check=True)
    return images


def _wait_for_postgres(pg_container: str, *, timeout_sec: int = 90, run: Runner = _default_run) -> None:
    deadline = time.monotonic() + timeout_sec
    last_err = ""
    print(f"==> Waiting for {pg_container} (up to {timeout_sec}s)...", flush=True)
    while time.monotonic() < deadline:
        tcp = run(["podman", "exec", "-u", "postgres", pg_container, "pg_isready", "-h", "127.0.0.1", "-p", "5432", "-U", "postgres"], check=False)
        sock = run(["podman", "exec", "-u", "postgres", pg_container, "pg_isready", "-h", "/var/run/postgresql", "-U", "postgres"], check=False)
        if tcp.returncode == 0 and sock.returncode == 0:
            probe = run(["podman", "exec", "-u", "postgres", pg_container, "psql", "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-tAc", "SELECT 1"], check=False)
            if probe.returncode == 0 and (probe.stdout or "").strip() == "1":
                print(f"    {pg_container} ready", flush=True)
                return
            last_err = (probe.stderr or probe.stdout or "").strip()
        else:
            last_err = ((tcp.stderr or tcp.stdout or "").strip() or (sock.stderr or sock.stdout or "").strip())
        time.sleep(2)
    logs = run(["podman", "logs", "--tail", "40", pg_container], check=False)
    log_text = (logs.stdout or "") + (logs.stderr or "")
    if not log_text.strip():
        j = run(["journalctl", "--user", "-u", f"{pg_container}.service", "-n", "40", "--no-pager"], check=False)
        log_text = (j.stdout or "") + (j.stderr or "")
    raise RuntimeError(
        f"{pg_container} did not become ready within {timeout_sec}s (last error: {last_err or 'unknown'})\n"
        f"--- recent logs ({pg_container}) ---\n{log_text.strip()}"
    )


def _psql_exec(pg_container: str, sql_path: Path, *, db: str = "postgres", run: Runner = _default_run) -> None:
    sql_bytes = sql_path.read_bytes()
    proc = run(["podman", "exec", "-i", "-u", "postgres", pg_container, "psql", "-v", "ON_ERROR_STOP=1", "-d", db], check=False, input_bytes=sql_bytes)
    if proc.returncode != 0:
        err = proc.stderr if isinstance(proc.stderr, str) else (proc.stderr or b"").decode("utf-8", errors="replace")
        out = proc.stdout if isinstance(proc.stdout, str) else (proc.stdout or b"").decode("utf-8", errors="replace")
        raise RuntimeError(f"psql failed ({proc.returncode}) on {pg_container} ({sql_path.name}):\n{err.strip() or out.strip() or '(no output)'}")


def provision(cfg: LoadedConfig, *, run: Runner = _default_run) -> dict[str, list[str]]:
    pname = cfg.platform["name"]
    done: list[str] = []
    skipped_ext: list[str] = []
    cfg_root = cfg.paths.config_out_dir / "configs"
    for pg_name, inst in cfg.pg_instances.items():
        if inst["mode"] == "external":
            skipped_ext.append(f"postgres:{pg_name}")
            continue
        pg_container = f"{pname}-pg-{pg_name}"
        print(f"==> Starting {pg_container}.service", flush=True)
        run(["systemctl", "--user", "start", f"{pg_container}.service"], check=True)
        sql_files = [
            cfg_root / f"postgres-{pg_name}" / s
            for s in ("provision-security.sql", "provision-core.sql", "provision-backend.sql")
            if (cfg_root / f"postgres-{pg_name}" / s).is_file()
        ]
        _wait_for_postgres(pg_container, run=run)
        for sql_file in sql_files:
            print(f"==> Applying {sql_file.name} on {pg_container}", flush=True)
            _psql_exec(pg_container, sql_file, run=run)
            done.append(f"{pg_name}:{sql_file.name}")
    for nt_name, inst in cfg.nats_instances.items():
        if inst["mode"] == "external":
            skipped_ext.append(f"nats:{nt_name}")
            continue
        print(f"==> Starting {pname}-nats-{nt_name}.service", flush=True)
        run(["systemctl", "--user", "start", f"{pname}-nats-{nt_name}.service"], check=True)
        done.append(f"nats:{nt_name}:started (use nats_provision cert for stream/consumer topology)")
    return {"provisioned": done, "external_skipped": skipped_ext}


def migrate(cfg: LoadedConfig, *, run: Runner = _default_run) -> list[str]:
    """Explicit one-shot migrations using migrator identity (NEVER called by routine `up`)."""
    executed: list[str] = []
    net_name = cfg.platform["network_name"]
    z_shared = cfg.label_flag(shared=True)
    z_priv = cfg.label_flag(shared=False)

    if cfg.services["backend"]["enabled"]:
        be_cfg = cfg.paths.config_out_dir / "configs/backend/migrate.yaml"
        rt_be = cfg.paths.runtime_dir / "backend"
        img = cfg.lock.service_ref("backend-migrate")
        cmd = [
            "podman", "run", "--rm",
            f"--network={net_name}",
            "--user=1000:1000", "--userns=keep-id:uid=1000,gid=1000",
            "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges:true",
            "--ulimit=core=0:0", "--pids-limit=64", "--memory=256m",
            "-e=BOOELUO_CONFIG=/etc/booeluo/config.yaml",
            f"-v={be_cfg}:/etc/booeluo/config.yaml:ro{z_priv}",
            f"-v={rt_be}/tls:/run/tls:ro{z_shared}",
            f"-v={rt_be}/secrets:/run/secrets:ro{z_shared}",
            f"-v={rt_be}/tls/db-migrator.crt:/run/db-migrator/client.crt:ro{z_shared}",
            f"-v={rt_be}/tls/db-migrator.key:/run/db-migrator/client.key:ro{z_shared}",
            img,
        ]
        run(cmd, check=True)
        executed.append("backend-migrate")

    if cfg.services["core"]["enabled"]:
        core_env = cfg.paths.config_out_dir / "configs/core/core.env"
        rt_core_mig = cfg.paths.runtime_dir / "core/migrator"
        img = cfg.lock.service_ref("core")
        cmd = [
            "podman", "run", "--rm",
            f"--network={net_name}",
            "--user=1000:1000", "--userns=keep-id:uid=1000,gid=1000",
            "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges:true",
            "--tmpfs=/tmp:rw,nosuid,nodev,noexec,size=128m,mode=1777",
            "--tmpfs=/app/tmp:rw,nosuid,nodev,noexec,size=64m,mode=1777",
            "--tmpfs=/app/log:rw,nosuid,nodev,noexec,size=32m,mode=1777",
            f"--env-file={core_env}",
            "-e=CORE_RUNTIME_STRICT=0",
            f"-v={rt_core_mig}:/run/core:ro{z_shared}",
            img,
            "bundle", "exec", "rails", "db:migrate",
        ]
        run(cmd, check=True)
        executed.append("core-migrate")

    return executed


def up(cfg: LoadedConfig, *, run: Runner = _default_run) -> dict[str, Any]:
    """Start managed units in dependency order (NO migrations, NO external infra touched)."""
    plan = build_plan(cfg)
    started: list[str] = []
    for unit in plan["start_order"]:
        if unit.endswith("-network.service"):
            continue
        run(["systemctl", "--user", "start", unit], check=True)
        started.append(unit)
        # Attempt OpenBao unseal automatically right after OpenBao container starts
        if unit.endswith("-security-openbao.service") and cfg.services["security"]["enabled"]:
            try:
                openbao.unseal(cfg)
            except openbao.OpenBaoError:
                # Non-fatal during first bootstrap before `openbao init` has run
                pass
    return {"started": started, "external_excluded": [*plan["external_postgres_excluded"], *plan["external_nats_excluded"]]}


def down(cfg: LoadedConfig, *, run: Runner = _default_run) -> dict[str, Any]:
    """Stop managed units in reverse order (preserves all volumes, keys, and external infra)."""
    plan = build_plan(cfg)
    stopped: list[str] = []
    for unit in reversed(plan["start_order"]):
        if unit.endswith("-network.service"):
            continue
        run(["systemctl", "--user", "stop", unit], check=False)
        stopped.append(unit)
    return {"stopped": stopped, "external_preserved": [*plan["external_postgres_excluded"], *plan["external_nats_excluded"]]}


def restart(cfg: LoadedConfig, *, run: Runner = _default_run) -> dict[str, Any]:
    down(cfg, run=run)
    return up(cfg, run=run)


def status(cfg: LoadedConfig, *, run: Runner = _default_run) -> dict[str, Any]:
    plan = build_plan(cfg)
    unit_states: dict[str, str] = {}
    for unit in plan["start_order"]:
        if unit.endswith("-network.service"):
            continue
        proc = run(["systemctl", "--user", "is-active", unit], check=False)
        unit_states[unit] = proc.stdout.strip() if isinstance(proc.stdout, str) else "unknown"
    return {
        "platform": cfg.platform["name"],
        "channel": cfg.lock.channel,
        "release": cfg.lock.release,
        "units": unit_states,
        "external_postgres": plan["external_postgres_excluded"],
        "external_nats": plan["external_nats_excluded"],
        "warnings": cfg.warnings,
    }


def check_clamav_freshness(cfg: LoadedConfig, max_age_hours: int = 48) -> dict[str, Any]:
    db_dir = cfg.paths.clamav_signatures_dir
    if not db_dir.is_dir():
        return {"ok": False, "reason": f"signature directory missing: {db_dir}"}
    cvds = list(db_dir.glob("*.cvd")) + list(db_dir.glob("*.cld"))
    if not cvds:
        return {"ok": False, "reason": f"no .cvd/.cld database files found in {db_dir}"}
    newest = max(p.stat().st_mtime for p in cvds)
    age_hours = (time.time() - newest) / 3600.0
    return {
        "ok": age_hours <= max_age_hours,
        "age_hours": round(age_hours, 2),
        "max_age_hours": max_age_hours,
        "files": sorted(p.name for p in cvds),
    }


def doctor(cfg: LoadedConfig) -> dict[str, Any]:
    checks: list[dict[str, Any]] = []
    for tool in ("podman", "systemctl", "openssl", "jq", "gh", "gpg"):
        found = shutil.which(tool)
        checks.append({"check": f"cli:{tool}", "ok": bool(found), "detail": found or "missing"})

    checks.append({"check": "rootless_uid", "ok": os.getuid() != 0, "detail": f"uid={os.getuid()}"})
    checks.append({"check": "pki_ca_present", "ok": (cfg.paths.pki_dir / "ca.crt").is_file(), "detail": str(cfg.paths.pki_dir / "ca.crt")})

    if cfg.services["core"]["enabled"] and cfg.services["core"]["direct_ingestion"]:
        fresh = check_clamav_freshness(cfg)
        checks.append({"check": "clamav_freshness_48h", "ok": fresh["ok"], "detail": str(fresh)})

    if cfg.services["security"]["enabled"]:
        shares = cfg.paths.unseal_dir / "shares.json.gpg"
        checks.append({
            "check": "openbao_encrypted_shares",
            "ok": shares.is_file() or bool(cfg.services["security"]["lifecycle_command"]),
            "detail": f"delegated={bool(cfg.services['security']['lifecycle_command'])} shares_exists={shares.is_file()}",
        })

    # Verify zero plaintext unseal keys sitting in unseal_dir
    if cfg.paths.unseal_dir.is_dir():
        bad = [p.name for p in cfg.paths.unseal_dir.iterdir() if p.name in ("shares.json", "unseal-keys.json", "root_token")]
        checks.append({"check": "no_plaintext_unseal_files", "ok": not bad, "detail": f"found={bad}"})

    # Verify no root.key leaked into runtime_dir
    leaked = list(cfg.paths.runtime_dir.rglob("root.key")) if cfg.paths.runtime_dir.is_dir() else []
    checks.append({"check": "no_root_key_in_runtime", "ok": not leaked, "detail": f"found={[str(x) for x in leaked]}"})

    # Verify warnings surfaced
    ok = all(c["ok"] for c in checks if not c["check"].startswith(("cli:gh", "cli:jq", "cli:gpg", "pki_", "openbao_")))
    return {"ok": ok, "checks": checks, "warnings": cfg.warnings}


def backup(cfg: LoadedConfig, dest_dir: Path, *, run: Runner = _default_run) -> Path:
    """Create timestamped backup archive of managed PG dumps, configs, and encrypted state metadata."""
    ts = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
    dest_dir.mkdir(parents=True, exist_ok=True)
    os.chmod(dest_dir, 0o700)
    work = dest_dir / f"{cfg.platform['name']}-{ts}"
    work.mkdir(mode=0o700)
    pname = cfg.platform["name"]

    for pg_name, inst in cfg.managed_pg().items():
        dump_file = work / f"pg-{pg_name}.sql"
        proc = run(["podman", "exec", "-u", "postgres", f"{pname}-pg-{pg_name}", "pg_dumpall", "--clean", "--if-exists"], check=True)
        raw = proc.stdout.encode("utf-8") if isinstance(proc.stdout, str) else proc.stdout
        fd = os.open(dump_file, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
        with os.fdopen(fd, "wb") as f:
            f.write(raw)

    archive = dest_dir / f"{cfg.platform['name']}-{ts}.tar.gz"
    with tarfile.open(archive, "w:gz") as tar:
        tar.add(work, arcname=work.name)
        if cfg.source_path.is_file():
            tar.add(cfg.source_path, arcname=f"{work.name}/booeluo.yaml")
        tar.add(cfg.lock.path, arcname=f"{work.name}/{cfg.lock.path.name}")
    os.chmod(archive, 0o600)
    shutil.rmtree(work)
    return archive
