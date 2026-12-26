"""Render networks, managed PostgreSQL and managed NATS JetStream.

External instances get no unit of any kind.
"""

from __future__ import annotations

from pathlib import Path

from .schema import LoadedConfig
from .units import Output, apply_tokens, container_unit, egress_network, network_unit, volume_unit

PG_DATA = {"17": "/var/lib/postgresql/data", "18": "/var/lib/postgresql/18/docker"}
PG_MOUNT = {"17": "/var/lib/postgresql/data", "18": "/var/lib/postgresql"}


def pg_clients(cfg: LoadedConfig, pg_name: str) -> list[tuple[str, str, list[str]]]:
    """(service, database, roles) for every enabled service on this instance."""
    out = []
    for svc in ("security", "core", "backend"):
        sc = cfg.services[svc]
        if sc["enabled"] and sc["postgres_instance"] == pg_name:
            if svc == "security":
                if cfg.delegated_security:
                    out.append((svc, "keycloak", ["keycloak"]))
            else:
                out.append((svc, sc["database"], [sc["migrator_user"], sc["runtime_user"]]))
    return out


def egress_used(cfg: LoadedConfig) -> bool:
    return any((
        cfg.ingress["enabled"] and cfg.needs_egress("caddy"),
        cfg.edge["cloudflared"]["enabled"],
        cfg.mesh["enabled"],
        *(cfg.services[s]["enabled"] and cfg.needs_egress(s) for s in ("core", "backend", "frontend")),
    ))


def render_infra(cfg: LoadedConfig, out_dir: Path) -> dict[str, list[str]]:
    templates = cfg.repo_root / "templates"
    out = Output(out_dir)
    pname, net = cfg.platform["name"], cfg.platform["network_name"]
    priv = cfg.label_flag()

    out.unit(f"{net}.network", network_unit(cfg, net, internal=True))
    if egress_used(cfg):
        out.unit(f"{egress_network(cfg)}.network", network_unit(cfg, egress_network(cfg), internal=False))

    for pg_name, inst in cfg.managed_pg().items():
        clients = pg_clients(cfg, pg_name)
        if not clients:
            continue
        ver, base = inst["version"], f"{pname}-pg-{pg_name}"
        hba, ident = [], []
        for _, database, roles in clients:
            for role in roles:
                method = "cert map=booeluo" if inst["auth_mode"] == "cert" else "scram-sha-256"
                hba += [f"hostssl {database} {role} {cidr} {method}" for cidr in ("0.0.0.0/0", "::/0")]
                ident.append(f"booeluo  {role}  {role}")
        prefix = f"postgres-{pg_name}"
        out.config(f"{prefix}/postgresql.conf", apply_tokens(
            (templates / "postgres/postgresql.conf.tmpl").read_text(encoding="utf-8"), {"INSTANCE": pg_name}))
        out.config(f"{prefix}/pg_hba.conf",
                   "# TCP needs TLS and a listed role; the superuser only has the container's local socket.\n"
                   "local     all  postgres  peer\n"
                   "hostnossl all  all  all  reject\n" + "\n".join(hba) + "\n")
        out.config(f"{prefix}/pg_ident.conf",
                   "# certificate CN -> role\n" + "\n".join(ident) + "\n")
        for svc, database, roles in clients:
            tokens = {"DATABASE": database, "MIGRATOR_USER": roles[0], "RUNTIME_USER": roles[-1]}
            if svc == "backend":
                tokens["SCHEMA"] = cfg.services["backend"]["schema"]
            out.config(f"{prefix}/provision-{svc}.sql", apply_tokens(
                (templates / f"postgres/provision-{svc}.sql.tmpl").read_text(encoding="utf-8"), tokens))

        if inst["storage"] == "persistent":
            out.unit(f"{base}.volume", volume_unit(cfg, base, f"Booeluo PostgreSQL data ({pg_name})"))
            data = f"Volume={base}.volume:{PG_MOUNT[ver]}:rw,U"
        else:
            data = f"Tmpfs={PG_MOUNT[ver]}:rw,nosuid,nodev,noexec,size=512m,mode=0777"
        out.unit(f"{base}.container", container_unit(
            cfg, base,
            description=f"Booeluo PostgreSQL {ver} ({pg_name})",
            image=cfg.resolved_ref(f"postgres-{pg_name}"), service="postgres",
            labels=["io.booeluo.role=postgres", f"io.booeluo.instance={pg_name}"],
            uid=999, nets=[net], alias=inst["alias"],
            memory=inst["memory"], pids=inst["pids_limit"], cpus=inst["cpus"],
            args="--stop-timeout=30 --stop-signal=SIGINT",
            body=[
                f"PublishPort=127.0.0.1:{inst['port']}:5432",
                "Tmpfs=/tmp:rw,nosuid,nodev,noexec,mode=1777,size=64m",
                "Tmpfs=/dev/shm:rw,nosuid,nodev,noexec,mode=1777,size=256m",
                "Tmpfs=/var/run/postgresql:rw,nosuid,nodev,noexec,mode=1777,size=16m",
                "Environment=POSTGRES_PASSWORD_FILE=/run/tls/bootstrap-password",
                'Environment="POSTGRES_INITDB_ARGS=--auth-local=peer --auth-host=scram-sha-256"',
                f"Volume={cfg.paths.runtime_dir}/{prefix}:/run/tls:ro{priv}",
                f"Volume={out.configs}/{prefix}:/run/config:ro{priv}",
                data,
                f"Exec=postgres -D {PG_DATA[ver]} -c config_file=/run/config/postgresql.conf",
            ],
        ))

    for nats_name, inst in cfg.managed_nats().items():
        base, prefix = f"{pname}-nats-{nats_name}", f"nats-{nats_name}"
        out.config(f"{prefix}/nats-server.conf", apply_tokens(
            (templates / "nats/nats-server.conf.tmpl").read_text(encoding="utf-8"),
            {
                "SERVER_NAME": base, "ORG": inst["organization"],
                "MAX_MEMORY_STORE": inst["max_memory_store"], "MAX_FILE_STORE": inst["max_file_store"],
            }))
        out.config(f"{prefix}/start-nats.sh",
                   "#!/bin/sh\n# The key is read here so that it never appears in a unit file.\nset -eu\n"
                   'NATS_JETSTREAM_KEY="$(cat /run/secrets/nats/jetstream.key)"\n'
                   'test -n "$NATS_JETSTREAM_KEY"\nexport NATS_JETSTREAM_KEY\n'
                   "exec nats-server -c /etc/nats/nats-server.conf\n", 0o755)
        out.unit(f"{base}.volume", volume_unit(cfg, base, f"Booeluo JetStream data ({nats_name})"))
        out.unit(f"{base}.container", container_unit(
            cfg, base,
            description=f"Booeluo NATS JetStream ({nats_name})",
            image=cfg.resolved_ref(f"nats-{nats_name}"), service="nats",
            labels=["io.booeluo.role=nats", f"io.booeluo.instance={nats_name}"],
            nets=[net], alias=inst["alias"],
            memory=inst["memory"], pids=inst["pids_limit"], cpus=inst["cpus"],
            args="--entrypoint=/bin/sh --stop-timeout=30",
            body=[
                f"PublishPort=127.0.0.1:{inst['port']}:4222",
                "Tmpfs=/tmp:rw,nosuid,nodev,noexec,mode=1777,size=32m",
                f"Volume={out.configs}/{prefix}:/etc/nats:ro{priv}",
                f"Volume={cfg.paths.runtime_dir}/{prefix}:/run/secrets/nats:ro{priv}",
                f"Volume={base}.volume:/data/jetstream:rw,U",
                "Exec=/etc/nats/start-nats.sh",
                "HealthCmd=wget -q -O /dev/null http://127.0.0.1:8222/healthz?js-enabled-only=true",
                "HealthInterval=30s", "HealthTimeout=5s", "HealthRetries=3", "HealthStartPeriod=15s",
            ],
        ))
    return out.result()
