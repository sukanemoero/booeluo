"""Fill paths.runtime_dir (tmpfs) from the PKI and paths.secrets_dir.

Runs before every start, because a reboot empties tmpfs. Each container gets only
the keys of its own role; the CA key never leaves the PKI directory.
"""

from __future__ import annotations

import secrets
from pathlib import Path
from urllib.parse import quote

from .constants import BACKEND_CORE_ROLES, BACKEND_ROLE_TO_NATS_CN
from .paths import check_private_file, ensure_private_dir, read_env_value, reject_inside_repo, write_file
from .pki import init_pki
from .schema import LoadedConfig
from .secret_store import VolumeProbe, ensure_secrets, podman_volume_exists, read_secret


class Stage:
    def __init__(self, cfg: LoadedConfig) -> None:
        self.cfg, self.pki, self.rt = cfg, cfg.paths.pki_dir, cfg.paths.runtime_dir
        self.ca = (self.pki / "ca.crt").read_bytes()

    def pair(self, leaf: str, crt: str, key: str) -> None:
        write_file(self.rt / crt, (self.pki / f"{leaf}.crt").read_bytes())
        write_file(self.rt / key, (self.pki / f"{leaf}.key").read_bytes())

    def ca_for(self, inst: dict) -> bytes:
        """The CA of a managed instance is ours; an external one brings its own."""
        if inst["mode"] == "managed":
            return self.ca
        path = self.cfg.host_path(inst["ca_file"], "ca_file")
        if not path.is_file():
            raise FileNotFoundError(f"CA file not found: {path}")
        return path.read_bytes().rstrip(b"\n") + b"\n"

    def security_ca(self) -> bytes:
        security = self.cfg.services["security"]
        return self.ca_for({"mode": "managed" if self.cfg.delegated_security else "external", "ca_file": security["ca_file"]})

    def put(self, rel: str, data: bytes | str) -> None:
        write_file(self.rt / rel, data)

    def mkdir(self, rel: str) -> None:
        ensure_private_dir(self.rt / rel, rel)


def _infra(s: Stage) -> None:
    for name in s.cfg.managed_pg():
        d = f"postgres-{name}"
        s.pair(f"postgres/{name}/server", f"{d}/server.crt", f"{d}/server.key")
        s.put(f"{d}/client-ca.crt", s.ca)
        # Only initdb reads it: pg_hba.conf never lets the superuser in over TCP.
        if not (s.rt / d / "bootstrap-password").exists():
            s.put(f"{d}/bootstrap-password", secrets.token_hex(24) + "\n")
    for name in s.cfg.managed_nats():
        d = f"nats-{name}"
        s.pair(f"nats/{name}/server", f"{d}/server.crt", f"{d}/server.key")
        s.put(f"{d}/ca.crt", s.ca)
        s.put(f"{d}/jetstream.key", read_secret(s.cfg, "jetstream.key" if name == "default" else f"jetstream-{name}.key") + "\n")


def _core(s: Stage) -> None:
    core = s.cfg.services["core"]
    pg_name = core["postgres_instance"]
    inst = s.cfg.pg_instances[pg_name]
    host, port, _ = s.cfg.pg_endpoint(pg_name)
    for d, role, user, secret in (
        ("core/app", "db-runtime", core["runtime_user"], f"pg-{pg_name}.password"),
        ("core/migrator", "db-migrator", core["migrator_user"], f"pg-{pg_name}-migrator.password"),
    ):
        s.put(f"{d}/db-ca.crt", s.ca_for(inst))
        query = "sslmode=verify-full&sslrootcert=/run/core/db-ca.crt"
        login = user
        if inst["auth_mode"] == "cert":
            s.pair(f"core/{role}", f"{d}/db-client.crt", f"{d}/db-client.key")
            query += "&sslcert=/run/core/db-client.crt&sslkey=/run/core/db-client.key"
        else:
            login += ":" + quote(read_secret(s.cfg, secret), safe="")
        s.put(f"{d}/core_database_url", f"postgresql://{login}@{host}:{port}/{core['database']}?{query}\n")
    s.pair("core/server", "core/app/core_tls_cert", "core/app/core_tls_key")
    s.put("core/app/core_tls_ca", s.ca)
    s.put("core/app/core_session_key", read_secret(s.cfg, "core_session_key") + "\n")
    if s.cfg.services["security"]["enabled"]:
        s.put("core/app/oidc_ca", s.security_ca())
    ensure_private_dir(s.cfg.paths.data_dir / "core/media", "core media")
    if core["direct_ingestion"]:
        s.mkdir("core/clamd")
        s.pair("core/ingestion-client", "core/app/ingestion_cert", "core/app/ingestion_key")
        s.put("core/app/ingestion_ca", s.ca)
        for role in ("scan", "decode"):
            s.mkdir(f"core/app/{role}")  # the worker's socket directory, seen by Core as /run/core/<role>
            s.pair(f"core/{role}", f"core/{role}/cert", f"core/{role}/key")
            s.put(f"core/{role}/client_ca", s.ca)


def _backend(s: Stage) -> None:
    be = s.cfg.services["backend"]
    pg_name = be["postgres_instance"]
    inst = s.cfg.pg_instances[pg_name]
    s.put("backend/tls/ca.crt", s.ca)
    s.put("backend/tls/core-ca.crt", s.ca)
    s.put("backend/tls/security-ca.crt", s.security_ca())
    s.put("backend/tls/db-ca.crt", s.ca_for(inst))
    bound = [be["nats_instance"], *(b["instance"] for b in be["extra_nats_bindings"].values())]
    s.put("backend/tls/nats-ca.crt", b"".join(dict.fromkeys(s.ca_for(s.cfg.nats_instances[n]) for n in bound)))
    s.pair("backend/workload", "backend/tls/workload.crt", "backend/tls/workload.key")
    s.pair("backend/credential-writer", "backend/api-writer/workload.crt", "backend/api-writer/workload.key")
    s.pair("backend/api-server", "backend/api/server.crt", "backend/api/server.key")
    # The coordinator and outbox never need the overlay's provider and booru keys.
    s.mkdir("backend/secrets")
    s.mkdir("backend/overlay-secrets")
    if inst["auth_mode"] == "cert":
        s.pair("backend/db-runtime", "backend/tls/db-client.crt", "backend/tls/db-client.key")
        s.pair("backend/db-migrator", "backend/migrator/db.crt", "backend/migrator/db.key")
    else:
        for d in ("secrets", "overlay-secrets"):
            s.put(f"backend/{d}/postgres_password", read_secret(s.cfg, f"pg-{pg_name}.password") + "\n")
        s.put("backend/migrator/postgres_password", read_secret(s.cfg, f"pg-{pg_name}-migrator.password") + "\n")
    roles = [*BACKEND_CORE_ROLES, *be["workers"]]
    for cn in ("nats_provision", *(BACKEND_ROLE_TO_NATS_CN[r] for r in roles if r in BACKEND_ROLE_TO_NATS_CN)):
        s.pair(f"nats-clients/{cn}", f"backend/nats/{cn}/tls.crt", f"backend/nats/{cn}/tls.key")
    # Extra files for overlay_file, e.g. provider definitions or a booru API key.
    extra = s.cfg.paths.secrets_dir / "backend"
    if extra.is_dir():
        for path in sorted(p for p in extra.rglob("*") if not p.is_dir() or p.is_symlink()):
            check_private_file(path, "backend secret")
            rel = path.relative_to(extra)
            if str(rel) == "postgres_password":
                raise ValueError(f"{path}: this name is reserved for the database password")
            s.put(f"backend/overlay-secrets/{rel}", path.read_bytes())
    for name in ("artifacts", "staging"):
        ensure_private_dir(s.cfg.paths.data_dir / "backend" / name, f"backend {name}")


def _frontend(s: Stage) -> None:
    s.mkdir("frontend/socket")
    s.put("frontend/tls/ca.crt", s.ca)
    s.put("frontend/tls/security-ca.crt", s.security_ca())
    s.pair("frontend/frontend-client", "frontend/tls/frontend-client.crt", "frontend/tls/frontend-client.key")
    if s.cfg.services["frontend"]["listen_mode"] == "https":
        s.pair("frontend/frontend-server", "frontend/tls/frontend-server.crt", "frontend/tls/frontend-server.key")
    s.put("frontend/secrets/oidc-client-secret", read_secret(s.cfg, "frontend-oidc-client-secret") + "\n")


def _edge(s: Stage) -> None:
    """Each container gets only its own token, even when one .env holds both."""
    ing, tunnel = s.cfg.ingress, s.cfg.edge["cloudflared"]
    if ing["enabled"]:
        s.put("ingress/trust/ca.crt", s.ca)
        if ing["tls_mode"] == "internal_ca":
            s.pair("ingress/server", "ingress/tls/server.crt", "ingress/tls/server.key")
        elif ing["tls_mode"] == "manual":
            key = s.cfg.host_path(ing["key_file"], "ingress.key_file")
            check_private_file(key, "ingress.key_file")
            s.put("ingress/tls/server.crt", s.cfg.host_path(ing["cert_file"], "ingress.cert_file").read_bytes())
            s.put("ingress/tls/server.key", key.read_bytes())
        elif ing["tls_mode"] == "cf_dns":
            path = s.cfg.host_path(ing["cf_dns"]["env_file"], "ingress.cf_dns.env_file")
            token = read_env_value(path, ("CF_API_TOKEN",), "ingress.cf_dns.env_file")
            s.put("ingress/dns/token", token)
    if tunnel["enabled"]:
        path = s.cfg.host_path(tunnel["env_file"], "edge.cloudflared.env_file")
        token = read_env_value(path, ("TUNNEL_TOKEN", "CLOUDFLARE_TUNNEL_TOKEN"), "edge.cloudflared.env_file")
        s.put("cloudflared/token", token)
    if s.cfg.mesh["enabled"]:
        s.put("kuma/token", read_secret(s.cfg, "kuma-dp.token") + "\n")


def stage(cfg: LoadedConfig, *, volume_exists: VolumeProbe = podman_volume_exists) -> Stage:
    """Secrets, certificates, then runtime files. Safe to repeat at any time."""
    rt: Path = cfg.paths.runtime_dir
    reject_inside_repo(rt, cfg.repo_root, "paths.runtime_dir")
    ensure_secrets(cfg, volume_exists=volume_exists)
    init_pki(cfg)
    ensure_private_dir(rt, "paths.runtime_dir")
    s = Stage(cfg)
    _infra(s)
    for name, fill in (("core", _core), ("backend", _backend), ("frontend", _frontend)):
        if cfg.services[name]["enabled"]:
            fill(s)
    _edge(s)
    return s

