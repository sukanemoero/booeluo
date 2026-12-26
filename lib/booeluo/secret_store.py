"""Durable secrets under paths.secrets_dir.

A missing secret is generated only when no data depends on it yet. If the volume
it protects already exists, the operator must restore the file: a regenerated key
could never open the old data.
"""

from __future__ import annotations

import os
import secrets
import subprocess
from dataclasses import dataclass
from pathlib import Path
from typing import Callable

from .paths import check_private_file, ensure_private_dir, reject_inside_repo
from .schema import LoadedConfig

VolumeProbe = Callable[[str], bool]


class SecretError(RuntimeError):
    """Raised when a durable secret is missing or cannot be created safely."""


@dataclass(frozen=True)
class DurableSecret:
    name: str
    path: Path
    nbytes: int
    purpose: str
    guard_volume: str = ""  # data that becomes unreadable or inaccessible without the secret
    generate: bool = True


def podman_volume_exists(name: str) -> bool:
    try:
        proc = subprocess.run(["podman", "volume", "exists", name], capture_output=True, text=True, check=False)
    except FileNotFoundError:
        raise SecretError("podman is required to check for existing volumes") from None
    if proc.returncode not in (0, 1):
        raise SecretError(f"cannot check volume {name!r}: {proc.stderr.strip()}")
    return proc.returncode == 0


def durable_secrets(cfg: LoadedConfig) -> dict[str, DurableSecret]:
    """Every durable secret this configuration needs, keyed by file name."""
    root = cfg.paths.secrets_dir
    pname = cfg.platform["name"]
    out: dict[str, DurableSecret] = {}

    def add(name: str, nbytes: int, purpose: str, *, volume: str = "", override: str = "", generate: bool = True) -> None:
        path = cfg.host_path(override, name) if override else root / name
        out[name] = DurableSecret(name, path, nbytes, purpose, volume, generate and not override)

    backend = cfg.services["backend"]
    if backend["enabled"]:
        pg_name = backend["postgres_instance"]
        inst = cfg.pg_instances[pg_name]
        if inst["auth_mode"] == "scram":
            managed = inst["mode"] == "managed"
            volume = f"{pname}-pg-{pg_name}" if managed and inst["storage"] == "persistent" else ""
            add(f"pg-{pg_name}.password", 32, f"PostgreSQL role {backend['runtime_user']}",
                volume=volume, override=inst["password_file"], generate=managed)
            add(f"pg-{pg_name}-migrator.password", 32, f"PostgreSQL role {backend['migrator_user']}",
                volume=volume, override=inst["migrator_password_file"], generate=managed)
    core = cfg.services["core"]
    if core["enabled"]:
        inst = cfg.pg_instances[core["postgres_instance"]]
        managed = inst["mode"] == "managed"
        if inst["auth_mode"] == "scram":  # external only; the schema rejects managed scram for Core
            add(f"pg-{core['postgres_instance']}.password", 32, f"PostgreSQL role {core['runtime_user']}",
                override=inst["password_file"], generate=False)
            add(f"pg-{core['postgres_instance']}-migrator.password", 32, f"PostgreSQL role {core['migrator_user']}",
                override=inst["migrator_password_file"], generate=False)
        add("core_session_key", 64, "Core session signing key",
            volume=f"{pname}-pg-{core['postgres_instance']}" if managed and inst["storage"] == "persistent" else "")
    for name, inst in cfg.managed_nats().items():
        # One key per NATS volume; the default instance keeps the documented short name.
        key = "jetstream.key" if name == "default" else f"jetstream-{name}.key"
        add(key, 32, f"JetStream encryption key of nats.{name}",
            volume=f"{pname}-nats-{name}", override=inst["jetstream_key_file"])
    security = cfg.services["security"]
    delegated = security["enabled"] and security["mode"] == "delegated"
    if delegated:
        volume = cfg.security_db_volume()
        add("keycloak-truststore.password", 24, "Keycloak client-CA truststore")
        add("keycloak-bootstrap-admin.password", 24, "temporary Keycloak administrator", volume=volume)
        add("keycloak-realm-sync-client.secret", 32, "booeluo-realm-sync OIDC service account secret", volume=volume)
    if cfg.services["frontend"]["enabled"]:
        # Keycloak imports the realm, and with it this secret, only once.
        add("frontend-oidc-client-secret", 32, "OIDC client frontend-gateway",
            volume=cfg.security_db_volume() if delegated else "", generate=delegated)
    if cfg.mesh["enabled"]:
        add("kuma-dp.token", 0, "Kuma data plane token", generate=False)
    return out


def check_secrets(cfg: LoadedConfig, *, volume_exists: VolumeProbe = podman_volume_exists) -> tuple[list[DurableSecret], list[str]]:
    """Return (secrets that may be generated, problems) without writing anything."""
    missing: list[DurableSecret] = []
    problems: list[str] = []
    for spec in durable_secrets(cfg).values():
        reject_inside_repo(spec.path, cfg.repo_root, spec.name)
        if spec.path.is_symlink() or spec.path.exists():
            check_private_file(spec.path, spec.name)
            if not spec.path.read_bytes().strip():
                problems.append(f"{spec.path} is empty ({spec.purpose})")
        elif spec.guard_volume and volume_exists(spec.guard_volume):
            problems.append(
                f"{spec.path} is missing ({spec.purpose}) but volume {spec.guard_volume!r} already exists. "
                "Restore the file from backup; it is never regenerated over existing data"
            )
        elif not spec.generate:
            problems.append(f"{spec.path} is missing ({spec.purpose}); create it with mode 0600")
        else:
            missing.append(spec)
    return missing, problems


def ensure_secrets(cfg: LoadedConfig, *, volume_exists: VolumeProbe = podman_volume_exists) -> dict[str, Path]:
    """Validate every durable secret and create the missing ones on a fresh installation."""
    reject_inside_repo(cfg.paths.secrets_dir, cfg.repo_root, "paths.secrets_dir")
    ensure_private_dir(cfg.paths.secrets_dir, "paths.secrets_dir")
    missing, problems = check_secrets(cfg, volume_exists=volume_exists)
    if problems:  # decide before writing anything, so a failed run leaves no new keys behind
        raise SecretError("durable secrets are incomplete:\n  - " + "\n  - ".join(problems))
    for spec in missing:
        fd = os.open(spec.path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
        with os.fdopen(fd, "w", encoding="ascii") as handle:
            handle.write(secrets.token_hex(spec.nbytes) + "\n")
            handle.flush()
            os.fsync(handle.fileno())
    return {name: spec.path for name, spec in durable_secrets(cfg).items()}


def read_secret(cfg: LoadedConfig, name: str) -> str:
    spec = durable_secrets(cfg)[name]
    check_private_file(spec.path, spec.name)
    return spec.path.read_text(encoding="utf-8").strip()
