"""Render Security, Core (+ClamAV/scan/decode), Backend (9 roles), and Frontend configs & Quadlets."""

from __future__ import annotations

from pathlib import Path
from urllib.parse import urlparse

from .constants import BACKEND_CORE_ROLES, BACKEND_ROLE_TO_NATS_CN, BACKEND_WORKER_SPECS
from .schema import LoadedConfig
from .yaml_lite import dump_yaml


def _apply_tokens(template: str, tokens: dict[str, str]) -> str:
    out = template
    for k, v in tokens.items():
        out = out.replace(f"@{k}@", v)
    return out


def _env_lines(pairs: list[tuple[str, str]]) -> str:
    return "\n".join(f"{k}={v}" for k, v in pairs) + "\n"


def _pg_dep(cfg: LoadedConfig, pg_name: str) -> tuple[str, str]:
    pname = cfg.platform["name"]
    if cfg.pg_instances[pg_name]["mode"] == "managed":
        svc = f"{pname}-pg-{pg_name}.service"
        return f"Wants={svc}\n", f"After={svc}\n"
    return "", ""


def _nats_dep(cfg: LoadedConfig, nats_name: str) -> tuple[str, str]:
    pname = cfg.platform["name"]
    if cfg.nats_instances[nats_name]["mode"] == "managed":
        svc = f"{pname}-nats-{nats_name}.service"
        return f"Wants={svc}\n", f"After={svc}\n"
    return "", ""


def render_security(cfg: LoadedConfig, out_dir: Path) -> dict[str, list[str]]:
    if not cfg.services["security"]["enabled"]:
        return {"units": [], "configs": []}
    templates = cfg.repo_root / "templates/security"
    unit_dir = out_dir / "quadlet"
    cfg_dir = out_dir / "configs/security"
    cfg_dir.mkdir(parents=True, exist_ok=True)

    pname = cfg.platform["name"]
    net_name = cfg.platform["network_name"]
    sec = cfg.services["security"]
    z_priv = cfg.label_flag(shared=False)
    z_shared = cfg.label_flag(shared=True)
    db_host, db_port, _ = cfg.pg_endpoint(sec["postgres_instance"])
    db_wants, db_after = _pg_dep(cfg, sec["postgres_instance"])

    units: list[str] = []
    configs: list[str] = []

    # Keycloak config
    kc_has_pw = False
    if sec["keycloak_client_auth"] == "request":
        lines_kc = [
            "https-client-auth=request",
            "https-trust-store-file=/run/security/workload-truststore.p12",
            "https-trust-store-type=PKCS12",
        ]
        pw_file = cfg.paths.pki_dir / "security/keycloak/truststore-password"
        if pw_file.is_file():
            pw_val = pw_file.read_text(encoding="utf-8").strip()
            if pw_val:
                lines_kc.append(f"https-trust-store-password={pw_val}")
                kc_has_pw = True
        kc_auth_block = "\n".join(lines_kc)
    else:
        kc_auth_block = "# https-client-auth disabled by configuration"

    kc_conf = _apply_tokens(
        (templates / "keycloak.conf.tmpl").read_text(encoding="utf-8"),
        {
            "KEYCLOAK_PUBLIC_URL": sec["keycloak_public_url"],
            "KEYCLOAK_CLIENT_AUTH_BLOCK": kc_auth_block,
            "DB_USER": sec["db_user"],
            "DB_HOST": db_host,
            "DB_PORT": str(db_port),
            "DB_NAME": sec["database"],
        },
    )
    kc_conf_path = cfg_dir / "keycloak.conf"
    kc_conf_path.write_text(kc_conf, encoding="utf-8")
    if kc_has_pw:
        import os as _os
        _os.chmod(kc_conf_path, 0o600)
    configs.append("security/keycloak.conf")

    # OpenBao config + policies
    bao_hcl = _apply_tokens(
        (templates / "bao.hcl.tmpl").read_text(encoding="utf-8"),
        {"OPENBAO_API_ADDR": sec["openbao_url"]},
    )
    (cfg_dir / "bao.hcl").write_text(bao_hcl, encoding="utf-8")
    (cfg_dir / "bao-policy-backend-provider-reader.hcl").write_text(
        _apply_tokens(
            (templates / "bao-policy-backend-provider-reader.hcl.tmpl").read_text(encoding="utf-8"),
            {
                "KV_MOUNT": sec["openbao_kv_mount"],
                "KV_PREFIX": cfg.services["backend"]["openbao_kv_prefix"],
            },
        ),
        encoding="utf-8",
    )
    (cfg_dir / "bao-policy-operator.hcl").write_text(
        (templates / "bao-policy-operator.hcl").read_text(encoding="utf-8"),
        encoding="utf-8",
    )
    configs.extend([
        "security/bao.hcl",
        "security/bao-policy-backend-provider-reader.hcl",
        "security/bao-policy-operator.hcl",
    ])

    # Keycloak Quadlet
    kc_rt = cfg.paths.runtime_dir / "security-keycloak"
    kc_unit = unit_dir / f"{pname}-security-keycloak.container"
    kc_unit.write_text(
        f"[Quadlet]\nDefaultDependencies=false\n\n"
        f"[Unit]\n"
        f"Description=Booeluo Security Keycloak 26.8.4\n"
        f"{db_wants}{db_after}\n"
        f"[Container]\n"
        f"ContainerName={pname}-security-keycloak\n"
        f"Image={cfg.lock.service_ref('security-keycloak')}\n"
        f"Pull=never\n"
        f"LogDriver=journald\n"
        f"Label=io.booeluo.platform={pname}\n"
        f"Label=io.booeluo.service=security-keycloak\n"
        f"Network={net_name}.network\n"
        f"PublishPort=127.0.0.1:{sec['keycloak_port']}:8443\n"
        f"User=1000:1000\n"
        f"UserNS=keep-id:uid=1000,gid=1000\n"
        f"ReadOnly=true\n"
        f"Tmpfs=/tmp:rw,nosuid,nodev,noexec,mode=1777,size=64m\n"
        f"Tmpfs=/opt/keycloak/data:rw,nosuid,nodev,noexec,mode=1777,size=64m\n"
        f"DropCapability=ALL\n"
        f"NoNewPrivileges=true\n"
        f"Volume={kc_rt}:/run/security:ro{z_priv}\n"
        f"Volume={cfg_dir}/keycloak.conf:/run/security-config/keycloak.conf:ro{z_priv}\n"
        f"Volume={kc_rt}/import:/opt/keycloak/data/import:ro{z_priv}\n"
        f"Environment=JAVA_OPTS_KC_HEAP=-XX:MaxRAMPercentage=60\n"
        f"Exec=--config-file=/run/security-config/keycloak.conf start --optimized --import-realm\n"
        f"PodmanArgs=--network-alias={sec['keycloak_alias']} --read-only-tmpfs=false "
        f"--pids-limit=256 --memory=1024m --memory-swap=1024m --cpus=2 --ulimit=core=0:0\n\n"
        f"[Service]\nSuccessExitStatus=143\nRestart=on-failure\nRestartSec=5\nTimeoutStartSec=90\n\n"
        f"[Install]\nWantedBy=default.target\n",
        encoding="utf-8",
    )
    units.append(kc_unit.name)

    # OpenBao Raft volume + Quadlet
    ob_vol = unit_dir / f"{pname}-security-openbao-state.volume"
    ob_vol.write_text(
        f"[Unit]\nDescription=Booeluo Security OpenBao Raft state\n\n"
        f"[Volume]\nLabel=io.booeluo.platform={pname}\nLabel=io.booeluo.service=security-openbao\n",
        encoding="utf-8",
    )
    units.append(ob_vol.name)

    ob_rt = cfg.paths.runtime_dir / "security-openbao"
    ob_unit = unit_dir / f"{pname}-security-openbao.container"
    ob_unit.write_text(
        f"[Quadlet]\nDefaultDependencies=false\n\n"
        f"[Unit]\n"
        f"Description=Booeluo Security OpenBao 2.7.4 (Raft + mTLS)\n\n"
        f"[Container]\n"
        f"ContainerName={pname}-security-openbao\n"
        f"Image={cfg.lock.infra_ref('openbao')}\n"
        f"Pull=never\n"
        f"LogDriver=journald\n"
        f"Label=io.booeluo.platform={pname}\n"
        f"Label=io.booeluo.service=security-openbao\n"
        f"Network={net_name}.network\n"
        f"PublishPort=127.0.0.1:{sec['openbao_port']}:8200\n"
        f"User=100:100\n"
        f"UserNS=keep-id:uid=100,gid=100\n"
        f"ReadOnly=true\n"
        f"Tmpfs=/tmp:rw,nosuid,nodev,noexec,mode=1777,size=64m\n"
        f"DropCapability=ALL\n"
        f"NoNewPrivileges=true\n"
        f"Volume={ob_rt}:/run/security:ro{z_priv}\n"
        f"Volume={cfg_dir}/bao.hcl:/run/security-config/bao.hcl:ro{z_priv}\n"
        f"Volume={ob_vol.name}:/bao/state:rw{z_shared}\n"
        f"Exec=server -config=/run/security-config/bao.hcl\n"
        f"PodmanArgs=--network-alias={sec['openbao_alias']} --entrypoint=/usr/bin/bao --read-only-tmpfs=false "
        f"--pids-limit=96 --memory=384m --memory-swap=384m --cpus=1 --ulimit=core=0:0\n\n"
        f"[Service]\nRestart=on-failure\nRestartSec=5\nTimeoutStartSec=60\n\n"
        f"[Install]\nWantedBy=default.target\n",
        encoding="utf-8",
    )
    units.append(ob_unit.name)

    # Optional step-ca unit
    if sec["enable_step_ca"]:
        ca_state = cfg.paths.data_dir / "step-ca"
        ca_unit = unit_dir / f"{pname}-security-step-ca.container"
        ca_unit.write_text(
            f"[Quadlet]\nDefaultDependencies=false\n\n"
            f"[Unit]\nDescription=Booeluo Security step-ca 0.31.0\n\n"
            f"[Container]\n"
            f"ContainerName={pname}-security-step-ca\n"
            f"Image={cfg.lock.service_ref('security-step-ca')}\n"
            f"Pull=never\n"
            f"LogDriver=journald\n"
            f"Label=io.booeluo.platform={pname}\n"
            f"Network={net_name}.network\n"
            f"PublishPort=127.0.0.1:{sec['step_ca_port']}:9000\n"
            f"User=1000:1000\n"
            f"UserNS=keep-id:uid=1000,gid=1000\n"
            f"ReadOnly=true\n"
            f"DropCapability=ALL\n"
            f"NoNewPrivileges=true\n"
            f"Volume={ca_state}/config:/home/step/config:ro{z_priv}\n"
            f"Volume={ca_state}/certs:/home/step/certs:ro{z_priv}\n"
            f"Volume={ca_state}/issuer:/home/step/secrets:ro{z_priv}\n"
            f"Volume={ca_state}/db:/home/step/db:rw{z_priv}\n"
            f"Volume={ca_state}/password:/run/ca-password/password:ro{z_priv}\n"
            f"Exec=/home/step/config/ca.json --password-file=/run/ca-password/password\n"
            f"PodmanArgs=--network-alias=security-ca --entrypoint=/usr/local/bin/step-ca-unprivileged "
            f"--read-only-tmpfs=false --pids-limit=96 --memory=384m --memory-swap=384m --cpus=1 --ulimit=core=0:0\n\n"
            f"[Service]\nRestart=on-failure\nRestartSec=5\nTimeoutStartSec=60\n\n"
            f"[Install]\nWantedBy=default.target\n",
            encoding="utf-8",
        )
        units.append(ca_unit.name)

    return {"units": units, "configs": configs}


def render_core(cfg: LoadedConfig, out_dir: Path) -> dict[str, list[str]]:
    if not cfg.services["core"]["enabled"]:
        return {"units": [], "configs": []}
    unit_dir = out_dir / "quadlet"
    cfg_dir = out_dir / "configs/core"
    cfg_dir.mkdir(parents=True, exist_ok=True)

    pname = cfg.platform["name"]
    net_name = cfg.platform["network_name"]
    core = cfg.services["core"]
    sec = cfg.services["security"]
    z_priv = cfg.label_flag(shared=False)
    z_shared = cfg.label_flag(shared=True)
    db_host, db_port, db_mode = cfg.pg_endpoint(core["postgres_instance"])
    db_wants, db_after = _pg_dep(cfg, core["postgres_instance"])

    realm = sec["keycloak_realm"]
    kc_internal = f"https://{sec['keycloak_alias']}:8443/realms/{realm}"
    kc_public = f"{sec['keycloak_public_url']}/realms/{realm}"
    core_env_pairs = [
        ("CORE_PUBLIC_HOST", core["public_host"]),
        ("CORE_DB_MODE", db_mode),
        ("CORE_DB_HOST", db_host),
        ("CORE_DB_PORT", str(db_port)),
        ("CORE_DB_NAME", core["database"]),
        ("CORE_DB_USER", core["runtime_user"]),
        ("CORE_DB_SSLMODE", "verify-full"),
        ("CORE_DB_SSLROOTCERT", "/run/core/db-ca.crt"),
        ("CORE_DB_SSLCERT", "/run/core/db-client.crt"),
        ("CORE_DB_SSLKEY", "/run/core/db-client.key"),
        ("SSL_CERT_FILE", "/run/core/core_tls_ca"),
        ("CORE_OIDC_ISSUER", kc_public),
        ("CORE_OIDC_AUTHORIZATION_URL", f"{kc_public}/protocol/openid-connect/auth"),
        ("CORE_OIDC_TOKEN_URL", f"{kc_internal}/protocol/openid-connect/token"),
        ("CORE_OIDC_JWKS_URL", f"{kc_internal}/protocol/openid-connect/certs"),
        ("CORE_OIDC_CLIENT_ID", core["oidc_client_id"]),
        ("CORE_OIDC_REDIRECT_URI", f"https://{core['public_host']}:{core['port']}/core/auth/callback"),
        ("CORE_OIDC_API_AUDIENCE", core["oidc_api_audience"]),
        ("CORE_OIDC_API_CLIENTS", " ".join(core["oidc_api_clients"])),
        ("CORE_OIDC_EXECUTION_AUDIENCE", core["oidc_execution_audience"]),
        ("CORE_OIDC_EXECUTION_CLIENTS", " ".join(core["oidc_execution_clients"])),
        ("CORE_EXECUTION_ALLOWED_ACT_SUBS", " ".join(core["execution_allowed_act_subs"])),
        ("CORE_EXECUTION_REQUIRE_PEER_SAN", "1" if core["execution_require_peer_san"] else "0"),
        ("CORE_DIRECT_INGESTION", "1" if core["direct_ingestion"] else "0"),
        ("CORE_MAX_UPLOAD_BYTES", str(core["max_upload_bytes"])),
        ("CORE_CLAMD_IMAGE", cfg.lock.infra_ref("clamav")),
    ]
    if cfg.platform["transport_mode"] == "explicit_proxy":
        core_env_pairs.append(("HTTPS_PROXY", cfg.platform["explicit_proxy_url"]))

    (cfg_dir / "core.env").write_text(_env_lines(core_env_pairs), encoding="utf-8")
    configs = ["core/core.env"]
    units: list[str] = []

    ing_wants = ""
    ing_after = ""
    ing_vols = ""
    if core["direct_ingestion"]:
        ing_wants = f"Wants={pname}-core-scan.service {pname}-core-decode.service\n"
        ing_after = f"After={pname}-core-scan.service {pname}-core-decode.service\n"
        ing_vols = (
            f"Volume={cfg.paths.runtime_dir}/core/sockets/scan:/run/core-scan:ro{z_shared}\n"
            f"Volume={cfg.paths.runtime_dir}/core/sockets/decode:/run/core-decode:ro{z_shared}\n"
        )

    app_unit = unit_dir / f"{pname}-core-app.container"
    app_unit.write_text(
        f"[Quadlet]\nDefaultDependencies=false\n\n"
        f"[Unit]\n"
        f"Description=Booeluo Core Rails (mTLS + OIDC)\n"
        f"{db_wants}{db_after}{ing_wants}{ing_after}\n"
        f"[Container]\n"
        f"ContainerName={pname}-core-app\n"
        f"Image={cfg.lock.service_ref('core')}\n"
        f"Pull=never\n"
        f"LogDriver=journald\n"
        f"Label=io.booeluo.platform={pname}\n"
        f"Label=io.booeluo.service=core\n"
        f"Network={net_name}.network\n"
        f"PublishPort=127.0.0.1:{core['port']}:8443\n"
        f"User=1000:1000\n"
        f"UserNS=keep-id:uid=1000,gid=1000\n"
        f"Environment=CORE_RUNTIME_STRICT=1\n"
        f"EnvironmentFile={cfg_dir}/core.env\n"
        f"Volume={cfg.paths.runtime_dir}/core/app:/run/core:ro{z_shared}\n"
        f"Volume={cfg.paths.data_dir}/core/media:/app/public/data:{core['media_mount_mode']}{z_priv}\n"
        f"{ing_vols}"
        f"ReadOnly=true\n"
        f"Tmpfs=/tmp:rw,nosuid,nodev,noexec,size=256m,mode=1777\n"
        f"Tmpfs=/app/tmp:rw,nosuid,nodev,noexec,size=128m,mode=1777\n"
        f"Tmpfs=/app/log:rw,nosuid,nodev,noexec,size=32m,mode=1777\n"
        f"DropCapability=ALL\n"
        f"NoNewPrivileges=true\n"
        f"PodmanArgs=--network-alias={core['alias']} --stop-timeout=30 --stop-signal=SIGINT "
        f"--ulimit=core=0:0 --pids-limit=128 --memory=768m --memory-swap=768m --cpus=2\n\n"
        f"[Service]\nRestart=on-failure\nRestartSec=5\nTimeoutStartSec=60\n\n"
        f"[Install]\nWantedBy=default.target\n",
        encoding="utf-8",
    )
    units.append(app_unit.name)

    if core["direct_ingestion"]:
        clamd_conf = (cfg.repo_root / "templates/clamav/clamd.conf").read_text(encoding="utf-8")
        (cfg_dir / "clamd.conf").write_text(clamd_conf, encoding="utf-8")
        configs.append("core/clamd.conf")

        clamd_unit = unit_dir / f"{pname}-core-clamd.container"
        clamd_unit.write_text(
            f"[Quadlet]\nDefaultDependencies=false\n\n"
            f"[Unit]\nDescription=Booeluo Core offline ClamAV 1.5.5 scanner (Network=none)\n\n"
            f"[Container]\n"
            f"ContainerName={pname}-core-clamd\n"
            f"Image={cfg.lock.infra_ref('clamav')}\n"
            f"Pull=never\n"
            f"LogDriver=journald\n"
            f"Label=io.booeluo.platform={pname}\n"
            f"Label=io.booeluo.service=core-clamd\n"
            f"Network=none\n"
            f"User=1000:1000\n"
            f"UserNS=keep-id:uid=1000,gid=1000\n"
            f"Environment=TZ=UTC\n"
            f"Exec=--config-file=/run/config/clamd.conf\n"
            f"Volume={cfg_dir}/clamd.conf:/run/config/clamd.conf:ro{z_priv}\n"
            f"Volume={cfg.paths.clamav_signatures_dir}:/var/lib/clamav:ro{z_priv}\n"
            f"Volume={cfg.paths.runtime_dir}/core/sockets/clamd:/run/clamd:rw{z_shared}\n"
            f"Tmpfs=/tmp:rw,nosuid,nodev,noexec,size=128m,mode=1777\n"
            f"ReadOnly=true\n"
            f"DropCapability=ALL\n"
            f"NoNewPrivileges=true\n"
            f"PodmanArgs=--entrypoint=clamd --image-volume=ignore --ulimit=core=0:0 "
            f"--pids-limit=32 --memory=4g --memory-swap=4g --cpus=2\n\n"
            f"[Service]\nRestart=on-failure\nRestartSec=10\n\n"
            f"[Install]\nWantedBy=default.target\n",
            encoding="utf-8",
        )
        units.append(clamd_unit.name)

        scan_unit = unit_dir / f"{pname}-core-scan.container"
        scan_unit.write_text(
            f"[Quadlet]\nDefaultDependencies=false\n\n"
            f"[Unit]\nDescription=Booeluo Core ClamAV INSTREAM adapter\n"
            f"Wants={pname}-core-clamd.service\nAfter={pname}-core-clamd.service\n\n"
            f"[Container]\n"
            f"ContainerName={pname}-core-scan\n"
            f"Image={cfg.lock.service_ref('core-ingestion')}\n"
            f"Exec=scan\n"
            f"Pull=never\n"
            f"LogDriver=journald\n"
            f"Label=io.booeluo.platform={pname}\n"
            f"Network=none\n"
            f"User=1000:1000\n"
            f"UserNS=keep-id:uid=1000,gid=1000\n"
            f"Volume={cfg.paths.runtime_dir}/core/scan:/run/identity:ro{z_priv}\n"
            f"Volume={cfg.paths.runtime_dir}/core/sockets/scan:/run/worker:rw{z_shared}\n"
            f"Volume={cfg.paths.runtime_dir}/core/sockets/clamd:/run/clamd:ro{z_shared}\n"
            f"ReadOnly=true\n"
            f"DropCapability=ALL\n"
            f"NoNewPrivileges=true\n"
            f"PodmanArgs=--ulimit=core=0:0 --pids-limit=8 --memory=128m --memory-swap=128m --cpus=1\n\n"
            f"[Service]\nRestart=on-failure\nRestartSec=5\n\n"
            f"[Install]\nWantedBy=default.target\n",
            encoding="utf-8",
        )
        units.append(scan_unit.name)

        decode_unit = unit_dir / f"{pname}-core-decode.container"
        decode_unit.write_text(
            f"[Quadlet]\nDefaultDependencies=false\n\n"
            f"[Unit]\nDescription=Booeluo Core isolated image decoder\n\n"
            f"[Container]\n"
            f"ContainerName={pname}-core-decode\n"
            f"Image={cfg.lock.service_ref('core-ingestion')}\n"
            f"Exec=decode\n"
            f"Pull=never\n"
            f"LogDriver=journald\n"
            f"Label=io.booeluo.platform={pname}\n"
            f"Network=none\n"
            f"User=1000:1000\n"
            f"UserNS=keep-id:uid=1000,gid=1000\n"
            f"Volume={cfg.paths.runtime_dir}/core/decode:/run/identity:ro{z_priv}\n"
            f"Volume={cfg.paths.runtime_dir}/core/sockets/decode:/run/worker:rw{z_shared}\n"
            f"ReadOnly=true\n"
            f"DropCapability=ALL\n"
            f"NoNewPrivileges=true\n"
            f"PodmanArgs=--ulimit=core=0:0 --pids-limit=8 --memory=512m --memory-swap=512m --cpus=1\n\n"
            f"[Service]\nRestart=on-failure\nRestartSec=5\n\n"
            f"[Install]\nWantedBy=default.target\n",
            encoding="utf-8",
        )
        units.append(decode_unit.name)

    return {"units": units, "configs": configs}


def render_backend(cfg: LoadedConfig, out_dir: Path) -> dict[str, list[str]]:
    if not cfg.services["backend"]["enabled"]:
        return {"units": [], "configs": []}
    unit_dir = out_dir / "quadlet"
    cfg_dir = out_dir / "configs/backend"
    cfg_dir.mkdir(parents=True, exist_ok=True)

    pname = cfg.platform["name"]
    net_name = cfg.platform["network_name"]
    be = cfg.services["backend"]
    sec = cfg.services["security"]
    core = cfg.services["core"]
    z_priv = cfg.label_flag(shared=False)
    z_shared = cfg.label_flag(shared=True)

    pg_inst = cfg.pg_instances[be["postgres_instance"]]
    pg_host, pg_port, _ = cfg.pg_endpoint(be["postgres_instance"])
    nats_url, _ = cfg.nats_endpoint(be["nats_instance"])
    db_wants, db_after = _pg_dep(cfg, be["postgres_instance"])
    nats_wants, nats_after = _nats_dep(cfg, be["nats_instance"])

    realm = sec["keycloak_realm"]
    kc_internal = f"https://{sec['keycloak_alias']}:8443/realms/{realm}"
    kc_public = f"{sec['keycloak_public_url']}/realms/{realm}"
    ob_internal = f"https://{sec['openbao_alias']}:8200"
    core_internal = f"https://{core['alias']}:8443"

    tmode = cfg.platform["transport_mode"]
    def _transport(include_client: bool = False) -> dict[str, str]:
        t: dict[str, str] = {"mode": tmode, "ca_file": "/run/tls/security-ca.crt"}
        if tmode == "explicit_proxy":
            t["proxy_url"] = cfg.platform["explicit_proxy_url"]
        if include_client:
            t["cert_file"] = "/run/tls/workload.crt"
            t["key_file"] = "/run/tls/workload.key"
        return t

    pg_cfg: dict = {
        "host": pg_host,
        "port": pg_port,
        "database": be["database"],
        "user": be["runtime_user"],
        "sslmode": "verify-full",
        "sslrootcert": "/run/tls/db-ca.crt",
        "max_conns": int(pg_inst["max_conns"]),
    }
    if pg_inst["auth_mode"] == "cert":
        pg_cfg["sslcert"] = "/run/tls/db-client.crt"
        pg_cfg["sslkey"] = "/run/tls/db-client.key"
    else:
        pg_cfg["password_file"] = "/run/secrets/postgres_password"

    nats_cfg: dict = {
        "url": nats_url,
        "tls": {
            "ca_file": "/run/tls/nats-ca.crt",
            "cert_file": "/run/tls/nats-client.crt",
            "key_file": "/run/tls/nats-client.key",
        },
    }
    if be["extra_nats_bindings"]:
        backends_map = {}
        for bname, inst_name in be["extra_nats_bindings"].items():
            b_url, _ = cfg.nats_endpoint(inst_name)
            backends_map[bname] = {"url": b_url}
        nats_cfg["backends"] = backends_map

    ob_transport = _transport(include_client=True)
    ob_transport["ca_file"] = "/run/tls/openbao-ca.crt"
    core_transport = _transport(include_client=True)
    core_transport["ca_file"] = "/run/tls/core-ca.crt"

    backend_yaml_obj = {
        "log": {"level": "info", "format": "json"},
        "shutdown": {"timeout": "45s"},
        "postgres": pg_cfg,
        "nats": nats_cfg,
        "api": {
            "listen_address": "0.0.0.0:8080",
            "rate_limit_rpm": int(be["rate_limit_rpm"]),
            "tls": {
                "cert_file": "/run/tls/api-server.crt",
                "key_file": "/run/tls/api-server.key",
                "client_ca_file": "/run/tls/security-ca.crt",
                "require_client_cert": True,
            },
            "uploads": {"enabled": bool(be["uploads_enabled"])},
            "booru": {"enabled": bool(be["booru_enabled"])},
        },
        "federation": {
            "mode": "integrated",
            "oidc": {
                "issuer": kc_public,
                "jwks_url": f"{kc_internal}/protocol/openid-connect/certs",
                "audience": be["oidc_audience"],
                "admin_scopes": list(be["admin_scopes"]),
                "max_token_lifetime": be["max_token_lifetime"],
                "jwks_cache_ttl": be["jwks_cache_ttl"],
                "transport": _transport(include_client=False),
            },
            "delegation": {
                "enabled": True,
                "issuer": kc_public,
                "token_url": f"{kc_internal}/protocol/openid-connect/token",
                "jwks_url": f"{kc_internal}/protocol/openid-connect/certs",
                "client_id": be["delegation_client_id"],
                "expected_audience": be["delegation_expected_audience"],
                "expected_scope": be["delegation_expected_scope"],
                "required_acr": be["delegation_required_acr"],
                "required_spiffe_san": be["delegation_required_spiffe_san"],
                "transport": _transport(include_client=True),
            },
            "openbao": {
                "enabled": True,
                "address": ob_internal,
                "cert_mount": "cert",
                "cert_role": sec["openbao_cert_role"],
                "kv_mount": sec["openbao_kv_mount"],
                "kv_prefix": be["openbao_kv_prefix"],
                "secret_key": be["openbao_secret_key"],
                "transport": ob_transport,
            },
            "core": {
                "enabled": bool(core["enabled"]),
                "base_url": core_internal,
                "transport": core_transport,
            },
        },
    }

    import copy
    (cfg_dir / "booeluo.yaml").write_text(
        "# Generated by booeluo-ctl — do not edit manually (edit booeluo.yaml at repo root).\n"
        + dump_yaml(backend_yaml_obj)
        + "\n",
        encoding="utf-8",
    )
    # Dedicated migrator config (avoids nested bind-mounts & enforces exact migrator DB role)
    migrate_obj = copy.deepcopy(backend_yaml_obj)
    migrate_obj["postgres"]["user"] = be["migrator_user"]
    if pg_inst["auth_mode"] == "cert":
        migrate_obj["postgres"]["sslcert"] = "/run/db-migrator/client.crt"
        migrate_obj["postgres"]["sslkey"] = "/run/db-migrator/client.key"
    (cfg_dir / "migrate.yaml").write_text(
        "# Generated by booeluo-ctl — explicit migrator config (never used by runtime roles).\n"
        + dump_yaml(migrate_obj)
        + "\n",
        encoding="utf-8",
    )
    configs = ["backend/booeluo.yaml", "backend/migrate.yaml"]
    units: list[str] = []

    roles = list(BACKEND_CORE_ROLES)
    for w in be["workers"]:
        mem, pids, cpus, is_api, mounts_art = BACKEND_WORKER_SPECS[w]
        roles.append((w, mem, pids, cpus, is_api, mounts_art))

    for role, mem, pids, cpus, is_api, mounts_art in roles:
        img = cfg.lock.service_ref(f"backend-{role}")
        unit_name = f"{pname}-backend-{role}"
        rt_dir = cfg.paths.runtime_dir / "backend"
        publish = f"PublishPort=127.0.0.1:{be['port']}:8080\n" if is_api else ""
        alias_arg = f"--network-alias={be['alias']} " if is_api else ""
        art_vol = f"Volume={cfg.paths.data_dir}/backend/artifacts:/var/lib/booeluo/artifacts:rw{z_priv}\n" if mounts_art else ""

        nats_cn = BACKEND_ROLE_TO_NATS_CN.get(role)
        nats_role_vols = ""
        cfg_file_path = cfg_dir / "booeluo.yaml"
        if nats_cn:
            role_obj = copy.deepcopy(backend_yaml_obj)
            role_obj["nats"]["tls"]["cert_file"] = "/run/nats-role/client.crt"
            role_obj["nats"]["tls"]["key_file"] = "/run/nats-role/client.key"
            cfg_file_path = cfg_dir / f"booeluo-{role}.yaml"
            cfg_file_path.write_text(
                f"# Generated by booeluo-ctl — role config for {role} (NATS CN={nats_cn}).\n"
                + dump_yaml(role_obj)
                + "\n",
                encoding="utf-8",
            )
            configs.append(f"backend/booeluo-{role}.yaml")
            nats_role_vols = (
                f"Volume={rt_dir}/tls/nats/{nats_cn}/client.crt:/run/nats-role/client.crt:ro{z_shared}\n"
                f"Volume={rt_dir}/tls/nats/{nats_cn}/client.key:/run/nats-role/client.key:ro{z_shared}\n"
            )

        ufile = unit_dir / f"{unit_name}.container"
        ufile.write_text(
            f"[Quadlet]\nDefaultDependencies=false\n\n"
            f"[Unit]\n"
            f"Description=Booeluo Backend {role}\n"
            f"{db_wants}{db_after}{nats_wants}{nats_after}\n"
            f"[Container]\n"
            f"ContainerName={unit_name}\n"
            f"Image={img}\n"
            f"Pull=never\n"
            f"LogDriver=journald\n"
            f"Label=io.booeluo.platform={pname}\n"
            f"Label=io.booeluo.service=backend\n"
            f"Label=io.booeluo.role={role}\n"
            f"Network={net_name}.network\n"
            f"{publish}"
            f"User=1000:1000\n"
            f"UserNS=keep-id:uid=1000,gid=1000\n"
            f"ReadOnly=true\n"
            f"Tmpfs=/tmp:rw,nosuid,nodev,noexec,mode=1777,size=64m\n"
            f"DropCapability=ALL\n"
            f"NoNewPrivileges=true\n"
            f"Environment=BOOELUO_CONFIG=/etc/booeluo/config.yaml\n"
            f"Volume={cfg_file_path}:/etc/booeluo/config.yaml:ro{z_priv}\n"
            f"Volume={rt_dir}/tls:/run/tls:ro{z_shared}\n"
            f"Volume={rt_dir}/secrets:/run/secrets:ro{z_shared}\n"
            f"{nats_role_vols}"
            f"{art_vol}"
            f"PodmanArgs={alias_arg}--read-only-tmpfs=false --stop-timeout=45 --ulimit=core=0:0 "
            f"--pids-limit={pids} --memory={mem} --memory-swap={mem} --cpus={cpus}\n\n"
            f"[Service]\nRestart=on-failure\nRestartSec=5\nTimeoutStartSec=60\n\n"
            f"[Install]\nWantedBy=default.target\n",
            encoding="utf-8",
        )
        units.append(ufile.name)

    return {"units": units, "configs": configs}


def render_frontend(cfg: LoadedConfig, out_dir: Path) -> dict[str, list[str]]:
    if not cfg.services["frontend"]["enabled"]:
        return {"units": [], "configs": []}
    unit_dir = out_dir / "quadlet"
    cfg_dir = out_dir / "configs/frontend"
    cfg_dir.mkdir(parents=True, exist_ok=True)

    pname = cfg.platform["name"]
    net_name = cfg.platform["network_name"]
    fe = cfg.services["frontend"]
    sec = cfg.services["security"]
    core = cfg.services["core"]
    be = cfg.services["backend"]
    z_priv = cfg.label_flag(shared=False)
    z_shared = cfg.label_flag(shared=True)

    listen_mode = fe["listen_mode"]
    if listen_mode == "socket":
        public_origin = cfg.ingress["public_origin"]
        proxy_mode = "caddy-unix-socket"
    else:
        public_origin = f"https://127.0.0.1:{fe['listen_port']}"
        proxy_mode = "none"

    realm = sec["keycloak_realm"]
    kc_internal = f"https://{sec['keycloak_alias']}:8443/realms/{realm}"
    kc_public_base = cfg.ingress["public_origin"] if (listen_mode == "socket" and cfg.ingress["oidc_proxy"]) else sec["keycloak_public_url"]
    kc_public = f"{kc_public_base}/realms/{realm}"

    env_pairs = [
        ("BOOELUO_DEPLOY_MODE", "live"),
        ("BOOELUO_INTEGRATED_MODE", "1"),
        ("BOOELUO_GATEWAY_CONTAINER", "1"),
        ("BOOELUO_GATEWAY_NETWORK_MODE", "bridge"),
        ("BOOELUO_BFF_LISTEN_MODE", listen_mode),
        ("BOOELUO_TRUSTED_PROXY_MODE", proxy_mode),
        ("BOOELUO_PUBLIC_ORIGIN", public_origin),
        ("BOOELUO_SECURITY_ISSUER", f"{sec['keycloak_public_url']}/realms/{realm}"),
        ("BOOELUO_SECURITY_PUBLIC_AUTH_URL", f"{kc_public}/protocol/openid-connect/auth"),
        ("BOOELUO_SECURITY_TOKEN_URL", f"{kc_internal}/protocol/openid-connect/token"),
        ("BOOELUO_SECURITY_JWKS_URL", f"{kc_internal}/protocol/openid-connect/certs"),
        ("BOOELUO_SECURITY_REVOCATION_URL", f"{kc_internal}/protocol/openid-connect/revoke"),
        ("BOOELUO_SECURITY_END_SESSION_URL", f"{kc_public}/protocol/openid-connect/logout"),
        ("BOOELUO_CORE_URL", f"https://{core['alias']}:8443"),
        ("BOOELUO_BACKEND_URL", f"https://{be['alias']}:8080"),
        ("BOOELUO_OIDC_CLIENT_ID", fe["oidc_client_id"]),
        ("BOOELUO_OIDC_CLIENT_SECRET_FILE", "/run/booeluo-keys/oidc-client-secret"),
        ("BOOELUO_OIDC_REDIRECT_URI", f"{public_origin}/auth/callback"),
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
    if listen_mode == "https":
        env_pairs.extend([
            ("BOOELUO_BFF_LISTEN_HOST", "0.0.0.0"),
            ("BOOELUO_BFF_LISTEN_PORT", str(fe["listen_port"])),
            ("BOOELUO_BFF_TLS_CERT_FILE", "/run/booeluo-tls/frontend-server.crt"),
            ("BOOELUO_BFF_TLS_KEY_FILE", "/run/booeluo-tls/frontend-server.key"),
        ])
    if cfg.platform["transport_mode"] == "explicit_proxy":
        env_pairs.append(("BOOELUO_EGRESS_PROXY_URL", cfg.platform["explicit_proxy_url"]))

    (cfg_dir / "frontend.env").write_text(_env_lines(env_pairs), encoding="utf-8")

    rt_fe = cfg.paths.runtime_dir / "frontend"
    publish = f"PublishPort=127.0.0.1:{fe['listen_port']}:{fe['listen_port']}\n" if listen_mode == "https" else ""
    health_cmd = (
        '["node","-e","import(\'node:http\').then(({default:h})=>{const r=h.get({socketPath:\'/run/booeluo-gateway/gateway.sock\',path:\'/healthz\'},res=>{process.exit(res.statusCode===200?0:1)});r.on(\'error\',()=>process.exit(1));})"]'
        if listen_mode == "socket"
        else '["node","-e","import(\'node:https\').then(({default:h})=>{const r=h.get({host:\'127.0.0.1\',port:' + str(fe["listen_port"]) + ',path:\'/healthz\',rejectUnauthorized:false},res=>{process.exit(res.statusCode===200?0:1)});r.on(\'error\',()=>process.exit(1));})"]'
    )

    ufile = unit_dir / f"{pname}-frontend.container"
    ufile.write_text(
        f"[Quadlet]\nDefaultDependencies=false\n\n"
        f"[Unit]\n"
        f"Description=Booeluo Frontend Integrated SPA + BFF\n"
        f"After={pname}-security-keycloak.service\n\n"
        f"[Container]\n"
        f"ContainerName={pname}-frontend\n"
        f"Image={cfg.lock.service_ref('frontend')}\n"
        f"Pull=never\n"
        f"LogDriver=journald\n"
        f"Label=io.booeluo.platform={pname}\n"
        f"Label=io.booeluo.service=frontend\n"
        f"Network={net_name}.network\n"
        f"{publish}"
        f"User=1000:1000\n"
        f"UserNS=keep-id:uid=1000,gid=1000\n"
        f"ReadOnly=true\n"
        f"Tmpfs=/tmp:rw,noexec,nosuid,size=64m,mode=1777\n"
        f"DropCapability=ALL\n"
        f"NoNewPrivileges=true\n"
        f"EnvironmentFile={cfg_dir}/frontend.env\n"
        f"# Owner-private bind mount (avoids Podman tmpfs socket incompatibility)\n"
        f"Volume={rt_fe}/socket:/run/booeluo-gateway:rw{z_shared}\n"
        f"Volume={rt_fe}/tls:/run/booeluo-tls:ro{z_priv}\n"
        f"Volume={rt_fe}/secrets:/run/booeluo-keys:ro{z_priv}\n"
        f"HealthCmd={health_cmd}\n"
        f"HealthInterval=30s\n"
        f"HealthTimeout=5s\n"
        f"HealthRetries=3\n"
        f"PodmanArgs=--network-alias=booeluo-frontend --read-only-tmpfs=false "
        f"--pids-limit=256 --memory=512m --memory-swap=512m --cpus=1 --ulimit=core=0:0\n\n"
        f"[Service]\nRestart=on-failure\nRestartSec=5\nTimeoutStartSec=60\n\n"
        f"[Install]\nWantedBy=default.target\n",
        encoding="utf-8",
    )
    return {"units": [ufile.name], "configs": ["frontend/frontend.env"]}
