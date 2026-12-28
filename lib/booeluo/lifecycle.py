"""Lifecycle: validate, pull, render, install, provision, migrate, up, down, status, doctor, backup.

  - External PostgreSQL and NATS instances are never started, stopped, provisioned or dumped.
  - `up` never runs migrations.
  - `down` removes containers only; volumes, secrets and certificates stay.
"""

from __future__ import annotations

import base64
import hashlib
import hmac
import http.client
import json
import os
import re
import secrets
import shutil
import ssl
import subprocess
import tarfile
import time
from pathlib import Path
from typing import Any, Callable

from . import security
from .constants import BACKEND_CORE_ROLES, IDENT_RE
from .images import (
    ResolvedImage,
    build_image_specs,
    compare_requested_vs_deployed,
    load_deployed_resolved_images,
    resolve_images,
)
from .paths import PathError, check_private_dir, check_private_file, ensure_private_dir, is_tmpfs, read_env_value
from .pki import days_left
from .render_edge import render_cloudflared, render_mesh
from .render_infra import pg_clients, render_infra
from .render_ingress import render_ingress
from .render_services import render_backend, render_core, render_frontend
from .schema import LoadedConfig
from .secret_store import durable_secrets, read_secret
from .stage import stage
from .verify import verify_rendered_dir

Runner = Callable[..., subprocess.CompletedProcess]


def _default_run(
    cmd: list[str],
    *,
    check: bool = True,
    input_text: str | None = None,
    env: dict[str, str] | None = None,
) -> subprocess.CompletedProcess:
    proc = subprocess.run(cmd, input=input_text, env=env, check=False, text=True, capture_output=True)
    if check and proc.returncode != 0:
        detail = proc.stderr.strip() or proc.stdout.strip() or "(no output)"
        raise RuntimeError(f"command failed ({proc.returncode}): {' '.join(cmd)}\n{detail}")
    return proc


def _quadlet_dest(cfg: LoadedConfig) -> Path:
    base = Path(os.environ.get("XDG_CONFIG_HOME") or (Path.home() / ".config"))
    return base / "containers/systemd" / cfg.platform["name"]


def _say(message: str) -> None:
    print(f"==> {message}", flush=True)


# --- plan ---------------------------------------------------------------------------------


def _used_pg(cfg: LoadedConfig) -> list[str]:
    return [name for name in cfg.managed_pg() if pg_clients(cfg, name)]


def build_plan(cfg: LoadedConfig) -> dict[str, Any]:
    pname, svc = cfg.platform["name"], cfg.services
    infra = [f"{pname}-pg-{n}" for n in _used_pg(cfg)] + [f"{pname}-nats-{n}" for n in cfg.managed_nats()]
    specs = build_image_specs(cfg)
    image_plan = compare_requested_vs_deployed(cfg)
    apps: list[str] = []
    if svc["core"]["enabled"]:
        if svc["core"]["direct_ingestion"]:
            apps += [f"{pname}-core-{role}" for role in ("clamd", "scan", "decode")]
        apps.append(f"{pname}-core-app")
    if svc["backend"]["enabled"]:
        roles = [*BACKEND_CORE_ROLES, *svc["backend"]["workers"]]
        apps += [f"{pname}-backend-{role}" for role in roles]
    if svc["frontend"]["enabled"]:
        apps.append(f"{pname}-frontend")
    if cfg.ingress["enabled"]:
        apps.append(f"{pname}-caddy")
    if cfg.edge["cloudflared"]["enabled"]:
        apps.append(f"{pname}-cloudflared")
    if cfg.mesh["enabled"]:
        apps.insert(0, f"{pname}-kuma-dp")
    return {
        "platform": pname,
        "channel": cfg.platform["channel"],
        "release": cfg.platform["release"],
        "infrastructure": infra,
        "security": svc["security"]["mode"] if svc["security"]["enabled"] else "disabled",
        "services": apps,
        "external_postgres_excluded": sorted(k for k, v in cfg.pg_instances.items() if v["mode"] == "external"),
        "external_nats_excluded": sorted(k for k, v in cfg.nats_instances.items() if v["mode"] == "external"),
        "images": list(dict.fromkeys(s.requested for s in specs.values())),
        "image_plan": image_plan,
        "warnings": cfg.warnings,
    }


def preflight(cfg: LoadedConfig, *, will_prepare: bool = False) -> list[str]:
    """Problems only the operator can fix, collected before anything is changed."""
    problems = [f"{tool} is not installed" for tool in ("podman", "systemctl", "openssl", *(["gpg"] if cfg.delegated_security else [])) if not shutil.which(tool)]
    if os.getuid() == 0:
        problems.append("run as a normal user: rootless Podman only")
    if remote := [k for k in ("CONTAINER_HOST", "CONTAINER_CONNECTION") if os.environ.get(k)]:
        problems.append(f"unset {' and '.join(remote)}: only the local rootless Podman is supported")
    if problems:  # the checks below need these tools
        return problems
    if not is_tmpfs(cfg.paths.runtime_dir):
        problems.append(f"paths.runtime_dir must be on tmpfs: {cfg.paths.runtime_dir}")
    problems += security.preflight(cfg, will_prepare=will_prepare)

    def attempt(check: Callable[[], Any]) -> None:
        try:
            check()
        except (PathError, OSError) as exc:
            problems.append(str(exc))

    ing, tunnel = cfg.ingress, cfg.edge["cloudflared"]
    if ing["enabled"] and ing["tls_mode"] == "cf_dns":
        attempt(lambda: read_env_value(cfg.host_path(ing["cf_dns"]["env_file"], "env_file"), ("CF_API_TOKEN",), "ingress.cf_dns.env_file"))
    if ing["enabled"] and ing["tls_mode"] == "manual":
        attempt(lambda: check_private_file(cfg.host_path(ing["key_file"], "key_file"), "ingress.key_file"))
    if tunnel["enabled"]:
        attempt(lambda: read_env_value(cfg.host_path(tunnel["env_file"], "env_file"),
                                       ("TUNNEL_TOKEN", "CLOUDFLARE_TUNNEL_TOKEN"), "edge.cloudflared.env_file"))
    if cfg.services["core"]["enabled"] and cfg.services["core"]["direct_ingestion"]:
        fresh = check_clamav_freshness(cfg)
        if not fresh["ok"] and not will_prepare:
            problems.append(f"ClamAV signatures are missing or stale; run `make clamav-update` ({fresh})")
    return problems


# --- render and install -------------------------------------------------------------------


def render_all(cfg: LoadedConfig, out_dir: Path | None = None) -> dict[str, Any]:
    target = (out_dir or cfg.paths.rendered_dir).absolute()
    target.mkdir(parents=True, exist_ok=True)
    os.chmod(target, 0o700)
    results = [render(cfg, target) for render in (
        render_infra, render_core, render_backend, render_frontend, render_ingress, render_cloudflared, render_mesh)]
    manifest = {
        "platform": cfg.platform["name"],
        "channel": cfg.platform["channel"],
        "release": cfg.platform["release"],
        "output_dir": str(target),
        "units": [u for r in results for u in r["units"]],
        "configs": [c for r in results for c in r["configs"]],
    }
    # Files are rewritten in place, because running containers have them mounted; only leftovers go.
    expected = {target / "quadlet" / u for u in manifest["units"]} | {target / "configs" / c for c in manifest["configs"]}
    for sub in ("quadlet", "configs"):
        for path in (target / sub).rglob("*"):
            if path.is_file() and path not in expected:
                path.unlink()
    (target / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
    _audit(cfg, target)
    return manifest


def _audit(cfg: LoadedConfig, rendered: Path) -> None:
    errors = verify_rendered_dir(rendered, allow_non_loopback_ingress=cfg.ingress["bind_host"] not in ("127.0.0.1", "::1"))
    if errors:
        raise RuntimeError("rendered files fail the security audit:\n  - " + "\n  - ".join(errors))


def _orphans(cfg: LoadedConfig, keep: set[str]) -> list[str]:
    """Installed container units that the given set no longer contains."""
    return sorted(p.stem for p in _quadlet_dest(cfg).glob("*.container") if p.stem not in keep)


def install_quadlets(cfg: LoadedConfig, *, run: Runner = _default_run) -> Path:
    src = cfg.paths.rendered_dir / "quadlet"
    if not src.is_dir():
        raise RuntimeError(f"no rendered Quadlets at {src}; run `make render` first")
    _audit(cfg, cfg.paths.rendered_dir)
    dest = _quadlet_dest(cfg)
    dest.parent.mkdir(parents=True, exist_ok=True)
    if dest.is_symlink():
        raise RuntimeError(f"refusing to replace symlinked Quadlet directory: {dest}")
    if dest.exists():
        marker = dest / ".booeluo-managed"
        if not marker.is_file() or f"platform={cfg.platform['name']}" not in marker.read_text(encoding="utf-8"):
            raise RuntimeError(f"{dest} exists but was not installed by platform {cfg.platform['name']!r}")
        # Once its file is gone, systemd can no longer stop a unit cleanly.
        for unit in _orphans(cfg, {p.stem for p in src.glob("*.container")}):
            _say(f"stop {unit}, no longer configured")
            run(["systemctl", "--user", "stop", f"{unit}.service"], check=False)
        shutil.rmtree(dest)
    shutil.copytree(src, dest)
    (dest / ".booeluo-managed").write_text(f"platform={cfg.platform['name']}\n", encoding="utf-8")
    run(["systemctl", "--user", "daemon-reload"])
    return dest


def pull_images(cfg: LoadedConfig, *, run: Runner = _default_run) -> dict[str, ResolvedImage]:
    """Resolve, pull (per imagePullPolicy), inspect, verify provenance, and persist resolved-images.json."""
    return resolve_images(cfg, run=run, persist=True)


# --- provision and migrate ----------------------------------------------------------------


def _outdated(cfg: LoadedConfig, unit_file: Path, container: str, run: Runner) -> bool:
    """True when a mounted certificate, secret or configuration is newer than the running container."""
    proc = run(["podman", "inspect", "--type", "container", "--format", "{{.State.Running}} {{.State.StartedAt.Unix}}", container], check=False)
    state = proc.stdout.split()
    if proc.returncode or state[:1] != ["true"] or not unit_file.is_file():
        return False
    ours = (cfg.paths.runtime_dir, cfg.paths.rendered_dir)
    sources = [Path(m) for m in re.findall(r"^(?:Volume|EnvironmentFile)=(/[^:\n]+)", unit_file.read_text(encoding="utf-8"), re.MULTILINE)]
    files = [unit_file]
    for source in sources:
        if any(source.is_relative_to(base) for base in ours):
            files += [p for p in source.rglob("*") if p.is_file()] if source.is_dir() else [source]
    # Compare whole seconds; an equal second counts as newer, at worst one extra restart.
    return any(int(p.stat().st_mtime) >= int(state[1]) for p in files if p.exists())


def _start(cfg: LoadedConfig, units: list[str], run: Runner) -> None:
    for unit in units:
        action = "restart" if _outdated(cfg, _quadlet_dest(cfg) / f"{unit}.container", unit, run) else "start"
        _say(f"{action} {unit}")
        proc = run(["systemctl", "--user", action, f"{unit}.service"], check=False)
        if proc.returncode:
            logs = run(["journalctl", "--user", "-u", f"{unit}.service", "-n", "25", "--no-pager", "-o", "cat"], check=False)
            raise RuntimeError(f"{unit} did not start: {(proc.stderr or '').strip()}\n{(logs.stdout or '').strip()}")


def _repair_networks(cfg: LoadedConfig, run: Runner) -> None:
    """After `podman network prune` systemd still believes the networks exist and never recreates them."""
    folders = [_quadlet_dest(cfg), *([security.installed_dir(cfg)] if cfg.delegated_security else [])]
    for unit in [p for folder in folders for p in sorted(folder.glob("*.network"))]:
        name = re.search(r"^NetworkName=(\S+)", unit.read_text(encoding="utf-8"), re.MULTILINE)
        network, service = name.group(1) if name else f"systemd-{unit.stem}", f"{unit.stem}-network.service"
        if (run(["podman", "network", "exists", network], check=False).returncode == 1
                and run(["systemctl", "--user", "is-active", service], check=False).stdout.strip() == "active"):
            _say(f"network {network} was deleted; creating it again")
            run(["systemctl", "--user", "stop", service], check=False)


def _psql(container: str, sql: str, run: Runner) -> str:
    """SQL travels on stdin: arguments would be visible in the process list."""
    return run(["podman", "exec", "-i", "-u", "postgres", container, "psql", "-X", "-q", "-tA", "-v", "ON_ERROR_STOP=1",
                "-d", "postgres"], input_text=sql).stdout


def _wait_for_postgres(container: str, run: Runner, timeout: int = 90) -> None:
    deadline = time.monotonic() + timeout
    while True:
        # initdb runs a temporary server without TCP, so ask over TCP for the real one.
        ready = run(["podman", "exec", "-u", "postgres", container, "pg_isready", "-q", "-h", "127.0.0.1"], check=False)
        if ready.returncode == 0:
            return
        if time.monotonic() >= deadline:
            logs = run(["podman", "logs", "--tail", "30", container], check=False)
            raise RuntimeError(f"{container} was not ready after {timeout}s\n{logs.stdout or ''}{logs.stderr or ''}")
        time.sleep(1)


def scram_verifier(password: str, *, salt: bytes | None = None, iterations: int = 4096) -> str:
    """PostgreSQL's stored form, so that the password itself never reaches the server log."""
    salt = salt or secrets.token_bytes(16)
    salted = hashlib.pbkdf2_hmac("sha256", password.encode("utf-8"), salt, iterations)
    stored = hashlib.sha256(hmac.new(salted, b"Client Key", hashlib.sha256).digest()).digest()
    server = hmac.new(salted, b"Server Key", hashlib.sha256).digest()
    b64 = lambda raw: base64.b64encode(raw).decode("ascii")  # noqa: E731
    return f"SCRAM-SHA-256${iterations}:{b64(salt)}${b64(stored)}:{b64(server)}"


def provision(cfg: LoadedConfig, *, run: Runner = _default_run) -> list[str]:
    """Start managed databases and NATS, then apply roles, databases and passwords."""
    stage_all(cfg)
    _repair_networks(cfg, run)
    pname, done = cfg.platform["name"], []
    for pg_name in _used_pg(cfg):
        container = f"{pname}-pg-{pg_name}"
        _start(cfg, [container], run)
        _wait_for_postgres(container, run)
        for svc, _, roles in pg_clients(cfg, pg_name):
            sql = cfg.paths.rendered_dir / f"configs/postgres-{pg_name}/provision-{svc}.sql"
            _say(f"provisioning {svc} on {container}")
            _psql(container, sql.read_text(encoding="utf-8"), run)
            if cfg.pg_instances[pg_name]["auth_mode"] == "scram":
                names = (f"pg-{pg_name}-migrator.password", f"pg-{pg_name}.password")
                _psql(container, "SET log_statement = 'none';\n" + "".join(
                    f"ALTER ROLE {role} PASSWORD '{scram_verifier(read_secret(cfg, name))}';\n"
                    for role, name in zip(roles, names, strict=True)), run)
            done.append(f"{pg_name}:{svc}")
    nats = [f"{pname}-nats-{n}" for n in cfg.managed_nats()]
    _start(cfg, nats, run)
    _wait_healthy(nats, run)
    return done


def _oneshot(cfg: LoadedConfig, image: str, options: list[str], args: list[str], run: Runner, *, egress: bool) -> None:
    nets = [cfg.platform["network_name"]] + ([f"{cfg.platform['name']}-egress"] if egress else [])
    # Unlike a .container Quadlet, this direct Podman invocation does not
    # automatically start its .network dependencies. A sync may have just
    # introduced egress, or the operator may have pruned an idle network.
    _repair_networks(cfg, run)
    _start(cfg, [f"{net}-network" for net in nets], run)
    for net in nets:
        run(["podman", "network", "exists", net])
    run([
        "podman", "run", "--rm", "--pull=never", f"--network={','.join(nets)}",
        "--user=1000:1000", "--userns=keep-id:uid=1000,gid=1000",
        "--read-only", "--read-only-tmpfs=false", "--cap-drop=ALL", "--security-opt=no-new-privileges",
        "--ulimit=core=0:0", "--pids-limit=128", "--memory=512m",
        "--tmpfs=/tmp:rw,nosuid,nodev,noexec,size=128m,mode=1777",
        *options, image, *args,
    ])


def migrate(cfg: LoadedConfig, *, run: Runner = _default_run) -> list[str]:
    """One-shot schema migrations with the migrator identity. `up` never calls this."""
    executed = []
    configs, rt = cfg.paths.rendered_dir / "configs", cfg.paths.runtime_dir
    priv, shared = cfg.label_flag(), cfg.label_flag(shared=True)
    if cfg.services["backend"]["enabled"]:
        _say("migrating Backend and creating its JetStream topology")
        _oneshot(cfg, cfg.resolved_ref("backend-migrate"), [
            "-e=BOOELUO_CONFIG=/etc/booeluo/config.yaml",
            f"-v={configs}/backend/migrate.yaml:/etc/booeluo/config.yaml:ro{priv}",
            f"-v={rt}/backend/tls:/run/tls:ro{shared}",
            f"-v={rt}/backend/secrets:/run/secrets:ro{shared}",
            f"-v={rt}/backend/migrator:/run/migrator:ro{priv}",
            f"-v={rt}/backend/nats/nats_provision:/run/nats-client:ro{priv}",
        ], ["-provision-nats", "-seed-profiles"], run, egress=cfg.needs_egress("backend"))
        executed.append("backend")
    if cfg.services["core"]["enabled"]:
        _say("migrating Core")
        core = cfg.services["core"]
        _oneshot(cfg, cfg.resolved_ref("core"), [
            f"-e=CORE_DB_MODE={cfg.pg_instances[core['postgres_instance']]['mode']}",
            "--tmpfs=/app/tmp:rw,nosuid,nodev,noexec,size=64m,mode=1777",
            "--tmpfs=/app/log:rw,nosuid,nodev,noexec,size=32m,mode=1777",
            f"-v={rt}/core/migrator:/run/core:ro{priv}",
        ], ["--migrate"], run, egress=cfg.needs_egress("core"))
        executed.append("core")
    return executed


# --- up, down, status ---------------------------------------------------------------------


def stage_all(cfg: LoadedConfig) -> None:
    problems = preflight(cfg)
    if problems:
        raise RuntimeError("not ready:\n  - " + "\n  - ".join(problems))
    staged = stage(cfg)
    if cfg.delegated_security:
        security.stage_security(staged)


def _wait_healthy(units: list[str], run: Runner, timeout: int = 150) -> None:
    deadline = time.monotonic() + timeout
    pending = list(units)
    while pending:
        waiting = []
        for unit in pending:
            state = run(["podman", "inspect", "--format",
                         "{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}}", unit], check=False).stdout.split()
            if state[:1] != ["running"] or (len(state) > 1 and state[1] != "healthy"):
                waiting.append(unit)
        if waiting and time.monotonic() >= deadline:
            raise RuntimeError(f"not healthy after {timeout}s: {', '.join(waiting)} (journalctl --user -u <name>)")
        pending = waiting
        if pending:
            time.sleep(2)


def _core_answers(cfg: LoadedConfig) -> bool:
    """Core has no container health check, so ask its readiness endpoint over mTLS."""
    pki = cfg.paths.pki_dir
    client = next((pki / c for c in ("frontend/frontend-client", "backend/workload") if (pki / f"{c}.crt").is_file()), None)
    if client is None:
        return True
    context = ssl.create_default_context(cafile=str(pki / "ca.crt"))
    context.load_cert_chain(client.with_suffix(".crt"), client.with_suffix(".key"))
    connection = http.client.HTTPSConnection("127.0.0.1", cfg.services["core"]["port"], timeout=5, context=context)
    try:
        connection.request("GET", "/core/v1/readiness")
        return connection.getresponse().status < 500
    except (OSError, http.client.HTTPException):
        return False
    finally:
        connection.close()


def _wait_for_core(cfg: LoadedConfig, timeout: int = 90) -> None:
    deadline = time.monotonic() + timeout
    while not _core_answers(cfg):
        if time.monotonic() >= deadline:
            raise RuntimeError(f"Core did not answer within {timeout}s (journalctl --user -u {cfg.platform['name']}-core-app)")
        time.sleep(1)


def up(cfg: LoadedConfig, *, run: Runner = _default_run) -> dict[str, Any]:
    """Stage certificates and secrets, then start infrastructure, Security and services."""
    stage_all(cfg)
    _repair_networks(cfg, run)
    plan = build_plan(cfg)
    _start(cfg, [f"{cfg.platform['network_name']}-network"], run)
    _start(cfg, plan["infrastructure"], run)
    for name in _used_pg(cfg):
        _wait_for_postgres(f"{plan['platform']}-pg-{name}", run)
    if cfg.delegated_security:
        changed = security.install_units(cfg)
        outdated = changed or any(_outdated(cfg, unit, f"systemd-{unit.stem}", run) for unit in security.unit_files(cfg))
        _say("Security units are " + ("new or changed" if outdated else "current"))
        security.require(cfg, "restart" if outdated else "up")
    _start(cfg, plan["services"], run)
    _say("waiting for health checks")
    _wait_healthy([*plan["infrastructure"], *plan["services"]], run)
    if cfg.services["core"]["enabled"]:
        _wait_for_core(cfg)
    return {"started": [*plan["infrastructure"], *plan["services"]], "security": plan["security"]}


def down(cfg: LoadedConfig, *, run: Runner = _default_run) -> dict[str, Any]:
    plan = build_plan(cfg)
    infra = plan["infrastructure"][::-1]
    services = [*plan["services"][::-1], *_orphans(cfg, {*plan["services"], *infra})]

    def stop(units: list[str]) -> None:
        for unit in units:
            run(["systemctl", "--user", "stop", f"{unit}.service"], check=False)

    stop(services)
    try:
        if cfg.delegated_security and security.config_path(cfg).is_file():
            security.require(cfg, "down")
    finally:
        stop(infra)
    return {"stopped": [*services, *infra], "security": plan["security"]}


def restart(cfg: LoadedConfig, *, run: Runner = _default_run) -> dict[str, Any]:
    down(cfg, run=run)
    return up(cfg, run=run)


def status(cfg: LoadedConfig, *, run: Runner = _default_run) -> dict[str, Any]:
    plan = build_plan(cfg)
    out: dict[str, Any] = {
        "platform": plan["platform"], "channel": plan["channel"], "release": plan["release"],
        "units": {u: run(["systemctl", "--user", "is-active", f"{u}.service"], check=False).stdout.strip()
                  for u in [*plan["infrastructure"], *plan["services"]]},
        "images": plan["image_plan"],
        "external": [*plan["external_postgres_excluded"], *plan["external_nats_excluded"]],
        "warnings": cfg.warnings,
    }
    if cfg.delegated_security:
        if security.config_path(cfg).is_file():
            proc = security.lifecycle(cfg, "status", capture=True)
            out["security"] = {"ready": proc.returncode == 0, "detail": (proc.stdout + proc.stderr).strip().splitlines()}
        else:
            out["security"] = {"ready": False, "detail": ["not staged since the last reboot; run `make up`"]}
    out["ready"] = all(s == "active" for s in out["units"].values()) and out.get("security", {"ready": True})["ready"]
    return out


# --- checks and backup --------------------------------------------------------------------


def check_clamav_freshness(cfg: LoadedConfig, max_age_hours: int = 48) -> dict[str, Any]:
    db_dir = cfg.paths.clamav_signatures_dir
    files = [*db_dir.glob("*.cvd"), *db_dir.glob("*.cld")] if db_dir.is_dir() else []
    if not files:
        return {"ok": False, "reason": f"no signature files in {db_dir}"}
    age = (time.time() - max(p.stat().st_mtime for p in files)) / 3600
    return {"ok": age <= max_age_hours, "age_hours": round(age, 2), "max_age_hours": max_age_hours}


def update_clamav(cfg: LoadedConfig) -> None:
    """Download signatures in a separate container: the scanner itself has no network."""
    db_dir = cfg.paths.clamav_signatures_dir
    ensure_private_dir(db_dir, "ClamAV signatures")
    conf = cfg.repo_root / "templates/clamav/freshclam.conf"
    proc = subprocess.run([
        "podman", "run", "--rm", "--user=1000:1000", "--userns=keep-id:uid=1000,gid=1000",
        "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--ulimit=core=0:0",
        "--pids-limit=64", "--memory=4g", "--tmpfs=/tmp:rw,nosuid,nodev,noexec,size=64m,mode=1777",
        f"-v={conf}:/etc/clamav/freshclam.conf:ro{cfg.label_flag(shared=True)}",
        f"-v={db_dir}:/var/lib/clamav:rw{cfg.label_flag(shared=True)}",
        "--entrypoint=freshclam", cfg.resolved_ref("clamav"), "--config-file=/etc/clamav/freshclam.conf", "--stdout",
    ], check=False)
    if proc.returncode:
        raise RuntimeError("freshclam failed")


def doctor(cfg: LoadedConfig) -> dict[str, Any]:
    """Read-only checks. `advisory` results never fail the command."""
    checks: list[dict[str, Any]] = []

    def add(name: str, ok: bool, detail: str, *, advisory: bool = False) -> None:
        checks.append({"check": name, "ok": ok, "detail": detail, **({"advisory": True} if advisory else {})})

    def attempt(name: str, check: Callable[[], Any], good: str) -> None:
        try:
            check()
            add(name, True, good)
        except (PathError, OSError) as exc:
            add(name, False, str(exc))

    problems = preflight(cfg)
    add("prerequisites", not problems, "; ".join(problems) or "tools, GPG key and token files are in place")
    paths = cfg.paths
    attempt("secrets_dir", lambda: check_private_dir(paths.secrets_dir, "paths.secrets_dir"), f"{paths.secrets_dir} is 0700")

    def private_secrets() -> None:
        for spec in durable_secrets(cfg).values():
            check_private_file(spec.path, spec.name)

    attempt("secrets", private_secrets, "all durable secrets exist with mode 0600")
    attempt("runtime_dir", lambda: check_private_dir(paths.runtime_dir, "paths.runtime_dir"), f"{paths.runtime_dir} is staged")
    leaked = [str(p) for p in paths.runtime_dir.rglob("root.key")] if paths.runtime_dir.is_dir() else []
    add("ca_key_offline", not leaked, f"root.key found in the runtime directory: {leaked}" if leaked else "the CA key is not staged")
    ca = paths.pki_dir / "ca.crt"
    if ca.is_file():
        days = days_left(ca)
        add("ca_lifetime", days > 90, f"the CA certificate is valid for {days} more days", advisory=days > 0)
    rendered = paths.rendered_dir
    errors = verify_rendered_dir(
        rendered, allow_non_loopback_ingress=cfg.ingress["bind_host"] not in ("127.0.0.1", "::1")
    ) if rendered.is_dir() else [f"{rendered} is missing; run `make render`"]
    add("quadlet_audit", not errors, "; ".join(errors) or "rendered files pass the security audit")
    current = _quadlet_dest(cfg)
    same = rendered.is_dir() and current.is_dir() and all(
        (current / p.name).is_file() and (current / p.name).read_bytes() == p.read_bytes()
        for p in (rendered / "quadlet").glob("*"))
    add("installed_units", same, "match the rendered files" if same else "missing or outdated; run `make install-quadlets`")
    linger = subprocess.run(["loginctl", "show-user", str(os.getuid()), "-p", "Linger", "--value"],
                            capture_output=True, text=True, check=False).stdout.strip() if shutil.which("loginctl") else ""
    add("linger", linger == "yes", "enabled" if linger == "yes" else "services stop at logout; run `loginctl enable-linger`", advisory=True)
    deployed_images = load_deployed_resolved_images(cfg)
    image_plan = compare_requested_vs_deployed(cfg)
    drift = [f"{k}: requested {v['requested']} ({v['pull_policy']}), deployed {v['deployed_reference']}"
             for k, v in image_plan.items() if v["status"] == "changed"]
    add("image_drift", not drift, "; ".join(drift) or "requested images match deployed state", advisory=True)
    def _image_present_locally(img: Any) -> bool:
        if subprocess.run(["podman", "image", "exists", img.resolved_reference], check=False).returncode == 0:
            return True
        if img.image_id:
            return subprocess.run(["podman", "image", "exists", img.image_id], check=False).returncode == 0
        return False

    missing_local = [f"{k}: {img.resolved_reference}" for k, img in sorted(deployed_images.items())
                     if not _image_present_locally(img)]
    add("deployed_images_present", not missing_local,
        f"missing locally: {', '.join(missing_local)}; run `make pull` or `make sync`" if missing_local else "all deployed images present locally",
        advisory=not deployed_images)
    for warning in cfg.warnings:
        add("configuration", False, warning, advisory=True)
    return {"ok": all(c["ok"] for c in checks if not c.get("advisory")), "checks": checks}


def _databases(cfg: LoadedConfig) -> dict[str, str]:
    """Archive name -> container of every database server we run."""
    pname, sec = cfg.platform["name"], cfg.services["security"]
    out = {name: f"{pname}-pg-{name}" for name in _used_pg(cfg)}
    if cfg.delegated_security and not sec["postgres_instance"]:
        out["security-identity"] = f"systemd-{sec['instance']}-db"
    return out


def backup(cfg: LoadedConfig, dest_dir: Path) -> Path:
    """Dump managed databases with the configuration and lockfile. Keys are deliberately left out."""
    ensure_private_dir(dest_dir.absolute(), "backup directory")
    stem = f"{cfg.platform['name']}-{time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())}"
    work = dest_dir.absolute() / stem
    work.mkdir(mode=0o700)
    archive = dest_dir.absolute() / f"{stem}.tar.gz"
    try:
        for name, container in _databases(cfg).items():
            names = _psql(container, "SELECT datname FROM pg_database WHERE NOT datistemplate AND datname <> 'postgres';", _default_run)
            for database in names.split():
                with os.fdopen(os.open(work / f"{name}.{database}.dump", os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "wb") as handle:
                    proc = subprocess.run(["podman", "exec", "-u", "postgres", container, "pg_dump", "-Fc", "-d", database],
                                          stdout=handle, stderr=subprocess.PIPE, check=False)
                if proc.returncode:
                    raise RuntimeError(f"pg_dump of {database} failed on {container}: {proc.stderr.decode(errors='replace').strip()}")
        with os.fdopen(os.open(archive, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "wb") as raw, tarfile.open(fileobj=raw, mode="w:gz") as tar:
            tar.add(work, arcname=stem)
            tar.add(cfg.source_path, arcname=f"{stem}/{cfg.source_path.name}")
            if cfg.lock is not None:
                tar.add(cfg.lock.path, arcname=f"{stem}/{cfg.lock.path.name}")
            dep_state = cfg.paths.data_dir / "deployment-state.json"
            if dep_state.is_file():
                tar.add(dep_state, arcname=f"{stem}/deployment-state.json")
    except BaseException:
        archive.unlink(missing_ok=True)
        raise
    finally:
        shutil.rmtree(work)
    return archive


def restore(cfg: LoadedConfig, archive: Path) -> None:
    """Replace the content of every managed database with a backup, then migrate and start."""
    targets = _databases(cfg)
    with tarfile.open(archive) as tar:
        dumps = {}
        for member in tar.getmembers():
            parts = Path(member.name).name.rsplit(".", 2)
            if member.isfile() and len(parts) == 3 and parts[2] == "dump":
                dumps[(parts[0], parts[1])] = member
        if not dumps:
            raise RuntimeError(f"{archive} contains no database dumps")
        if unknown := sorted({name for name, _ in dumps} - set(targets)):
            raise RuntimeError(f"{archive} belongs to another layout; this configuration has no database {', '.join(unknown)}")
        for name, database in dumps:
            if not IDENT_RE.match(database):
                raise RuntimeError(f"unexpected database name {database!r} in {archive}")
        # Databases stay up, everything that uses them stops.
        plan = build_plan(cfg)
        for unit in reversed(plan["services"]):
            _default_run(["systemctl", "--user", "stop", f"{unit}.service"], check=False)
        if cfg.delegated_security:
            _default_run(["systemctl", "--user", "stop", f"{cfg.services['security']['instance']}-keycloak.service"], check=False)
        for (name, database), member in dumps.items():
            container = targets[name]
            _say(f"restoring {database} on {container}")
            owner = _psql(container, f"SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = '{database}';", _default_run).strip()
            if not owner:
                raise RuntimeError(f"{container} has no database {database}; run `make install` first")
            handle = tar.extractfile(member)
            assert handle is not None
            _psql(container, f'DROP DATABASE "{database}" WITH (FORCE);\nCREATE DATABASE "{database}" OWNER "{owner}" TEMPLATE template0;\n',
                  _default_run)
            # Everything or nothing: a failed restore leaves an empty database, never a mixture.
            command = ["podman", "exec", "-i", "-u", "postgres", container, "pg_restore", "--exit-on-error", "--single-transaction", "-d", database]
            proc = subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
            assert proc.stdin is not None and proc.stderr is not None
            try:
                shutil.copyfileobj(handle, proc.stdin)
                proc.stdin.close()
            except BrokenPipeError:
                pass
            error = proc.stderr.read().decode(errors="replace").strip()
            if proc.wait():
                raise RuntimeError(f"pg_restore of {database} failed: {error}")
