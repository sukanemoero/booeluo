"""The commands an operator uses: install, sync, uninstall, logs and readable reports.

Everything that can be done safely happens by itself. Anything that could lose data
or belongs to somebody else is reported as a conflict before the first change.
"""

from __future__ import annotations

import errno
import json
import os
import re
import shutil
import socket
import ssl
import subprocess
import sys
import tempfile
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from typing import Any

from . import lifecycle, security
from .constants import DEFAULT_RELEASE
from .images import (
    ResolvedImage,
    compare_requested_vs_deployed,
    load_deployed_state,
    save_deployment_state,
)
from .lifecycle import _databases, _default_run, _quadlet_dest, _say, _used_pg
from .paths import PathError, write_file
from .pki import ca_problem
from .schema import LoadedConfig
from .secret_store import SecretError, check_secrets, podman_volume_exists, read_secret


def on_dev_branch(repo_root: Path) -> bool:
    """Decided by the checkout and not by the example file, so merging dev never moves main to development images."""
    try:
        proc = subprocess.run(["git", "-C", str(repo_root), "symbolic-ref", "--quiet", "--short", "HEAD"],
                              capture_output=True, text=True, check=False)
    except OSError:
        return False
    return proc.stdout.strip() == "dev"


def create_config(path: Path, repo_root: Path, *, channel: str | None = None) -> bool:
    """A first configuration that works in a local browser. An existing file is never touched."""
    if path.exists() or path.is_symlink():
        return False
    text = (repo_root / "booeluo.yaml.example").read_text(encoding="utf-8")
    use_dev = channel == "dev" if channel is not None else on_dev_branch(repo_root)
    changes = [("tls_mode: http ", "tls_mode: internal_ca "),
               ("public_origin: http://127.0.0.1:8080", "public_origin: https://127.0.0.1:8443")]
    if use_dev:
        changes += [(f"release: {DEFAULT_RELEASE}\n", "release: dev\n"), ("channel: stable ", "channel: dev "),
                    ("    workers:\n      - worker-embedding\n",
                     "    workers:\n      - worker-embedding\n      - worker-vision\n      - worker-ingestion\n      - worker-attributes\n")]
    for old, new in changes:
        if text.count(old) != 1:
            raise RuntimeError(f"booeluo.yaml.example no longer contains {old!r}")
        text = text.replace(old, new)
    write_file(path, text)
    return True


# --- state of the last successful run -----------------------------------------------------


def _state_file(cfg: LoadedConfig) -> Path:
    return cfg.paths.data_dir / "deployment-state.json"


def _state(cfg: LoadedConfig) -> dict[str, Any]:
    return load_deployed_state(cfg)


def _current(cfg: LoadedConfig, resolved: dict[str, ResolvedImage] | None = None) -> dict[str, Any]:
    if resolved is not None:
        images = {k: v.resolved_reference for k, v in sorted(resolved.items())}
    else:
        plan = compare_requested_vs_deployed(cfg)
        images = {k: (v["resolved"] or v["requested"]) for k, v in sorted(plan.items())}
    return {
        "release": cfg.platform["release"],
        "channel": cfg.platform["channel"],
        "images": images,
        "postgres": {name: str(cfg.pg_instances[name]["version"]) for name in _used_pg(cfg)},
        "origin": cfg.frontend_origin,
    }


# --- conflicts ----------------------------------------------------------------------------


def _our_ports(cfg: LoadedConfig) -> set[int]:
    names = _default_run(["podman", "ps", "--format", "{{.Names}}|{{.Labels}}|{{.Ports}}"], check=False).stdout
    sec = f"systemd-{cfg.services['security']['instance']}-"
    ours = [line for line in names.splitlines()
            if line.startswith(sec) or f"io.booeluo.platform:{cfg.platform['name']}" in line.replace("=", ":")]
    return {int(port) for line in ours for port in re.findall(r":(\d+)->", line)}


def _port_taken(host: str, port: int) -> bool:
    family = socket.AF_INET6 if ":" in host else socket.AF_INET
    with socket.socket(family, socket.SOCK_STREAM) as probe:
        probe.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        try:
            probe.bind((host, port))
        except OSError as exc:
            if exc.errno == errno.EADDRINUSE:
                return True
            raise
    return False


def conflicts(cfg: LoadedConfig) -> list[str]:
    """Everything that would overwrite, lose or collide with something. Read-only."""
    problems: list[str] = []
    pname = cfg.platform["name"]
    ours = _our_ports(cfg)
    for port, owner in sorted(cfg.ports.items()):
        host = cfg.ingress["bind_host"] if owner == "ingress" else "127.0.0.1"
        try:
            if port not in ours and _port_taken(host, port):
                problems.append(f"port {port} ({owner}) is used by another program; find it with `ss -ltnp 'sport = :{port}'`")
        except OSError as exc:
            problems.append(f"cannot use {host}:{port} ({owner}): {exc.strerror}")

    dest = _quadlet_dest(cfg)
    marker = dest / ".booeluo-managed"
    if dest.is_symlink() or (dest.exists() and (
            not marker.is_file() or f"platform={pname}" not in marker.read_text(encoding="utf-8").splitlines())):
        problems.append(f"{dest} was not installed by this platform; move it away or change platform.name")
    if cfg.delegated_security and security.foreign_units(cfg):
        problems.append("the units of services.security.instance were not installed by booeluo-security; change the instance name")
    plan = lifecycle.build_plan(cfg)
    for name in [*plan["infrastructure"], *plan["services"]]:
        found = _default_run(["podman", "container", "inspect", "--format", '{{index .Config.Labels "io.booeluo.platform"}}', name], check=False)
        if found.returncode == 0 and found.stdout.strip() != pname:
            problems.append(f"a container named {name} already exists and is not ours")

    try:
        problems += check_secrets(cfg, volume_exists=podman_volume_exists)[1]
    except (PathError, SecretError) as exc:
        problems.append(str(exc))
    if problem := ca_problem(cfg):
        problems.append(problem)
    for name, version in _state(cfg).get("postgres", {}).items():
        inst = cfg.pg_instances.get(name)
        if inst and inst["mode"] == "managed" and str(inst["version"]) != version and podman_volume_exists(f"{pname}-pg-{name}"):
            problems.append(f"postgres.{name} holds data of version {version}, the configuration asks for {inst['version']}; "
                            "see docs/operations.md, section Change the PostgreSQL version")
    if not cfg.delegated_security and ({"security-keycloak", "keycloak"} & set(_state(cfg).get("images", {}))):
        unit = f"{cfg.services['security']['instance']}-keycloak.service"
        if _default_run(["systemctl", "--user", "is-active", unit], check=False).stdout.strip() == "active":
            problems.append("the delegated Security still runs; put services.security back, run `make down`, then change it again")
    image = cfg.ingress["caddy_image_override"]
    if cfg.ingress["enabled"] and image and _default_run(["podman", "image", "exists", image], check=False).returncode:
        problems.append(f"{image} does not exist; run `make build-caddy` and copy the printed value")
    return problems


def _stop_on(problems: list[str]) -> None:
    if problems:
        raise RuntimeError("nothing was changed; solve this first:\n  - " + "\n  - ".join(problems))


# --- install and sync ---------------------------------------------------------------------


def _files(root: Path) -> dict[str, str]:
    return {str(p.relative_to(root)): p.read_text(encoding="utf-8")
            for sub in ("quadlet", "configs") for p in (root / sub).rglob("*") if p.is_file()}


def changes(cfg: LoadedConfig) -> list[str]:
    """What a render/sync would change, without touching the rendered directory or state."""
    target = cfg.paths.rendered_dir
    image_plan = compare_requested_vs_deployed(cfg)
    out: list[str] = []
    # Only render to temp dir when every image already has an immutable reference
    try:
        with tempfile.TemporaryDirectory() as td:
            lifecycle.render_all(cfg, Path(td))
            new = {name: text.replace(td, str(target)) for name, text in _files(Path(td)).items()}
        old = _files(target) if target.is_dir() else {}
        out += [f"+ {name}" for name in sorted(new.keys() - old.keys())]
        out += [f"- {name}" for name in sorted(old.keys() - new.keys())]
        out += [f"~ {name}" for name in sorted(new.keys() & old.keys()) if new[name] != old[name]]
    except RuntimeError:
        pass
    for key, info in sorted(image_plan.items()):
        if info["status"] == "not_deployed":
            out.append(f"+ image {key}: {info['requested']} ({info['pull_policy']})")
        elif info["status"] == "changed":
            out.append(f"~ image {key}: {info['deployed_reference']} -> {info['requested']} ({info['pull_policy']})")
        elif info["status"] == "mutable_always_pull":
            out.append(f"~ pull/resolve {key}: {info['requested']} (Always; deployed {info['deployed_reference']})")
    return out


def _prepare(cfg: LoadedConfig) -> None:
    if cfg.delegated_security:
        if security.ensure_source(cfg):
            _say(f"booeluo-security is at the locked version in {security.repo_dir(cfg)}")
        if security.ensure_gpg(cfg):
            _say(f"the GPG key for the unseal shares is ready in {security.gpg_dir(cfg)}")
        if drift := security.version_drift(cfg):
            print(f"WARNING: {drift}", file=sys.stderr)
    core = cfg.services["core"]
    if core["enabled"] and core["direct_ingestion"] and not lifecycle.check_clamav_freshness(cfg)["ok"]:
        _say("downloading ClamAV signatures")
        lifecycle.update_clamav(cfg)


def _backup_before_update(cfg: LoadedConfig) -> None:
    running = _default_run(["podman", "ps", "--format", "{{.Names}}"]).stdout.split()
    if not set(_databases(cfg).values()) <= set(running):
        _say("starting the databases for a backup")
        lifecycle.stage_all(cfg)
        lifecycle._start(cfg, [f"{cfg.platform['name']}-pg-{name}" for name in _used_pg(cfg)], _default_run)
        for name in _used_pg(cfg):
            lifecycle._wait_for_postgres(f"{cfg.platform['name']}-pg-{name}", _default_run)
        if cfg.delegated_security:
            security.require(cfg, "up", allow_reconcile=False)
    archive = lifecycle.backup(cfg, cfg.paths.data_dir / "backups")
    _say(f"the version changes, so the databases were saved to {archive}")


def apply(cfg: LoadedConfig, *, first: bool) -> None:
    """Bring the host to the state described by the declarative configuration."""
    before = _state(cfg)
    if not first and not before:
        raise RuntimeError("this platform is not installed yet; run `make install`")
    _stop_on([*lifecycle.preflight(cfg, will_prepare=True), *conflicts(cfg)])
    # Resolve, pull (per imagePullPolicy), inspect provenance, and verify consistency
    # BEFORE touching booeluo-security source, rendered files, or running containers.
    resolved = lifecycle.pull_images(cfg)
    now = _current(cfg, resolved)
    _prepare(cfg)
    _stop_on(lifecycle.preflight(cfg))
    found = changes(cfg)
    if before:
        print("\n".join(["Changes:", *(f"  {line}" for line in found)]) if found else "The rendered configuration is already current.")
    common = before.get("images", {}).keys() & now["images"].keys()
    if any(before["images"][key] != now["images"][key] for key in common):
        _backup_before_update(cfg)
    lifecycle.render_all(cfg)
    lifecycle.install_quadlets(cfg)
    lifecycle.provision(cfg)
    apply_status_path = cfg.paths.data_dir / "apply-status.json"
    def _record_apply(stage: str, ok: bool, detail: str = "") -> None:
        apply_status_path.parent.mkdir(parents=True, exist_ok=True)
        apply_status_path.write_text(
            json.dumps({"stage": stage, "ok": ok, "detail": _redact_log_text(detail)}, indent=2) + "\n",
            encoding="utf-8",
        )
    try:
        lifecycle.migrate(cfg)
    except Exception as exc:
        _record_apply("migrate", False, str(exc))
        raise
    try:
        lifecycle.up(cfg)
    except Exception as exc:
        _record_apply("up", False, str(exc))
        raise
    manual = sync_keycloak(cfg) if cfg.delegated_security and cfg.services["frontend"]["enabled"] else []
    bootstrap_result: dict[str, Any] = {}
    if cfg.delegated_security and cfg.services["core"]["enabled"]:
        bootstrap_result = bootstrap_application(cfg)
        if bootstrap_result.get("state") not in ("active", "already_active"):
            reason = bootstrap_result.get("step") or bootstrap_result.get("reason") or "unknown"
            _record_apply("bootstrap", False, str(reason))
            raise RuntimeError(
                f"application bootstrap did not complete (state={bootstrap_result.get('state')}, reason={reason}); "
                "resolve the failure and re-run `make install` or `make up`"
            )
    autostart(cfg)
    save_deployment_state(
        cfg,
        resolved,
        postgres_versions=now["postgres"],
        origin=now["origin"],
    )
    report = lifecycle.doctor(cfg)
    if not report["ok"]:
        detail = "; ".join(f"{c['check']}: {c['detail']}" for c in report["checks"] if not c["ok"])
        _record_apply("doctor", False, detail)
        raise RuntimeError("doctor found problems:\n" + "\n".join(f"  - {c['check']}: {c['detail']}" for c in report["checks"] if not c["ok"]))
    _record_apply("applied", True)
    # After an address change nobody can log in until this is done, so it comes last and stands out.
    if manual and before.get("origin", now["origin"]) != now["origin"]:
        print("\nACTION NEEDED: " + "\n  ".join(manual))


# --- Keycloak -----------------------------------------------------------------------------


def bootstrap_state_path(cfg: LoadedConfig) -> Path:
    return cfg.paths.data_dir / "bootstrap-state.json"


def _load_bootstrap_state(cfg: LoadedConfig) -> dict[str, Any]:
    path = bootstrap_state_path(cfg)
    if not path.is_file():
        return {}
    return json.loads(path.read_text(encoding="utf-8"))


_LOG_SECRET_PATTERNS = (
    (re.compile(r"-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----", re.S),
     "[REDACTED PRIVATE KEY]"),
    (re.compile(r"(?i)(authorization\s*[:=]\s*bearer\s+)[^\s\"']+"), r"\1[REDACTED]"),
    (re.compile(r"(?i)(x-vault-token\s*[:=]\s*)[^\s\"']+"), r"\1[REDACTED]"),
    (re.compile(r"\b(?:hvs|hvb|hvr)\.[A-Za-z0-9._-]{8,}\b"), "[REDACTED VAULT TOKEN]"),
    (re.compile(r"(?i)((?:client_secret|password|passphrase|api_key|refresh_token|access_token|root_token)\s*[:=]\s*\"?)[^\s\"',;&]+"),
     r"\1[REDACTED]"),
)


def _redact_log_text(text: str) -> str:
    redacted = text
    for pattern, repl in _LOG_SECRET_PATTERNS:
        redacted = pattern.sub(repl, redacted)
    return redacted


def _show_failure(proc: Any) -> None:
    for line in _redact_log_text((proc.stderr or "").strip()).splitlines()[:5]:
        print(f"  {line}", file=sys.stderr)


def bootstrap_application(
    cfg: LoadedConfig,
    *,
    run: Any = _default_run,
    username: str = "admin",
) -> dict[str, Any]:
    """Idempotently provision the initial app-realm admin in Keycloak and bind it in Core.

    Never resets passwords, MFA, ACLs, or suspended accounts once state == 'active'.
    """
    existing = _load_bootstrap_state(cfg)
    if existing.get("state") == "active":
        return existing

    realm_sync_secret = cfg.paths.secrets_dir / "keycloak-realm-sync-client.secret"
    if not realm_sync_secret.is_file():
        return {"state": "pending", "reason": "keycloak-realm-sync-client.secret missing"}

    sec_env = os.environ.copy()
    sec_env["SECURITY_CONFIG"] = str(security.config_path(cfg))
    pw_file = cfg.paths.secrets_dir / "initial-admin.password"
    sec_ctl = security.repo_dir(cfg) / "scripts/securityctl.py"
    kc_proc = run(
        [sys.executable, "-B", str(sec_ctl), "provision-admin",
         "--username", username,
         "--password-file", str(pw_file),
         "--client-secret-file", str(realm_sync_secret)],
        check=False,
        env=sec_env,
    )
    if kc_proc.returncode != 0:
        _show_failure(kc_proc)
        state = {"state": "failed", "step": "keycloak_provision_admin"}
        write_file(bootstrap_state_path(cfg), json.dumps(state, indent=2) + "\n")
        return state

    kc_result = json.loads(kc_proc.stdout.strip() or "{}")
    subject = str(kc_result.get("subject", "")).strip()
    if not subject:
        state = {"state": "failed", "step": "keycloak_subject_missing"}
        write_file(bootstrap_state_path(cfg), json.dumps(state, indent=2) + "\n")
        return state

    install_id = existing.get("installation_id") or f"inst-{cfg.platform['name']}-{subject[:8]}"
    core_container = f"{cfg.platform['name']}-core-app"
    core_proc = run(
        [
            "podman", "exec",
            "-e", "CORE_ACCOUNT_OPERATOR=enabled",
            "-e", f"CORE_ACCOUNT_OPERATOR_ROLE={cfg.services['core']['runtime_user']}",
            "-e", "CORE_ACCOUNT_OPERATOR_REF=booeluo-bootstrap",
            "-e", f"CORE_ACCOUNT_EVIDENCE_REF={install_id}",
            "-e", f"CORE_INSTALLATION_ID={install_id}",
            "-e", f"CORE_NATIVE_NAME={username}",
            "-e", f"CORE_VERIFIED_ISSUER={cfg.issuer}",
            "-e", f"CORE_VERIFIED_SUBJECT={subject}",
            core_container,
            "/app/script/core/runtime",  # `podman exec` skips the entrypoint, which sets the database connection
            "bundle", "exec", "rails", "core:account:provision_admin",
        ],
        check=False,
    )
    if core_proc.returncode != 0:
        _show_failure(core_proc)
        state = {
            "state": "failed",
            "step": "core_provision_admin",
            "installation_id": install_id,
            "admin_username": username,
            "admin_subject": subject,
        }
        write_file(bootstrap_state_path(cfg), json.dumps(state, indent=2) + "\n")
        return state

    state = {
        "state": "active",
        "installation_id": install_id,
        "admin_username": username,
        "admin_subject": subject,
        "admin_issuer": cfg.issuer,
        "created_in_keycloak": bool(kc_result.get("created")),
    }
    write_file(bootstrap_state_path(cfg), json.dumps(state, indent=2) + "\n")
    _say(f"bootstrapped initial application admin '{username}'")
    return state


def sync_keycloak(cfg: LoadedConfig) -> list[str]:
    """Keycloak imports the realm only once, so later address or secret changes go through its API.

    Returns manual instructions when the bootstrap administrator no longer exists."""
    sec = cfg.services["security"]
    wanted = {c["clientId"]: c for c in json.loads(security._realm(cfg, security.repo_dir(cfg) / "deploy/keycloak/realm.json"))["clients"]}
    clients = [cfg.services["core"]["oidc_client_id"], cfg.services["frontend"]["oidc_client_id"]]
    base = f"https://127.0.0.1:{sec['keycloak_port']}"
    opener = urllib.request.build_opener(
        urllib.request.ProxyHandler({}),
        urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile=str(cfg.paths.pki_dir / "ca.crt"))))

    def call(path: str, data: bytes | None = None, *, method: str | None = None, headers: dict[str, str] | None = None) -> Any:
        with opener.open(urllib.request.Request(base + path, data, headers or {}, method=method), timeout=20) as answer:
            body = answer.read()
            return json.loads(body) if body else None

    token = None
    realm_sync_secret_path = cfg.paths.secrets_dir / "keycloak-realm-sync-client.secret"
    if realm_sync_secret_path.is_file():
        try:
            token = call(
                f"/realms/{sec['keycloak_realm']}/protocol/openid-connect/token",
                urllib.parse.urlencode({
                    "grant_type": "client_credentials",
                    "client_id": "booeluo-realm-sync",
                    "client_secret": read_secret(cfg, "keycloak-realm-sync-client.secret"),
                }).encode(),
            )["access_token"]
        except urllib.error.HTTPError as exc:
            if exc.code not in (400, 401):
                raise RuntimeError(f"Keycloak realm sync answered {exc.code}") from None
    if token is None:
        try:
            token = call("/realms/master/protocol/openid-connect/token", urllib.parse.urlencode({
                "grant_type": "password", "client_id": "admin-cli", "username": "bootstrap-admin",
                "password": read_secret(cfg, "keycloak-bootstrap-admin.password")}).encode())["access_token"]
        except urllib.error.HTTPError as exc:
            if exc.code not in (400, 401):
                raise RuntimeError(f"Keycloak administration answered {exc.code}") from None
            lines = [f"bootstrap-admin is gone, so set these fields yourself at {base}/admin (realm {sec['keycloak_realm']}):"]
            for name in clients:
                client = wanted[name]
                lines += [f"client {name}: Valid redirect URIs = {' '.join(client['redirectUris'])}",
                          f"client {name}: Valid post logout redirect URIs = {client['attributes']['post.logout.redirect.uris']}"]
                if client.get("webOrigins"):
                    lines.append(f"client {name}: Web origins = {' '.join(client['webOrigins'])}")
            return lines
    auth = {"Authorization": f"Bearer {token}", "Content-Type": "application/json"}
    root = f"/admin/realms/{sec['keycloak_realm']}/clients"
    for name in clients:
        target = wanted[name]
        found = call(f"{root}?clientId={urllib.parse.quote(name)}", headers=auth)
        if not found:
            raise RuntimeError(f"Keycloak has no client {name}")
        client = found[0]
        fields = {key: target[key] for key in ("redirectUris", "webOrigins", "secret") if key in target}
        logout = target["attributes"]["post.logout.redirect.uris"]
        same = all((sorted(client.get(k) or []) == sorted(v)) if isinstance(v, list) else client.get(k) == v for k, v in fields.items())
        if same and client.get("attributes", {}).get("post.logout.redirect.uris") == logout:
            continue
        client |= fields
        client["attributes"] = client.get("attributes", {}) | {"post.logout.redirect.uris": logout}
        call(f"{root}/{client['id']}", json.dumps(client).encode(), method="PUT", headers=auth)
        _say(f"updated the Keycloak client {name}")
    return []


# --- start at boot ------------------------------------------------------------------------


def _autostart_unit(cfg: LoadedConfig) -> Path:
    base = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home() / ".config")
    return base / "systemd/user" / f"{cfg.platform['name']}-autostart.service"


def autostart(cfg: LoadedConfig) -> None:
    """Boot runs `up`: it stages certificates on tmpfs first, which plain unit autostart could not."""
    unit = _autostart_unit(cfg)
    if not cfg.platform["autostart"] or (cfg.delegated_security and security.require_tmpfs(cfg)):
        remove_autostart(cfg)
        return

    def quote(value: Any) -> str:
        return '"' + str(value).replace("\\", "\\\\").replace('"', '\\"').replace("%", "%%").replace("$", "$$") + '"'

    command = " ".join(quote(a) for a in (sys.executable, "-B", cfg.repo_root / "bin/booeluo-ctl", "-c", cfg.source_path, "up"))
    write_file(unit, (
        f"# Written by booeluo-ctl; switch off with platform.autostart: false\n"
        f"[Unit]\nDescription=Start the Booeluo platform {cfg.platform['name']}\n\n"
        f"[Service]\nType=oneshot\nRemainAfterExit=yes\nTimeoutStartSec=900\nExecStart={command}\n\n"
        f"[Install]\nWantedBy=default.target\n"), 0o644)
    _default_run(["systemctl", "--user", "daemon-reload"])
    _default_run(["systemctl", "--user", "enable", "--quiet", unit.name])
    linger = _default_run(["loginctl", "show-user", str(os.getuid()), "-p", "Linger", "--value"], check=False).stdout.strip()
    if linger != "yes" and _default_run(["loginctl", "enable-linger"], check=False).returncode:
        print("WARNING: services stop at logout and do not start at boot; run `sudo loginctl enable-linger $USER`", file=sys.stderr)


def remove_autostart(cfg: LoadedConfig) -> None:
    unit = _autostart_unit(cfg)
    if unit.is_file():
        _default_run(["systemctl", "--user", "disable", "--now", "--quiet", unit.name], check=False)
        unit.unlink()
        _default_run(["systemctl", "--user", "daemon-reload"])


# --- uninstall ----------------------------------------------------------------------------


def confirm(cfg: LoadedConfig, consequence: str) -> None:
    name = cfg.platform["name"]
    print(f"{consequence}\nType the platform name ({name}) to continue: ", end="", flush=True)
    if sys.stdin.readline().strip() != name:
        raise RuntimeError("cancelled, nothing was changed")


def uninstall(cfg: LoadedConfig, *, purge: bool) -> list[str]:
    """Remove containers and units. Only purge deletes data, and it never deletes backups."""
    pname, sec, data = cfg.platform["name"], cfg.services["security"], cfg.paths.data_dir
    volumes = _default_run(["podman", "volume", "ls", "--quiet", "--filter", f"label=io.booeluo.platform={pname}"]).stdout.split()
    if cfg.delegated_security:
        volumes += [v for v in _default_run(["podman", "volume", "ls", "--quiet"]).stdout.split() if v.startswith(f"systemd-{sec['instance']}-")]
    folders = [p for p in (cfg.paths.secrets_dir, cfg.paths.pki_dir, *(data / d for d in ("gpg", "security", "core", "backend", "clamav")))
               if p.exists()]
    if purge:
        confirm(cfg, "This permanently deletes all databases, uploaded media, passwords and keys of this platform:\n  "
                + "\n  ".join([*(f"volume {v}" for v in volumes), *map(str, folders)]))
    remove_autostart(cfg)
    if _quadlet_dest(cfg).is_dir():
        lifecycle.down(cfg)
    # A network unit stays active after its containers stop, and would not recreate a deleted network.
    installed = [_quadlet_dest(cfg), *([security.installed_dir(cfg)] if cfg.delegated_security else [])]
    for unit in [p for folder in installed for p in folder.glob("*") if p.suffix in (".network", ".volume")]:
        _default_run(["systemctl", "--user", "stop", f"{unit.stem}-{unit.suffix[1:]}.service"], check=False)
    if cfg.delegated_security:
        security.uninstall_units(cfg)
    if _quadlet_dest(cfg).is_dir():
        if not (_quadlet_dest(cfg) / ".booeluo-managed").is_file():
            raise RuntimeError(f"{_quadlet_dest(cfg)} was not installed by booeluo; left as it is")
        shutil.rmtree(_quadlet_dest(cfg))
    _default_run(["systemctl", "--user", "daemon-reload"])
    networks = _default_run(["podman", "network", "ls", "--format", "{{.Name}}", "--filter", f"label=io.booeluo.platform={pname}"]).stdout.split()
    if cfg.delegated_security:
        networks += [n for n in _default_run(["podman", "network", "ls", "--format", "{{.Name}}"]).stdout.split()
                     if n.startswith(f"systemd-{sec['instance']}-")]
    for network in networks:
        _default_run(["podman", "network", "rm", network])
    shutil.rmtree(cfg.paths.runtime_dir, ignore_errors=True)
    if not purge:
        return [f"data and keys are kept in {data} and in {len(volumes)} volumes; `make install` uses them again"]
    for volume in volumes:
        _default_run(["podman", "volume", "rm", volume])
    for folder in folders:
        shutil.rmtree(folder)
    shutil.rmtree(cfg.paths.rendered_dir, ignore_errors=True)
    _state_file(cfg).unlink(missing_ok=True)
    kept = data / "backups"
    return ["all data and keys are deleted", *([f"backups are kept in {kept}"] if kept.is_dir() else [])]


# --- reports ------------------------------------------------------------------------------


def logs(cfg: LoadedConfig, service: str, *, follow: bool) -> int:
    plan = lifecycle.build_plan(cfg)
    units = [*plan["infrastructure"], *plan["services"]]
    if cfg.delegated_security:
        units += [f"{cfg.services['security']['instance']}-{part}" for part in ("keycloak", "openbao", "db")]
    chosen = [u for u in units if service in u]
    if not chosen:
        raise RuntimeError(f"no service matches {service!r}; choose from: {', '.join(units)}")
    argv = ["journalctl", "--user", "-o", "short", *(["-f"] if follow else ["--no-pager"]), "-n", "100",
            *(a for u in chosen for a in ("-u", f"{u}.service"))]
    if follow:
        proc = subprocess.Popen(argv, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        assert proc.stdout is not None
        try:
            for line in proc.stdout:
                sys.stdout.write(_redact_log_text(line))
                sys.stdout.flush()
        finally:
            proc.stdout.close()
        return proc.wait()
    proc = subprocess.run(argv, capture_output=True, text=True, check=False)
    if proc.stdout:
        sys.stdout.write(_redact_log_text(proc.stdout))
    if proc.stderr:
        sys.stderr.write(_redact_log_text(proc.stderr))
    return proc.returncode


def welcome(cfg: LoadedConfig) -> str:
    sec, lines = cfg.services["security"], []
    if cfg.services["frontend"]["enabled"]:
        lines.append(f"Open:         {cfg.frontend_origin}")
    if cfg.delegated_security:
        bs = _load_bootstrap_state(cfg)
        if bs.get("state") == "active":
            lines += [f"App admin:    {bs.get('admin_username', 'admin')}  (realm {sec['keycloak_realm']})",
                      f"  password:   {cfg.paths.secrets_dir / 'initial-admin.password'} (change on first login)"]
        else:
            lines += [f"Users:        {sec['keycloak_url']}/admin  (user bootstrap-admin)",
                      f"  password:   {cfg.paths.secrets_dir / 'keycloak-bootstrap-admin.password'}"]
    if cfg.pki["provider"] != "external":
        lines.append(f"Browser CA:   import {cfg.paths.pki_dir / 'ca.crt'}")
    keys = [str(cfg.paths.secrets_dir), str(cfg.paths.pki_dir)]
    if cfg.delegated_security:
        keys += [str(cfg.paths.data_dir / "security/openbao")] + ([str(security.gpg_dir(cfg))] if security.managed_gpg(cfg) else [])
    return "\n".join([*lines, "Back up now:  without these files the data cannot be opened again", *(f"  {k}" for k in keys)])


def status_text(result: dict[str, Any], cfg: LoadedConfig) -> str:
    lines = [f"{cfg.platform['name']} {result['release']}: {'READY' if result['ready'] else 'NOT READY'}"]
    lines += [f"  {'ok  ' if state == 'active' else 'DOWN'} {unit}" + ("" if state == "active" else f" ({state}); make logs S={unit}")
              for unit, state in result["units"].items()]
    if sec := result.get("security"):
        lines.append(f"  {'ok  ' if sec['ready'] else 'DOWN'} Security (Keycloak, OpenBao)")
        if not sec["ready"]:
            lines += [f"         {line}" for line in sec["detail"]]
    if imgs := result.get("images"):
        drift = [f"{k} ({v['status']})" for k, v in sorted(imgs.items()) if v.get("status") in ("changed", "not_deployed", "pending_apply")]
        if drift:
            lines.append(f"  images out of sync: {', '.join(drift)}; run `make sync`")
    if result["ready"]:
        if cfg.services["frontend"]["enabled"]:
            lines.append(f"Open {cfg.frontend_origin}")
    else:
        lines.append("Try `make up`; `make doctor` explains what is missing." if _state(cfg) else "Not installed; run `make install`.")
    return "\n".join(lines)


def doctor_text(result: dict[str, Any]) -> str:
    mark = {True: "ok     ", False: "PROBLEM"}
    return "\n".join(f"{'note   ' if not c['ok'] and c.get('advisory') else mark[c['ok']]} {c['check']}: {c['detail']}" for c in result["checks"])
