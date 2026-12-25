"""Render managed PostgreSQL (17/18/pgvector), NATS JetStream, and shared Podman network Quadlets.

External instances are strictly excluded: zero .container/.volume/.network units generated.
"""

from __future__ import annotations

import os
from pathlib import Path

from .schema import LoadedConfig


def _apply_tokens(template: str, tokens: dict[str, str]) -> str:
    out = template
    for k, v in tokens.items():
        out = out.replace(f"@{k}@", v)
    return out


def _services_using_pg(cfg: LoadedConfig, pg_name: str) -> list[str]:
    users = []
    for svc in ("security", "core", "backend"):
        if cfg.services[svc]["enabled"] and cfg.services[svc]["postgres_instance"] == pg_name:
            users.append(svc)
    return users


def _pg_hba_rules_for(cfg: LoadedConfig, pg_name: str, inst: dict, map_name: str) -> tuple[str, str]:
    auth = inst["auth_mode"]
    hba_lines: list[str] = []
    ident_lines: list[str] = []
    for svc in _services_using_pg(cfg, pg_name):
        sc = cfg.services[svc]
        db = sc["database"]
        if svc == "security":
            roles = [sc["db_user"]]
        else:
            roles = [sc["migrator_user"], sc["runtime_user"]]
        for role in roles:
            if auth == "cert":
                hba_lines.append(f"hostssl {db} {role} 0.0.0.0/0 cert map={map_name} clientcert=verify-full")
                hba_lines.append(f"hostssl {db} {role} ::/0 cert map={map_name} clientcert=verify-full")
                ident_lines.append(f"{map_name}  {role}  {role}")
            else:
                hba_lines.append(f"hostssl {db} {role} 0.0.0.0/0 scram-sha-256")
                hba_lines.append(f"hostssl {db} {role} ::/0 scram-sha-256")
    # Deduplicate while preserving order
    return "\n".join(dict.fromkeys(hba_lines)), "\n".join(dict.fromkeys(ident_lines))


def render_infra(cfg: LoadedConfig, out_dir: Path) -> dict[str, list[str]]:
    templates = cfg.repo_root / "templates"
    unit_dir = out_dir / "quadlet"
    cfg_dir = out_dir / "configs"
    unit_dir.mkdir(parents=True, exist_ok=True)
    cfg_dir.mkdir(parents=True, exist_ok=True)

    pname = cfg.platform["name"]
    net_name = cfg.platform["network_name"]
    z_shared = cfg.label_flag(shared=True)
    z_priv = cfg.label_flag(shared=False)

    rendered_units: list[str] = []
    rendered_configs: list[str] = []

    # Shared internal platform network (no external gateway routing by itself)
    net_file = unit_dir / f"{net_name}.network"
    net_file.write_text(
        f"[Unit]\n"
        f"Description=Booeluo internal platform network ({pname})\n\n"
        f"[Network]\n"
        f"NetworkName={net_name}\n"
        f"Driver=bridge\n"
        f"Internal=true\n"
        f"Label=io.booeluo.platform={pname}\n",
        encoding="utf-8",
    )
    rendered_units.append(net_file.name)

    # Managed PostgreSQL instances
    for pg_name, inst in cfg.managed_pg().items():
        users = _services_using_pg(cfg, pg_name)
        if not users:
            continue
        ver = inst["version"]
        img = cfg.lock.infra_ref(inst["image_ref"])
        alias = inst["alias"]
        unit_base = f"{pname}-pg-{pg_name}"
        pg_cfg_dir = cfg_dir / f"postgres-{pg_name}"
        pg_cfg_dir.mkdir(parents=True, exist_ok=True)
        rt_dir = cfg.paths.runtime_dir / f"postgres-{pg_name}"

        # Choose mount path matching PG major version (PG18 mounts at /var/lib/postgresql!)
        if ver == "17":
            data_target = "/var/lib/postgresql/data"
            exec_args = "postgres -c ssl=on -c ssl_cert_file=/run/security/server.crt -c ssl_key_file=/run/security/server.key -c ssl_ca_file=/run/security/client-ca.crt -c hba_file=/run/config/pg_hba.conf -c password_encryption=scram-sha-256"
            rt_mount = f"{rt_dir}:/run/security:ro{z_priv}"
            tmpfs_run = "Tmpfs=/var/run/postgresql:rw,nosuid,nodev,noexec,mode=1777,size=16m\n"
            pw_env = "Environment=POSTGRES_PASSWORD_FILE=/run/security/bootstrap-password\n"
        else:
            data_target = "/var/lib/postgresql"
            exec_args = "postgres -D /var/lib/postgresql/18/docker -c config_file=/run/config/postgresql.conf"
            rt_mount = f"{rt_dir}:/run/core:ro{z_priv}" if ("core" in users and "backend" not in users) else f"{rt_dir}:/run/tls:ro{z_priv}"
            tmpfs_run = "Tmpfs=/var/run/postgresql:rw,nosuid,nodev,noexec,mode=1777,size=16m\n"
            pw_env = "Environment=POSTGRES_PASSWORD_FILE=/run/tls/bootstrap-password\n" if not ("core" in users and "backend" not in users) else "Environment=POSTGRES_PASSWORD_FILE=/run/core/bootstrap-password\n"

        # Render config files + idempotent provisioning SQL
        if ver == "17" and users == ["security"]:
            hba_text = (templates / "postgres/security-pg_hba.conf").read_text(encoding="utf-8")
            (pg_cfg_dir / "pg_hba.conf").write_text(hba_text, encoding="utf-8")
            init_sql = (templates / "postgres/security-init-keycloak.sql").read_text(encoding="utf-8")
            (pg_cfg_dir / "10-init-security.sql").write_text(init_sql, encoding="utf-8")
            rendered_configs.extend([f"postgres-{pg_name}/pg_hba.conf", f"postgres-{pg_name}/10-init-security.sql"])
        else:
            map_name = "booeluo_core_map" if ("core" in users and "backend" not in users) else "booeluo_backend_map"
            hba_rules, ident_lines = _pg_hba_rules_for(cfg, pg_name, inst, map_name)
            tmpl_prefix = "core" if ("core" in users and "backend" not in users) else "backend"
            # When backend + core share one PG18 instance, ensure ssl paths point at /run/tls
            pg_conf = _apply_tokens(
                (templates / f"postgres/{tmpl_prefix}-postgresql.conf.tmpl").read_text(encoding="utf-8"),
                {"PG_VERSION": ver, "UNIX_SOCKET_DIR": "/var/run/postgresql"},
            )
            (pg_cfg_dir / "postgresql.conf").write_text(pg_conf, encoding="utf-8")
            (pg_cfg_dir / "pg_hba.conf").write_text(
                f"# Booeluo PostgreSQL {ver} ({pg_name}) — reject plaintext; TLS verify-full\n"
                "local     all  postgres  peer\n"
                "hostnossl all  all       all  reject\n"
                f"{hba_rules}\n",
                encoding="utf-8",
            )
            (pg_cfg_dir / "pg_ident.conf").write_text(
                f"# Map X.509 client cert CN to exact PostgreSQL roles\n{ident_lines}\n",
                encoding="utf-8",
            )
            rendered_configs.extend([
                f"postgres-{pg_name}/postgresql.conf",
                f"postgres-{pg_name}/pg_hba.conf",
                f"postgres-{pg_name}/pg_ident.conf",
            ])

            # Render per-service provisioning SQL for explicit `make provision`
            if "security" in users:
                (pg_cfg_dir / "provision-security.sql").write_text(
                    (templates / "postgres/security-init-keycloak.sql").read_text(encoding="utf-8"),
                    encoding="utf-8",
                )
                rendered_configs.append(f"postgres-{pg_name}/provision-security.sql")
            if "core" in users:
                sc = cfg.services["core"]
                (pg_cfg_dir / "provision-core.sql").write_text(
                    _apply_tokens(
                        (templates / "postgres/core-provision.sql.tmpl").read_text(encoding="utf-8"),
                        {
                            "PG_VERSION": ver,
                            "DATABASE": sc["database"],
                            "MIGRATOR_USER": sc["migrator_user"],
                            "RUNTIME_USER": sc["runtime_user"],
                        },
                    ),
                    encoding="utf-8",
                )
                rendered_configs.append(f"postgres-{pg_name}/provision-core.sql")
            if "backend" in users:
                sb = cfg.services["backend"]
                (pg_cfg_dir / "provision-backend.sql").write_text(
                    _apply_tokens(
                        (templates / "postgres/backend-provision.sql.tmpl").read_text(encoding="utf-8"),
                        {
                            "PG_VERSION": ver,
                            "DATABASE": sb["database"],
                            "SCHEMA": sb["schema"],
                            "MIGRATOR_USER": sb["migrator_user"],
                            "RUNTIME_USER": sb["runtime_user"],
                        },
                    ),
                    encoding="utf-8",
                )
                rendered_configs.append(f"postgres-{pg_name}/provision-backend.sql")

        # Named persistent volume OR tmpfs
        if inst["storage"] == "persistent":
            vol_file = unit_dir / f"{unit_base}.volume"
            vol_file.write_text(
                f"[Unit]\nDescription=Booeluo PostgreSQL {ver} data ({pg_name})\n\n"
                f"[Volume]\nLabel=io.booeluo.platform={pname}\nLabel=io.booeluo.instance={pg_name}\n",
                encoding="utf-8",
            )
            rendered_units.append(vol_file.name)
            data_mount = f"Volume={unit_base}.volume:{data_target}:rw{z_shared}\n"
        else:
            data_mount = f"Tmpfs={data_target}:rw,nosuid,nodev,size=512m,mode=0700\n"

        init_mount = (
            f"Volume={pg_cfg_dir}/10-init-security.sql:/docker-entrypoint-initdb.d/10-init-security.sql:ro{z_priv}\n"
            if (ver == "17" and users == ["security"])
            else ""
        )

        extra_rt = ""
        if ver == "18" and "core" in users and "backend" in users:
            # Shared PG18 needs /run/tls AND /run/core config compatibility
            extra_rt = f"Volume={rt_dir}:/run/core:ro{z_priv}\n"

        cont_file = unit_dir / f"{unit_base}.container"
        cont_file.write_text(
            f"[Quadlet]\nDefaultDependencies=false\n\n"
            f"[Unit]\n"
            f"Description=Booeluo Managed PostgreSQL {ver} ({pg_name})\n"
            f"Wants={net_name}-network.service\n"
            f"After={net_name}-network.service\n\n"
            f"[Container]\n"
            f"ContainerName={unit_base}\n"
            f"Image={img}\n"
            f"Pull=never\n"
            f"LogDriver=journald\n"
            f"Label=io.booeluo.platform={pname}\n"
            f"Label=io.booeluo.role=postgres\n"
            f"Label=io.booeluo.instance={pg_name}\n"
            f"Network={net_name}.network\n"
            f"PublishPort=127.0.0.1:{inst['port']}:5432\n"
            f"User=999:999\n"
            f"UserNS=keep-id:uid=999,gid=999\n"
            f"ReadOnly=true\n"
            f"Tmpfs=/tmp:rw,nosuid,nodev,noexec,mode=1777,size=64m\n"
            f"Tmpfs=/dev/shm:rw,nosuid,nodev,noexec,mode=1777,size=256m\n"
            f"{tmpfs_run}"
            f"DropCapability=ALL\n"
            f"NoNewPrivileges=true\n"
            f"{pw_env}"
            f'Environment="POSTGRES_INITDB_ARGS=--auth-local=peer --auth-host=scram-sha-256"\n'
            f"Volume={rt_mount}\n"
            f"{extra_rt}"
            f"Volume={pg_cfg_dir}:/run/config:ro{z_priv}\n"
            f"{init_mount}"
            f"{data_mount}"
            f"Exec={exec_args}\n"
            f"PodmanArgs=--network-alias={alias} --read-only-tmpfs=false "
            f"--stop-timeout=30 --stop-signal=SIGINT --ulimit=core=0:0 "
            f"--pids-limit={inst['pids_limit']} --memory={inst['memory']} --memory-swap={inst['memory']} --cpus={inst['cpus']}\n\n"
            f"[Service]\nRestart=on-failure\nRestartSec=5\nTimeoutStartSec=60\n\n"
            f"[Install]\nWantedBy=default.target\n",
            encoding="utf-8",
        )
        rendered_units.append(cont_file.name)

    # Managed NATS JetStream instances
    for nats_name, inst in cfg.managed_nats().items():
        img = cfg.lock.infra_ref(inst["image_ref"])
        alias = inst["alias"]
        unit_base = f"{pname}-nats-{nats_name}"
        nt_cfg_dir = cfg_dir / f"nats-{nats_name}"
        nt_cfg_dir.mkdir(parents=True, exist_ok=True)
        rt_dir = cfg.paths.runtime_dir / f"nats-{nats_name}"

        nats_conf = _apply_tokens(
            (templates / "nats/nats-server.conf.tmpl").read_text(encoding="utf-8"),
            {
                "SERVER_NAME": f"{pname}-nats-{nats_name}",
                "MAX_MEMORY_STORE": inst["max_memory_store"],
                "MAX_FILE_STORE": inst["max_file_store"],
                "ORG": inst["organization"],
            },
        )
        (nt_cfg_dir / "nats-server.conf").write_text(nats_conf, encoding="utf-8")
        nats_wrapper = nt_cfg_dir / "start-nats.sh"
        nats_wrapper.write_text(
            "#!/bin/sh\n"
            "set -eu\n"
            "NATS_JETSTREAM_KEY=\"$(cat /run/secrets/nats/jetstream.key)\"\n"
            "export NATS_JETSTREAM_KEY\n"
            "exec nats-server -c /etc/nats/nats-server.conf\n",
            encoding="utf-8",
            newline="\n",
        )
        os.chmod(nats_wrapper, 0o755)
        rendered_configs.extend([f"nats-{nats_name}/nats-server.conf", f"nats-{nats_name}/start-nats.sh"])

        vol_file = unit_dir / f"{unit_base}.volume"
        vol_file.write_text(
            f"[Unit]\nDescription=Booeluo NATS JetStream data ({nats_name})\n\n"
            f"[Volume]\nLabel=io.booeluo.platform={pname}\nLabel=io.booeluo.instance={nats_name}\n",
            encoding="utf-8",
        )
        rendered_units.append(vol_file.name)

        cont_file = unit_dir / f"{unit_base}.container"
        cont_file.write_text(
            f"[Quadlet]\nDefaultDependencies=false\n\n"
            f"[Unit]\n"
            f"Description=Booeluo Managed NATS JetStream 2.15.3 ({nats_name})\n"
            f"Wants={net_name}-network.service\n"
            f"After={net_name}-network.service\n\n"
            f"[Container]\n"
            f"ContainerName={unit_base}\n"
            f"Image={img}\n"
            f"Pull=never\n"
            f"LogDriver=journald\n"
            f"Label=io.booeluo.platform={pname}\n"
            f"Label=io.booeluo.role=nats\n"
            f"Label=io.booeluo.instance={nats_name}\n"
            f"Network={net_name}.network\n"
            f"PublishPort=127.0.0.1:{inst['port']}:4222\n"
            f"PublishPort=127.0.0.1:{inst['monitor_port']}:8222\n"
            f"User=1000:1000\n"
            f"UserNS=keep-id:uid=1000,gid=1000\n"
            f"ReadOnly=true\n"
            f"Tmpfs=/tmp:rw,nosuid,nodev,noexec,mode=1777,size=32m\n"
            f"DropCapability=ALL\n"
            f"NoNewPrivileges=true\n"
            f"Volume={nt_cfg_dir}/nats-server.conf:/etc/nats/nats-server.conf:ro{z_priv}\n"
            f"Volume={nt_cfg_dir}/start-nats.sh:/etc/nats/start-nats.sh:ro{z_priv}\n"
            f"Volume={rt_dir}:/run/secrets/nats:ro{z_shared}\n"
            f"Volume={unit_base}.volume:/data/jetstream:rw{z_priv}\n"
            f"Exec=-c /etc/nats/nats-server.conf\n"
            f"PodmanArgs=--network-alias={alias} --entrypoint=nats-server --read-only-tmpfs=false "
            f"--stop-timeout=30 --ulimit=core=0:0 "
            f"--pids-limit={inst['pids_limit']} --memory={inst['memory']} --memory-swap={inst['memory']} --cpus={inst['cpus']}\n\n"
            f"[Service]\n"
            f"# Load JetStream AES key from file outside systemd env (never in unit literal)\n"
            f"Environment=NATS_JETSTREAM_KEY=\n"
            f"Restart=on-failure\nRestartSec=5\nTimeoutStartSec=60\n\n"
            f"[Install]\nWantedBy=default.target\n",
            encoding="utf-8",
        )
        # Note: inject key via ExecStartPre/wrapper script or container entrypoint reading file
        # Replace container Exec line cleanly so key is read from /run/secrets/nats/jetstream.key (never in unit file!)
        txt = cont_file.read_text(encoding="utf-8")
        txt = txt.replace(
            "Environment=NATS_JETSTREAM_KEY=\n",
            "",
        ).replace(
            "Exec=-c /etc/nats/nats-server.conf\n",
            "Exec=/etc/nats/start-nats.sh\n",
        ).replace(
            "--entrypoint=nats-server",
            "--entrypoint=/bin/sh",
        )
        cont_file.write_text(txt, encoding="utf-8")
        rendered_units.append(cont_file.name)

    return {"units": rendered_units, "configs": rendered_configs}
