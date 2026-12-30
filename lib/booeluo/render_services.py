"""Render Core (plus optional upload scanning), Backend roles and Frontend."""

from __future__ import annotations

import copy
from pathlib import Path

from .constants import BACKEND_CORE_ROLES, BACKEND_ROLE_LIMITS, BACKEND_ROLE_TO_NATS_CN
from .schema import ConfigError, LoadedConfig
from .units import Output, container_unit, env_lines, networks
from .yaml_lite import dump_yaml, load_config_file

HEALTH = ["HealthInterval=30s", "HealthTimeout=8s", "HealthRetries=3", "HealthStartPeriod=60s"]


def _deps(cfg: LoadedConfig, pg: str = "", nats: list[str] | None = None) -> list[str]:
    pname = cfg.platform["name"]
    out = [f"{pname}-pg-{pg}.service"] if pg and cfg.pg_instances[pg]["mode"] == "managed" else []
    out += [f"{pname}-nats-{n}.service" for n in nats or [] if cfg.nats_instances[n]["mode"] == "managed"]
    return out


def render_core(cfg: LoadedConfig, out_dir: Path) -> dict[str, list[str]]:
    out = Output(out_dir)
    core = cfg.services["core"]
    if not core["enabled"]:
        return out.result()
    pname = cfg.platform["name"]
    priv, shared = cfg.label_flag(), cfg.label_flag(shared=True)
    rt = cfg.paths.runtime_dir / "core"
    ingestion = core["direct_ingestion"]

    allowed = [h for h in dict.fromkeys([core["alias"], *core["allowed_hosts"]]) if h != core["public_host"]]
    pairs = [
        ("CORE_PUBLIC_HOST", core["public_host"]),
        ("CORE_ALLOWED_HOSTS", ",".join(allowed)),
        ("CORE_DB_MODE", cfg.pg_instances[core["postgres_instance"]]["mode"]),
        ("CORE_DIRECT_INGESTION", "1" if ingestion else "0"),
        ("CORE_MAX_UPLOAD_BYTES", str(core["max_upload_bytes"])),
    ]
    if cfg.services["security"]["enabled"]:
        internal = f"{cfg.keycloak_internal_url}/realms/{cfg.services['security']['keycloak_realm']}"
        pairs += [
            ("SSL_CERT_FILE", "/run/core/oidc_ca"),
            ("CORE_OIDC_ISSUER", cfg.issuer),
            ("CORE_OIDC_AUTHORIZATION_URL", f"{cfg.issuer}/protocol/openid-connect/auth"),
            ("CORE_OIDC_TOKEN_URL", f"{internal}/protocol/openid-connect/token"),
            ("CORE_OIDC_JWKS_URL", f"{internal}/protocol/openid-connect/certs"),
            ("CORE_OIDC_CLIENT_ID", core["oidc_client_id"]),
            ("CORE_OIDC_REDIRECT_URI", cfg.core_redirect_uri),
            ("CORE_OIDC_API_AUDIENCE", core["oidc_api_audience"]),
            ("CORE_OIDC_API_CLIENTS", " ".join(core["oidc_api_clients"])),
            ("CORE_OIDC_EXECUTION_AUDIENCE", core["oidc_execution_audience"]),
            ("CORE_OIDC_EXECUTION_CLIENTS", " ".join(core["oidc_execution_clients"])),
            ("CORE_EXECUTION_ALLOWED_ACT_SUBS", " ".join(core["execution_allowed_act_subs"])),
            ("CORE_EXECUTION_REQUIRE_PEER_SAN", "1" if core["execution_require_peer_san"] else "0"),
        ]
    if cfg.platform["transport_mode"] == "explicit_proxy":
        pairs.append(("HTTPS_PROXY", cfg.platform["explicit_proxy_url"]))
    env = out.config("core/core.env", env_lines(pairs))

    workers = [f"{pname}-core-scan.service", f"{pname}-core-decode.service"] if ingestion else []
    out.unit(f"{pname}-core-app.container", container_unit(
        cfg, f"{pname}-core-app",
        description="Booeluo Core", image=cfg.resolved_ref("core"), service="core",
        nets=networks(cfg, "core"), after=[*_deps(cfg, core["postgres_instance"]), *workers],
        alias=core["alias"], args="--stop-timeout=30 --stop-signal=SIGINT",
        memory="768m", pids=128, cpus=2,
        body=[
            f"PublishPort=127.0.0.1:{core['port']}:8443",
            "Environment=CORE_RUNTIME_STRICT=1", f"EnvironmentFile={env}",
            # With ingestion the scanner sockets live in this directory too, so it is shared.
            f"Volume={rt}/app:/run/core:ro{shared if ingestion else priv}",
            f"Volume={cfg.paths.data_dir}/core/media:/app/public/data:{core['media_mount_mode']}{priv}",
            "Tmpfs=/tmp:rw,nosuid,nodev,noexec,size=256m,mode=1777",
            "Tmpfs=/app/tmp:rw,nosuid,nodev,noexec,size=128m,mode=1777",
            "Tmpfs=/app/log:rw,nosuid,nodev,noexec,size=32m,mode=1777",
        ],
    ))
    if not ingestion:
        return out.result()

    limit = core["max_upload_bytes"]
    template = (cfg.repo_root / "templates/clamav/clamd.conf").read_text(encoding="utf-8")
    # ClamAV counts extracted content as well as the original against MaxScanSize.
    clamd = out.config("core/clamd.conf", template.format(
        upload_limit=limit, scan_limit=max(16 << 20, 2 * limit),
    ))
    out.unit(f"{pname}-core-clamd.container", container_unit(
        cfg, f"{pname}-core-clamd",
        description="Booeluo Core offline ClamAV scanner", image=cfg.resolved_ref("clamav"), service="core-clamd",
        args="--entrypoint=clamd --image-volume=ignore", memory="4g", pids=32, cpus=2,
        body=[
            "Environment=TZ=UTC",
            "Tmpfs=/tmp:rw,nosuid,nodev,noexec,size=128m,mode=1777",
            f"Volume={clamd}:/run/config/clamd.conf:ro{priv}",
            f"Volume={cfg.paths.clamav_signatures_dir}:/var/lib/clamav:ro{priv}",
            f"Volume={rt}/clamd:/run/clamd:rw{shared}",
            "Exec=--config-file=/run/config/clamd.conf",
        ],
    ))
    for role, memory, extra, after in (
        ("scan", "256m" if limit > (32 << 20) else "128m", [f"Volume={rt}/clamd:/run/clamd:ro{shared}"], [f"{pname}-core-clamd.service"]),
        ("decode", "512m", [], []),
    ):
        out.unit(f"{pname}-core-{role}.container", container_unit(
            cfg, f"{pname}-core-{role}",
            description=f"Booeluo Core upload worker ({role})",
            image=cfg.resolved_ref("core-ingestion"), service=f"core-{role}",
            after=after, memory=memory, pids=8, cpus=1,
            body=[
                f"Environment=CORE_MAX_UPLOAD_BYTES={limit}",
                f"Volume={rt}/{role}:/run/identity:ro{priv}",
                f"Volume={rt}/app/{role}:/run/worker:rw{shared}",
                *extra, f"Exec={role}",
            ],
        ))
    return out.result()


def _backend_overlay(cfg: LoadedConfig) -> dict:
    """Optional booru:/providers: sections the operator keeps in a separate file."""
    raw = cfg.services["backend"]["overlay_file"]
    if not raw:
        return {}
    path = cfg.host_path(raw, "services.backend.overlay_file")
    if not path.is_file():
        raise ConfigError(f"services.backend.overlay_file not found: {path}")
    overlay = load_config_file(path)
    unknown = set(overlay) - {"booru", "providers"}
    if unknown:
        raise ConfigError(f"services.backend.overlay_file may only contain booru: and providers:, found {sorted(unknown)}")
    return overlay


def backend_config(cfg: LoadedConfig) -> dict:
    be, core, sec = (cfg.services[s] for s in ("backend", "core", "security"))
    pg = cfg.pg_instances[be["postgres_instance"]]
    host, port, _ = cfg.pg_endpoint(be["postgres_instance"])
    internal = f"{cfg.keycloak_internal_url}/realms/{sec['keycloak_realm']}"

    def transport(ca: str, *, client: bool = True) -> dict:
        t = {"mode": cfg.platform["transport_mode"], "ca_file": f"/run/tls/{ca}-ca.crt"}
        if t["mode"] == "explicit_proxy":
            t["proxy_url"] = cfg.platform["explicit_proxy_url"]
        if client:
            t |= {"cert_file": "/run/tls/workload.crt", "key_file": "/run/tls/workload.key"}
        return t

    postgres = {
        "host": host, "port": port, "database": be["database"], "user": be["runtime_user"],
        "sslmode": "verify-full", "sslrootcert": "/run/tls/db-ca.crt", "max_conns": int(pg["max_conns"]),
    }
    if be["schema"] != "public":
        postgres["schema"] = be["schema"]
    if pg["auth_mode"] == "cert":
        postgres |= {"sslcert": "/run/tls/db-client.crt", "sslkey": "/run/tls/db-client.key"}
    else:
        postgres["password_file"] = "/run/secrets/postgres_password"

    def nats(name: str) -> dict:
        # Each role mounts its own client certificate at this path.
        return {"url": cfg.nats_endpoint(name)[0], "tls": {
            "ca_file": "/run/tls/nats-ca.crt",
            "cert_file": "/run/nats-client/tls.crt", "key_file": "/run/nats-client/tls.key",
        }}

    conf: dict = {
        "log": {"level": "info", "format": "json"},
        "shutdown": {"timeout": "45s"},
        "postgres": postgres,
        "nats": nats(be["nats_instance"]),
        "health": {"listen_address": "127.0.0.1:9100"},
        "api": {
            "listen_address": "0.0.0.0:8080",
            "rate_limit_rpm": int(be["rate_limit_rpm"]),
            "tls": {
                "cert_file": "/run/api-tls/server.crt", "key_file": "/run/api-tls/server.key",
                "client_ca_file": "/run/tls/ca.crt", "require_client_cert": True,
                "healthcheck_cert_file": "/run/tls/workload.crt", "healthcheck_key_file": "/run/tls/workload.key",
            },
            "uploads": {"enabled": bool(be["uploads_enabled"])},
            "booru": {"enabled": bool(be["booru_enabled"])},
        },
        "worker": {"fixture_root": "/var/lib/booeluo/fixtures", "staging_root": "/var/lib/booeluo/staging"},
        "ingestion": {"worker": {"staging_root": "/var/lib/booeluo/staging"}},
        "attributes": {"artifact_root": "/var/lib/booeluo/artifacts"},
        "federation": {
            "mode": "integrated",
            "oidc": {
                "issuer": cfg.issuer,
                "jwks_url": f"{internal}/protocol/openid-connect/certs",
                "audience": be["oidc_audience"], "admin_scopes": list(be["admin_scopes"]),
                "max_token_lifetime": be["max_token_lifetime"], "jwks_cache_ttl": be["jwks_cache_ttl"],
                "transport": transport("security", client=False),
            },
            "delegation": {
                "enabled": True, "issuer": cfg.issuer,
                "token_url": f"{internal}/protocol/openid-connect/token",
                "jwks_url": f"{internal}/protocol/openid-connect/certs",
                "client_id": be["delegation_client_id"],
                "expected_audience": be["delegation_expected_audience"],
                "expected_scope": be["delegation_expected_scope"],
                "required_acr": be["delegation_required_acr"],
                "required_spiffe_san": be["delegation_required_spiffe_san"],
                "transport": transport("security"),
            },
            "openbao": {
                "enabled": True, "address": cfg.openbao_internal_url,
                "cert_mount": "cert", "cert_role": "backend-provider-reader",
                "kv_mount": sec["openbao_kv_mount"], "kv_prefix": be["openbao_kv_prefix"],
                "secret_key": be["openbao_secret_key"],
                "transport": transport("security"),
            },
            "core": {
                "enabled": bool(core["enabled"]), "base_url": f"https://{core['alias']}:8443",
                "transport": transport("core"),
            },
        },
    }
    if be["extra_nats_bindings"]:
        conf["nats_backends"] = {
            name: {**nats(b["instance"]), "route_revision": b["route_revision"], "steps": list(b["steps"])}
            for name, b in be["extra_nats_bindings"].items()
        }
    # Integrated workers can start without a legacy provider registry, but
    # still require the derivative root shared with worker-attributes.
    overlay = _backend_overlay(cfg)
    providers = overlay.get("providers", {})
    if not isinstance(providers, dict):
        raise ConfigError("services.backend.overlay_file providers: must be a mapping")
    return conf | overlay | {
        "providers": {"artifact_root": conf["attributes"]["artifact_root"], **providers},
    }


def render_backend(cfg: LoadedConfig, out_dir: Path) -> dict[str, list[str]]:
    out = Output(out_dir)
    be = cfg.services["backend"]
    if not be["enabled"]:
        return out.result()
    pname = cfg.platform["name"]
    priv, shared = cfg.label_flag(), cfg.label_flag(shared=True)
    rt, data = cfg.paths.runtime_dir / "backend", cfg.paths.data_dir / "backend"

    conf = backend_config(cfg)
    header = "# Generated by booeluo-ctl; edit booeluo.yaml instead.\n"
    main = out.config("backend/booeluo.yaml", header + dump_yaml(conf) + "\n")
    # API uses the dedicated write-only OpenBao role and certificate (C04).
    api_conf = copy.deepcopy(conf)
    if api_conf.get("federation", {}).get("openbao", {}).get("enabled"):
        api_conf["federation"]["openbao"]["cert_role"] = "backend-credential-writer"
        api_conf["federation"]["openbao"]["transport"]["cert_file"] = "/run/api-writer/workload.crt"
        api_conf["federation"]["openbao"]["transport"]["key_file"] = "/run/api-writer/workload.key"
    api_main = out.config("backend/api.yaml", header + dump_yaml(api_conf) + "\n")
    migrate = copy.deepcopy(conf)
    migrate["postgres"]["user"] = be["migrator_user"]
    if "password_file" in migrate["postgres"]:
        migrate["postgres"]["password_file"] = "/run/migrator/postgres_password"
    else:
        migrate["postgres"] |= {"sslcert": "/run/migrator/db.crt", "sslkey": "/run/migrator/db.key"}
    out.config("backend/migrate.yaml", header + dump_yaml(migrate) + "\n")

    nats_deps = [be["nats_instance"], *(b["instance"] for b in be["extra_nats_bindings"].values())]
    for role in [*BACKEND_CORE_ROLES, *be["workers"]]:
        memory, pids, cpus = BACKEND_ROLE_LIMITS[role]
        is_api = role == "api"
        body = [f"PublishPort=127.0.0.1:{be['port']}:8080"] if is_api else []
        body += [
            "Environment=BOOELUO_CONFIG=/etc/booeluo/config.yaml",
            "Tmpfs=/tmp:rw,nosuid,nodev,noexec,mode=1777,size=64m",
            f"Volume={api_main if is_api else main}:/etc/booeluo/config.yaml:ro{shared}",
            f"Volume={rt}/tls:/run/tls:ro{shared}",
            f"Volume={rt}/{'secrets' if role in ('coordinator', 'outbox') else 'overlay-secrets'}:/run/secrets:ro{shared}",
        ]
        if is_api:
            body.append(f"Volume={rt}/api:/run/api-tls:ro{priv}")
            body.append(f"Volume={rt}/api-writer:/run/api-writer:ro{priv}")
        if cn := BACKEND_ROLE_TO_NATS_CN.get(role):
            body.append(f"Volume={rt}/nats/{cn}:/run/nats-client:ro{priv}")
        if role == "worker-embedding":
            body.append("Tmpfs=/var/lib/booeluo/fixtures:ro,nosuid,nodev,noexec,size=1m,mode=0555")
        if role in ("api", "worker-embedding", "worker-ingestion"):
            body.append(f"Volume={data}/staging:/var/lib/booeluo/staging:{'rw' if is_api else 'ro'}{shared}")
        if is_api or role.startswith("worker-"):
            mode = "rw" if role == "worker-attributes" else "ro"
            body.append(f"Volume={data}/artifacts:/var/lib/booeluo/artifacts:{mode}{shared}")
        body += ['HealthCmd=["/app","-healthcheck"]', *HEALTH]
        name = f"{pname}-backend-{role}"
        out.unit(f"{name}.container", container_unit(
            cfg, name,
            description=f"Booeluo Backend {role}", image=cfg.resolved_ref(f"backend-{role}"), service="backend",
            labels=[f"io.booeluo.role={role}"], nets=networks(cfg, "backend"),
            after=_deps(cfg, be["postgres_instance"], nats_deps),
            alias=be["alias"] if is_api else "", args="--stop-timeout=45",
            memory=memory, pids=pids, cpus=cpus, body=body,
        ))
    return out.result()


def render_frontend(cfg: LoadedConfig, out_dir: Path) -> dict[str, list[str]]:
    out = Output(out_dir)
    fe, sec, core, be = (cfg.services[s] for s in ("frontend", "security", "core", "backend"))
    if not fe["enabled"]:
        return out.result()
    pname = cfg.platform["name"]
    priv, shared = cfg.label_flag(), cfg.label_flag(shared=True)
    https = fe["listen_mode"] == "https"
    origin = cfg.frontend_origin
    internal = f"{cfg.keycloak_internal_url}/realms/{sec['keycloak_realm']}/protocol/openid-connect"

    pairs = [
        ("BOOELUO_DEPLOY_MODE", "live"),
        ("BOOELUO_GATEWAY_NETWORK_MODE", "bridge"),
        ("BOOELUO_BFF_LISTEN_MODE", fe["listen_mode"]),
        ("BOOELUO_TRUSTED_PROXY_MODE", "none" if https else "caddy-unix-socket"),
        ("BOOELUO_PUBLIC_ORIGIN", origin),
        ("BOOELUO_SECURITY_ISSUER", cfg.issuer),
        # Auth, token and JWKS URLs together switch off discovery, which would dial the public issuer.
        ("BOOELUO_SECURITY_AUTH_URL", f"{cfg.issuer}/protocol/openid-connect/auth"),
        ("BOOELUO_SECURITY_PUBLIC_AUTH_URL", f"{cfg.issuer}/protocol/openid-connect/auth"),
        ("BOOELUO_SECURITY_END_SESSION_URL", f"{cfg.issuer}/protocol/openid-connect/logout"),
        ("BOOELUO_SECURITY_TOKEN_URL", f"{internal}/token"),
        ("BOOELUO_SECURITY_JWKS_URL", f"{internal}/certs"),
        ("BOOELUO_SECURITY_REVOCATION_URL", f"{internal}/revoke"),
        ("BOOELUO_SECURITY_CA_FILE", "/run/booeluo-tls/security-ca.crt"),
        ("BOOELUO_OIDC_CLIENT_ID", fe["oidc_client_id"]),
        ("BOOELUO_OIDC_CLIENT_SECRET_FILE", "/run/booeluo-keys/oidc-client-secret"),
        ("BOOELUO_OIDC_REDIRECT_URI", f"{origin}/auth/callback"),
        ("BOOELUO_OIDC_CORE_AUDIENCE", fe["oidc_core_audience"]),
        ("BOOELUO_OIDC_SCOPES", " ".join(fe["oidc_core_scopes"])),
        ("BOOELUO_OIDC_BACKEND_AUDIENCE", fe["oidc_backend_audience"]),
        ("BOOELUO_OIDC_BACKEND_SCOPES", " ".join(fe["oidc_backend_scopes"])),
        ("BOOELUO_OIDC_REQUIRE_AT_JWT", "1" if fe["require_at_jwt"] else "0"),
        ("BOOELUO_SESSION_IDLE_SECONDS", str(fe["session_idle_seconds"])),
        ("BOOELUO_SESSION_MAX_SECONDS", str(fe["session_max_seconds"])),
        ("BOOELUO_TLS_CA_FILE", "/run/booeluo-tls/ca.crt"),
        ("BOOELUO_TLS_CERT_FILE", "/run/booeluo-tls/frontend-client.crt"),
        ("BOOELUO_TLS_KEY_FILE", "/run/booeluo-tls/frontend-client.key"),
        ("BOOELUO_WEB_ADMIN_WRITES", "1" if fe["web_admin_writes"] else "0"),
    ]
    if core["enabled"]:
        pairs.append(("BOOELUO_CORE_MAX_UPLOAD_BYTES", str(core["max_upload_bytes"])))
        pairs.append(("BOOELUO_CORE_URL", f"https://{core['alias']}:8443"))
    if be["enabled"]:
        pairs.append(("BOOELUO_BACKEND_ROLES", ",".join([*BACKEND_CORE_ROLES, *be["workers"]])))
        pairs.append(("BOOELUO_BACKEND_URL", f"https://{be['alias']}:8080"))
    if https:
        pairs += [
            ("BOOELUO_BFF_LISTEN_HOST", "0.0.0.0"),
            ("BOOELUO_BFF_LISTEN_PORT", str(fe["listen_port"])),
            ("BOOELUO_BFF_TLS_CERT_FILE", "/run/booeluo-tls/frontend-server.crt"),
            ("BOOELUO_BFF_TLS_KEY_FILE", "/run/booeluo-tls/frontend-server.key"),
        ]
    if cfg.platform["transport_mode"] == "explicit_proxy":
        pairs.append(("BOOELUO_EGRESS_PROXY_URL", cfg.platform["explicit_proxy_url"]))
    env = out.config("frontend/frontend.env", env_lines(pairs))

    rt = cfg.paths.runtime_dir / "frontend"
    out.unit(f"{pname}-frontend.container", container_unit(
        cfg, f"{pname}-frontend",
        description="Booeluo Frontend (SPA and BFF)", image=cfg.resolved_ref("frontend"), service="frontend",
        nets=networks(cfg, "frontend"), alias="booeluo-frontend", memory="512m", pids=256, cpus=1,
        body=[
            *([f"PublishPort=127.0.0.1:{fe['listen_port']}:{fe['listen_port']}"] if https else []),
            "Tmpfs=/tmp:rw,noexec,nosuid,nodev,size=64m,mode=1777",
            f"EnvironmentFile={env}",
            f"Volume={rt}/socket:/run/booeluo-gateway:rw{shared}",
            f"Volume={rt}/tls:/run/booeluo-tls:ro{priv}",
            f"Volume={rt}/secrets:/run/booeluo-keys:ro{priv}",
            'HealthCmd=["node","apps/gateway/healthcheck.ts"]', *HEALTH,
        ],
    ))
    return out.result()
