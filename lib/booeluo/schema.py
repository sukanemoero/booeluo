"""Strict configuration validation, topology resolution, and drift checks."""

from __future__ import annotations

import os
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any
from urllib.parse import urlparse

from .constants import (
    ALIAS_RE,
    BACKEND_WORKER_SPECS,
    CORE_MAX_UPLOAD_CEILING,
    IDENT_RE,
    MAX_NATS_BACKENDS,
    NAME_RE,
    ORG_RE,
    SPIFFE_RE,
)
from .lockfile import ImageLock, load_lockfile
from .yaml_lite import load_config_file


class ConfigError(ValueError):
    """Raised on invalid booeluo.yaml configuration."""


@dataclass
class ResolvedPaths:
    data_dir: Path
    runtime_dir: Path
    config_out_dir: Path
    pki_dir: Path
    unseal_dir: Path
    clamav_signatures_dir: Path


@dataclass
class LoadedConfig:
    source_path: Path
    repo_root: Path
    raw: dict[str, Any]
    lock: ImageLock
    paths: ResolvedPaths
    warnings: list[str] = field(default_factory=list)

    @property
    def platform(self) -> dict[str, Any]:
        return self.raw["platform"]

    @property
    def pki(self) -> dict[str, Any]:
        return self.raw["pki"]

    @property
    def ingress(self) -> dict[str, Any]:
        return self.raw["ingress"]

    @property
    def pg_instances(self) -> dict[str, dict[str, Any]]:
        return self.raw["infrastructure"]["postgres"]["instances"]

    @property
    def nats_instances(self) -> dict[str, dict[str, Any]]:
        return self.raw["infrastructure"]["nats"]["instances"]

    @property
    def services(self) -> dict[str, dict[str, Any]]:
        return self.raw["services"]

    def managed_pg(self) -> dict[str, dict[str, Any]]:
        return {k: v for k, v in self.pg_instances.items() if v["mode"] == "managed"}

    def managed_nats(self) -> dict[str, dict[str, Any]]:
        return {k: v for k, v in self.nats_instances.items() if v["mode"] == "managed"}

    def pg_endpoint(self, name: str) -> tuple[str, int, str]:
        """Return (host, port, mode) for a named PostgreSQL instance."""
        inst = self.pg_instances[name]
        if inst["mode"] == "external":
            return inst["host"], int(inst["port"]), "external"
        return inst["alias"], 5432, "managed"

    def nats_endpoint(self, name: str) -> tuple[str, str]:
        """Return (url, mode) for a named NATS JetStream instance."""
        inst = self.nats_instances[name]
        if inst["mode"] == "external":
            return inst["url"], "external"
        return f"tls://{inst['alias']}:4222", "managed"

    def label_flag(self, shared: bool = False) -> str:
        mode = self.platform["selinux_label_mode"]
        if mode == "none":
            return ""
        if mode == "z":
            return ",z" if shared else ",Z"
        # auto: Podman handles :z/:Z safely as no-ops when SELinux is disabled
        return ",z" if shared else ",Z"


def _require_bool(val: Any, label: str) -> bool:
    if not isinstance(val, bool):
        raise ConfigError(f"{label} must be a boolean")
    return val


def _require_port(val: Any, label: str) -> int:
    if not isinstance(val, int) or isinstance(val, bool) or not (1024 <= val <= 65535):
        raise ConfigError(f"{label} must be an integer between 1024 and 65535 (got {val!r})")
    return val


def _require_https_url(val: Any, label: str) -> str:
    if not isinstance(val, str) or not val:
        raise ConfigError(f"{label} must be a non-empty HTTPS URL")
    u = urlparse(val)
    if u.scheme != "https" or not u.hostname:
        raise ConfigError(f"{label} must use https:// with a valid hostname (got {val!r})")
    return val.rstrip("/")


def _require_choice(val: Any, choices: tuple[str, ...], label: str) -> str:
    if val not in choices:
        raise ConfigError(f"{label} must be one of {choices}, got {val!r}")
    return str(val)


def _merge_defaults(defaults: dict[str, Any], raw: dict[str, Any]) -> dict[str, Any]:
    out = dict(defaults)
    for k, v in raw.items():
        if isinstance(v, dict) and isinstance(out.get(k), dict):
            out[k] = _merge_defaults(out[k], v)
        else:
            out[k] = v
    return out


def _detect_selinux() -> bool:
    enforce = Path("/sys/fs/selinux/enforce")
    return enforce.is_file() and enforce.read_text(encoding="utf-8").strip() == "1"


def load_and_validate_config(
    config_path: Path,
    repo_root: Path,
    *,
    allow_pending_digests: bool = False,
    lock_override: Path | None = None,
) -> LoadedConfig:
    raw = load_config_file(config_path)
    if raw.get("schema_version") != 1:
        raise ConfigError("schema_version must be 1")

    warnings: list[str] = []

    platform = _merge_defaults(
        {
            "name": "booeluo",
            "domain": "booeluo.local",
            "channel": "stable",
            "lock_file": "images.lock.json",
            "network_name": "booeluo-internal",
            "data_dir": "",
            "runtime_dir": "",
            "config_out_dir": "",
            "transport_mode": "native_tls",
            "explicit_proxy_url": "",
            "selinux_label_mode": "auto",
        },
        raw.get("platform") or {},
    )
    if not NAME_RE.match(str(platform["name"])):
        raise ConfigError(f"invalid platform.name: {platform['name']!r}")
    if not NAME_RE.match(str(platform["network_name"])):
        raise ConfigError(f"invalid platform.network_name: {platform['network_name']!r}")
    _require_choice(platform["channel"], ("stable", "dev"), "platform.channel")
    _require_choice(platform["transport_mode"], ("native_tls", "explicit_proxy"), "platform.transport_mode")
    _require_choice(platform["selinux_label_mode"], ("auto", "z", "none"), "platform.selinux_label_mode")
    if platform["transport_mode"] == "explicit_proxy":
        proxy = str(platform["explicit_proxy_url"] or "").strip()
        u = urlparse(proxy)
        if u.scheme not in ("http", "https") or not u.hostname:
            raise ConfigError("platform.explicit_proxy_url must be a valid http(s) URL when transport_mode=explicit_proxy")

    pki = _merge_defaults(
        {
            "mode": "internal_ca",
            "organization": "booeluo-local",
            "spiffe_trust_domain": "security.example.internal",
            "ca_days": 1825,
            "leaf_days": 90,
            "dir": "",
        },
        raw.get("pki") or {},
    )
    _require_choice(pki["mode"], ("internal_ca", "external"), "pki.mode")
    if not ORG_RE.match(str(pki["organization"])):
        raise ConfigError(f"invalid pki.organization: {pki['organization']!r}")
    if not isinstance(pki["ca_days"], int) or not (30 <= pki["ca_days"] <= 3650):
        raise ConfigError("pki.ca_days must be 30..3650")
    if not isinstance(pki["leaf_days"], int) or not (1 <= pki["leaf_days"] <= 397):
        raise ConfigError("pki.leaf_days must be 1..397")

    ingress = _merge_defaults(
        {
            "enabled": True,
            "bind_host": "127.0.0.1",
            "https_port": 8443,
            "tls_mode": "internal_ca",
            "tls_email": "",
            "public_origin": "https://127.0.0.1:8443",
            "publish_root_ca": True,
            "oidc_proxy": False,
        },
        raw.get("ingress") or {},
    )
    _require_bool(ingress["enabled"], "ingress.enabled")
    _require_port(ingress["https_port"], "ingress.https_port")
    _require_choice(ingress["tls_mode"], ("internal_ca", "acme", "manual"), "ingress.tls_mode")
    ingress["public_origin"] = _require_https_url(ingress["public_origin"], "ingress.public_origin")
    _require_bool(ingress["publish_root_ca"], "ingress.publish_root_ca")
    _require_bool(ingress["oidc_proxy"], "ingress.oidc_proxy")
    if ingress["tls_mode"] == "acme" and not str(ingress["tls_email"] or "").strip():
        raise ConfigError("ingress.tls_email is required when ingress.tls_mode=acme")

    # Infrastructure: PostgreSQL
    infra_raw = raw.get("infrastructure") or {}
    pg_block = infra_raw.get("postgres") or {}
    pg_defaults = _merge_defaults(
        {"mode": "managed", "sslmode": "verify-full", "auth_mode": "cert", "max_conns": 16},
        pg_block.get("defaults") or {},
    )
    pg_raw_instances = pg_block.get("instances") or {}
    if not isinstance(pg_raw_instances, dict) or not pg_raw_instances:
        raise ConfigError("infrastructure.postgres.instances must define at least one instance")
    pg_instances: dict[str, dict[str, Any]] = {}
    for name, body in pg_raw_instances.items():
        if not NAME_RE.match(name):
            raise ConfigError(f"invalid PostgreSQL instance name: {name!r}")
        inst = _merge_defaults(pg_defaults, body or {})
        _require_choice(inst["mode"], ("managed", "external"), f"postgres.{name}.mode")
        _require_choice(str(inst.get("version", "18")), ("17", "18"), f"postgres.{name}.version")
        inst["version"] = str(inst.get("version", "18"))
        _require_choice(inst["sslmode"], ("verify-full",), f"postgres.{name}.sslmode")
        _require_choice(inst["auth_mode"], ("cert", "password_file"), f"postgres.{name}.auth_mode")
        if inst["mode"] == "managed":
            _require_port(inst.get("port", 5432), f"postgres.{name}.port")
            default_alias = f"{platform['name']}-pg-{name}"
            inst["alias"] = str(inst.get("alias") or default_alias)
            if not ALIAS_RE.match(inst["alias"]):
                raise ConfigError(f"invalid postgres.{name}.alias: {inst['alias']!r}")
            default_img = "postgres-17" if inst["version"] == "17" else ("postgres-18-pgvector" if inst.get("pgvector") else "postgres-18")
            inst["image_ref"] = str(inst.get("image_ref") or default_img)
            inst["storage"] = _require_choice(inst.get("storage", "persistent"), ("persistent", "tmpfs"), f"postgres.{name}.storage")
            inst.setdefault("memory", "1g")
            inst.setdefault("cpus", 2)
            inst.setdefault("pids_limit", 160)
        else:
            host = str(inst.get("host") or "").strip()
            if not host:
                raise ConfigError(f"postgres.{name}.host is required when mode=external")
            inst["port"] = int(inst.get("port", 5432))
            if not (1 <= inst["port"] <= 65535):
                raise ConfigError(f"postgres.{name}.port must be 1..65535")
            if not str(inst.get("ca_file") or "").strip():
                raise ConfigError(f"postgres.{name}.ca_file is required when mode=external")
        inst["pgvector"] = bool(inst.get("pgvector", False))
        pg_instances[name] = inst

    # Infrastructure: NATS JetStream
    nats_block = infra_raw.get("nats") or {}
    nats_defaults = _merge_defaults(
        {"mode": "managed", "organization": pki["organization"], "max_memory_store": "256MB", "max_file_store": "4GB"},
        nats_block.get("defaults") or {},
    )
    nats_raw_instances = nats_block.get("instances") or {}
    if not isinstance(nats_raw_instances, dict) or not nats_raw_instances:
        raise ConfigError("infrastructure.nats.instances must define at least one instance")
    if len(nats_raw_instances) > MAX_NATS_BACKENDS:
        raise ConfigError(f"too many NATS instances ({len(nats_raw_instances)} > {MAX_NATS_BACKENDS})")
    nats_instances: dict[str, dict[str, Any]] = {}
    for name, body in nats_raw_instances.items():
        if not NAME_RE.match(name):
            raise ConfigError(f"invalid NATS instance name: {name!r}")
        inst = _merge_defaults(nats_defaults, body or {})
        _require_choice(inst["mode"], ("managed", "external"), f"nats.{name}.mode")
        if not ORG_RE.match(str(inst["organization"])):
            raise ConfigError(f"invalid nats.{name}.organization: {inst['organization']!r}")
        if inst["mode"] == "managed":
            _require_port(inst.get("port", 14222), f"nats.{name}.port")
            _require_port(inst.get("monitor_port", 18222), f"nats.{name}.monitor_port")
            if inst["port"] == inst["monitor_port"]:
                raise ConfigError(f"nats.{name}.port and monitor_port must differ")
            inst["alias"] = str(inst.get("alias") or f"{platform['name']}-nats-{name}")
            if not ALIAS_RE.match(inst["alias"]):
                raise ConfigError(f"invalid nats.{name}.alias: {inst['alias']!r}")
            inst["image_ref"] = str(inst.get("image_ref") or "nats")
            _require_choice(inst.get("encryption", "aes"), ("aes",), f"nats.{name}.encryption")
            inst["encryption"] = "aes"
            inst.setdefault("memory", "512m")
            inst.setdefault("cpus", 1)
            inst.setdefault("pids_limit", 64)
        else:
            url = str(inst.get("url") or "").strip()
            u = urlparse(url)
            if u.scheme != "tls" or not u.hostname:
                raise ConfigError(f"nats.{name}.url must use tls:// when mode=external (got {url!r})")
            if not str(inst.get("ca_file") or "").strip():
                raise ConfigError(f"nats.{name}.ca_file is required when mode=external")
        nats_instances[name] = inst

    # Services
    svc_raw = raw.get("services") or {}
    security = _merge_defaults(
        {
            "enabled": True,
            "postgres_instance": next(iter(pg_instances)),
            "database": "keycloak",
            "db_user": "keycloak",
            "keycloak_alias": "security-keycloak",
            "keycloak_port": 18443,
            "keycloak_public_url": "https://127.0.0.1:18443",
            "keycloak_realm": "booeluo",
            "keycloak_client_auth": "request",
            "openbao_alias": "security-openbao",
            "openbao_port": 18200,
            "openbao_url": "https://127.0.0.1:18200",
            "openbao_kv_mount": "secret",
            "openbao_cert_role": "backend-provider-reader",
            "enable_step_ca": False,
            "step_ca_port": 19000,
            "lifecycle_command": "",
            "unseal_dir": "",
            "gpg_recipient": "",
            "gpg_home": "",
            "gpg_passphrase_file": "",
        },
        svc_raw.get("security") or {},
    )
    security["keycloak_public_url"] = _require_https_url(security["keycloak_public_url"], "services.security.keycloak_public_url")
    security["openbao_url"] = _require_https_url(security["openbao_url"], "services.security.openbao_url")
    _require_choice(security["keycloak_client_auth"], ("request", "none"), "services.security.keycloak_client_auth")
    if security["enabled"]:
        if security["postgres_instance"] not in pg_instances:
            raise ConfigError(f"services.security.postgres_instance {security['postgres_instance']!r} not defined")
        if not IDENT_RE.match(security["database"]) or not IDENT_RE.match(security["db_user"]):
            raise ConfigError("services.security.database/db_user must be valid PostgreSQL identifiers")
        _require_port(security["keycloak_port"], "services.security.keycloak_port")
        _require_port(security["openbao_port"], "services.security.openbao_port")
        if security["enable_step_ca"]:
            _require_port(security["step_ca_port"], "services.security.step_ca_port")

    core = _merge_defaults(
        {
            "enabled": True,
            "postgres_instance": next(iter(pg_instances)),
            "database": "booeluo_core",
            "migrator_user": "core_migrator",
            "runtime_user": "core_runtime",
            "alias": "booeluo-core",
            "port": 18444,
            "public_host": f"core.{platform['domain']}",
            "media_mount_mode": "ro",
            "direct_ingestion": False,
            "max_upload_bytes": 16777216,
            "clamav_signatures_dir": "",
            "oidc_client_id": "core-browser",
            "oidc_api_audience": "core-api",
            "oidc_api_clients": ["frontend-gateway", "core-api-client"],
            "oidc_execution_audience": "core-execution",
            "oidc_execution_clients": ["core-backend-execution"],
            "execution_allowed_act_subs": [f"spiffe://{pki['spiffe_trust_domain']}/workload/backend"],
            "execution_require_peer_san": True,
        },
        svc_raw.get("core") or {},
    )
    _require_choice(core["media_mount_mode"], ("ro", "rw"), "services.core.media_mount_mode")
    if core["enabled"]:
        if core["postgres_instance"] not in pg_instances:
            raise ConfigError(f"services.core.postgres_instance {core['postgres_instance']!r} not defined")
        for fld in ("database", "migrator_user", "runtime_user"):
            if not IDENT_RE.match(core[fld]):
                raise ConfigError(f"services.core.{fld} must be a valid PostgreSQL identifier")
        if core["migrator_user"] == core["runtime_user"]:
            raise ConfigError("services.core.migrator_user and runtime_user must be distinct")
        _require_port(core["port"], "services.core.port")
        if not isinstance(core["max_upload_bytes"], int) or not (1 <= core["max_upload_bytes"] <= CORE_MAX_UPLOAD_CEILING):
            raise ConfigError(f"services.core.max_upload_bytes must be 1..{CORE_MAX_UPLOAD_CEILING}")
        if core["oidc_api_audience"] == core["oidc_execution_audience"]:
            raise ConfigError("services.core.oidc_execution_audience must differ from oidc_api_audience")
        for sub in core["execution_allowed_act_subs"]:
            if not SPIFFE_RE.match(str(sub)):
                raise ConfigError(f"invalid SPIFFE URI in core.execution_allowed_act_subs: {sub!r}")

    backend = _merge_defaults(
        {
            "enabled": True,
            "postgres_instance": next(iter(pg_instances)),
            "database": "booeluo_processing",
            "schema": "public",
            "migrator_user": "booeluo_migrator",
            "runtime_user": "booeluo_app",
            "nats_instance": next(iter(nats_instances)),
            "extra_nats_bindings": {},
            "alias": "booeluo-backend-api",
            "port": 18445,
            "rate_limit_rpm": 600,
            "uploads_enabled": False,
            "booru_enabled": False,
            "oidc_audience": "backend-api",
            "admin_scopes": ["backend.jobs.admin"],
            "max_token_lifetime": "5m",
            "jwks_cache_ttl": "60s",
            "delegation_client_id": "core-backend-execution",
            "delegation_expected_audience": "core-execution",
            "delegation_expected_scope": "core.registry.execute",
            "delegation_required_acr": "aal2",
            "delegation_required_spiffe_san": f"spiffe://{pki['spiffe_trust_domain']}/workload/backend",
            "openbao_kv_prefix": "providers",
            "openbao_secret_key": "api_key",
            "workers": list(BACKEND_WORKER_SPECS.keys()),
        },
        svc_raw.get("backend") or {},
    )
    if backend["enabled"]:
        if backend["postgres_instance"] not in pg_instances:
            raise ConfigError(f"services.backend.postgres_instance {backend['postgres_instance']!r} not defined")
        pg_b = pg_instances[backend["postgres_instance"]]
        if not pg_b["pgvector"]:
            if pg_b["mode"] == "managed":
                raise ConfigError(f"services.backend requires pgvector=true on managed postgres instance {backend['postgres_instance']!r}")
            warnings.append(f"external postgres instance {backend['postgres_instance']!r} does not declare pgvector=true; verify extension vector is installed")
        for fld in ("database", "schema", "migrator_user", "runtime_user"):
            if not IDENT_RE.match(backend[fld]):
                raise ConfigError(f"services.backend.{fld} must be a valid PostgreSQL identifier")
        if backend["migrator_user"] == backend["runtime_user"]:
            raise ConfigError("services.backend.migrator_user and runtime_user must be distinct")
        if backend["nats_instance"] not in nats_instances:
            raise ConfigError(f"services.backend.nats_instance {backend['nats_instance']!r} not defined")
        if not isinstance(backend["extra_nats_bindings"], dict):
            raise ConfigError("services.backend.extra_nats_bindings must be a mapping")
        if 1 + len(backend["extra_nats_bindings"]) > MAX_NATS_BACKENDS:
            raise ConfigError(f"backend total NATS bindings cannot exceed {MAX_NATS_BACKENDS}")
        for bname, inst_name in backend["extra_nats_bindings"].items():
            if inst_name not in nats_instances:
                raise ConfigError(f"services.backend.extra_nats_bindings.{bname} references unknown NATS instance {inst_name!r}")
        _require_port(backend["port"], "services.backend.port")
        if not SPIFFE_RE.match(str(backend["delegation_required_spiffe_san"])):
            raise ConfigError("invalid services.backend.delegation_required_spiffe_san")
        for w in backend["workers"]:
            if w not in BACKEND_WORKER_SPECS:
                raise ConfigError(f"unknown backend worker role: {w!r}")

    frontend = _merge_defaults(
        {
            "enabled": True,
            "listen_mode": "socket",
            "listen_port": 18446,
            "oidc_client_id": "frontend-gateway",
            "oidc_core_audience": "core-api",
            "oidc_core_scopes": [
                "openid", "core-api-audience", "core.library.read", "core.library.write",
                "core.favorites.write", "core.registry.read", "core.registry.use", "core.uploads.write",
            ],
            "oidc_backend_audience": "backend-api",
            "oidc_backend_scopes": [
                "openid", "backend-api-audience", "backend.jobs.read", "backend.jobs.write", "backend.admin",
            ],
            "require_at_jwt": True,
            "session_idle_seconds": 900,
            "session_max_seconds": 7200,
            "web_admin_writes": False,
        },
        svc_raw.get("frontend") or {},
    )
    _require_choice(frontend["listen_mode"], ("socket", "https"), "services.frontend.listen_mode")
    if frontend["enabled"]:
        _require_port(frontend["listen_port"], "services.frontend.listen_port")
        if frontend["oidc_core_audience"] == frontend["oidc_backend_audience"]:
            raise ConfigError("services.frontend oidc_core_audience and oidc_backend_audience must be distinct")
        if "openid" not in frontend["oidc_core_scopes"] or "openid" not in frontend["oidc_backend_scopes"]:
            raise ConfigError("services.frontend OIDC scopes must both include 'openid'")
        if frontend["listen_mode"] == "socket" and not ingress["enabled"]:
            warnings.append("frontend.listen_mode=socket while ingress.enabled=false; no HTTP listener will expose the UI")

    # Cross-service drift warning: Backend admin_scopes vs Frontend requested scopes
    if backend["enabled"] and frontend["enabled"]:
        missing_admin = [s for s in backend["admin_scopes"] if s not in frontend["oidc_backend_scopes"]]
        if missing_admin:
            warnings.append(
                f"scope drift: backend.admin_scopes {missing_admin} not requested in frontend.oidc_backend_scopes "
                f"(upstream defaults use backend.jobs.admin vs backend.admin; align with Keycloak realm.json)"
            )
    if backend["enabled"] and core["enabled"]:
        if backend["delegation_expected_audience"] != core["oidc_execution_audience"]:
            raise ConfigError("backend.delegation_expected_audience must match core.oidc_execution_audience")
        if backend["delegation_required_spiffe_san"] not in core["execution_allowed_act_subs"]:
            warnings.append("backend.delegation_required_spiffe_san is not listed in core.execution_allowed_act_subs")

    # Check shared DB name uniqueness inside any shared PostgreSQL instance
    db_owners: dict[tuple[str, str], str] = {}
    for svc_name, svc_cfg in (("security", security), ("core", core), ("backend", backend)):
        if not svc_cfg["enabled"]:
            continue
        key = (svc_cfg["postgres_instance"], svc_cfg["database"])
        if key in db_owners:
            raise ConfigError(
                f"services {db_owners[key]!r} and {svc_name!r} cannot share database {key[1]!r} on instance {key[0]!r}"
            )
        db_owners[key] = svc_name

    # Check loopback/published host port uniqueness across all managed listeners
    used_ports: dict[int, str] = {}
    def _claim(port: int, owner: str) -> None:
        if port in used_ports:
            raise ConfigError(f"port collision: {port} claimed by both {used_ports[port]} and {owner}")
        used_ports[port] = owner

    if ingress["enabled"]:
        _claim(ingress["https_port"], "ingress")
    for name, inst in pg_instances.items():
        if inst["mode"] == "managed":
            _claim(inst["port"], f"postgres.{name}")
    for name, inst in nats_instances.items():
        if inst["mode"] == "managed":
            _claim(inst["port"], f"nats.{name}")
            _claim(inst["monitor_port"], f"nats.{name}.monitor")
    if security["enabled"]:
        _claim(security["keycloak_port"], "security.keycloak")
        _claim(security["openbao_port"], "security.openbao")
        if security["enable_step_ca"]:
            _claim(security["step_ca_port"], "security.step-ca")
    if core["enabled"]:
        _claim(core["port"], "core")
    if backend["enabled"]:
        _claim(backend["port"], "backend")
    if frontend["enabled"] and frontend["listen_mode"] == "https":
        _claim(frontend["listen_port"], "frontend")

    # Resolve lockfile
    lock_rel = lock_override or Path(
        "images.lock.dev.json" if platform["channel"] == "dev" and platform["lock_file"] == "images.lock.json" else platform["lock_file"]
    )
    lock_path = lock_rel if lock_rel.is_absolute() else (repo_root / lock_rel)
    lock = load_lockfile(lock_path, allow_pending=allow_pending_digests)

    # Resolve XDG-safe host paths
    xdg_data = Path(os.environ.get("XDG_DATA_HOME") or (Path.home() / ".local/share"))
    xdg_run = Path(os.environ.get("XDG_RUNTIME_DIR") or f"/run/user/{os.getuid()}")
    data_dir = Path(platform["data_dir"]) if platform["data_dir"] else (xdg_data / platform["name"])
    runtime_dir = Path(platform["runtime_dir"]) if platform["runtime_dir"] else (xdg_run / platform["name"])
    config_out_dir = Path(platform["config_out_dir"]) if platform["config_out_dir"] else (repo_root / "rendered" / platform["name"])
    pki_dir = Path(pki["dir"]) if pki["dir"] else (data_dir / "pki")
    unseal_dir = Path(security["unseal_dir"]) if security["unseal_dir"] else (xdg_data / "booeluo/security/openbao/unseal")
    clamav_dir = Path(core["clamav_signatures_dir"]) if core["clamav_signatures_dir"] else (data_dir / "clamav/db")

    normalized = {
        "schema_version": 1,
        "platform": platform,
        "pki": pki,
        "ingress": ingress,
        "infrastructure": {
            "postgres": {"defaults": pg_defaults, "instances": pg_instances},
            "nats": {"defaults": nats_defaults, "instances": nats_instances},
        },
        "services": {
            "security": security,
            "core": core,
            "backend": backend,
            "frontend": frontend,
        },
    }

    if platform["selinux_label_mode"] == "auto" and not _detect_selinux():
        # Informative only; Podman accepts :z/:Z cleanly on AppArmor/non-SELinux hosts
        pass

    return LoadedConfig(
        source_path=config_path,
        repo_root=repo_root,
        raw=normalized,
        lock=lock,
        paths=ResolvedPaths(
            data_dir=data_dir,
            runtime_dir=runtime_dir,
            config_out_dir=config_out_dir,
            pki_dir=pki_dir,
            unseal_dir=unseal_dir,
            clamav_signatures_dir=clamav_dir,
        ),
        warnings=warnings,
    )
