"""Render platform Main Caddyfile and Quadlet unit (single HTTPS entrypoint)."""

from __future__ import annotations

from pathlib import Path
from urllib.parse import urlparse

from .schema import LoadedConfig


def _apply_tokens(template: str, tokens: dict[str, str]) -> str:
    out = template
    for k, v in tokens.items():
        out = out.replace(f"@{k}@", v)
    return out


def render_ingress(cfg: LoadedConfig, out_dir: Path) -> dict[str, list[str]]:
    if not cfg.ingress["enabled"]:
        return {"units": [], "configs": []}
    unit_dir = out_dir / "quadlet"
    cfg_dir = out_dir / "configs/caddy"
    cfg_dir.mkdir(parents=True, exist_ok=True)

    pname = cfg.platform["name"]
    net_name = cfg.platform["network_name"]
    ing = cfg.ingress
    sec = cfg.services["security"]
    z_priv = cfg.label_flag(shared=False)
    z_shared = cfg.label_flag(shared=True)

    u = urlparse(ing["public_origin"])
    host = u.hostname or "127.0.0.1"
    if ing["tls_mode"] == "acme":
        site_addr = f"https://{host}:{ing['https_port']}"
        global_tls = f"\temail {ing['tls_email']}"
        site_tls = ""
    else:
        # Use port-only address so IP-literal clients without SNI match the explicit cert.
        site_addr = f"https://:{ing['https_port']}"
        global_tls = "\tauto_https off"
        site_tls = "\ttls /run/caddy-tls/server.crt /run/caddy-tls/server.key"

    if ing["publish_root_ca"]:
        root_ca_block = (
            "\thandle /ca.crt {\n"
            "\t\troot * /run/caddy-public\n"
            "\t\theader Content-Type application/x-pem-file\n"
            "\t\theader Cache-Control no-store\n"
            "\t\tfile_server\n"
            "\t}\n"
        )
    else:
        root_ca_block = ""

    extra_form_action = ""
    if ing["oidc_proxy"] and sec["enabled"]:
        oidc_proxy_block = (
            "\t@oidc path /realms/* /resources/*\n"
            "\thandle @oidc {\n"
            f"\t\treverse_proxy https://{sec['keycloak_alias']}:8443 {{\n"
            "\t\t\theader_up Host {http.request.hostport}\n"
            "\t\t\theader_up X-Forwarded-Proto https\n"
            "\t\t\ttransport http {\n"
            "\t\t\t\ttls_trust_pool file /run/caddy-public/ca.crt\n"
            "\t\t\t}\n"
            "\t\t}\n"
            "\t}\n"
        )
    else:
        oidc_proxy_block = ""
        if sec["enabled"]:
            extra_form_action = f" {sec['keycloak_public_url']}"

    caddyfile = _apply_tokens(
        (cfg.repo_root / "templates/caddy/Caddyfile.tmpl").read_text(encoding="utf-8"),
        {
            "CADDY_GLOBAL_TLS": global_tls,
            "CADDY_SITE_ADDRESS": site_addr,
            "CADDY_SITE_TLS": site_tls,
            "CSP_EXTRA_FORM_ACTION": extra_form_action,
            "ROOT_CA_BLOCK": root_ca_block,
            "OIDC_PROXY_BLOCK": oidc_proxy_block,
        },
    )
    (cfg_dir / "Caddyfile").write_text(caddyfile, encoding="utf-8")

    # Separate public CA cert directory vs private TLS cert/key
    rt_ing = cfg.paths.runtime_dir / "ingress"
    rt_fe_sock = cfg.paths.runtime_dir / "frontend/socket"

    vol_lines = [
        f"Volume={cfg_dir}/Caddyfile:/etc/caddy/Caddyfile:ro{z_priv}",
        f"Volume={rt_ing}/ca.crt:/run/caddy-public/ca.crt:ro{z_shared}",
    ]
    if cfg.services["frontend"]["enabled"] and cfg.services["frontend"]["listen_mode"] == "socket":
        vol_lines.append(f"Volume={rt_fe_sock}:/run/booeluo-gateway:rw{z_shared}")
    if ing["tls_mode"] in ("internal_ca", "manual"):
        vol_lines.append(f"Volume={rt_ing}/server.crt:/run/caddy-tls/server.crt:ro{z_priv}")
        vol_lines.append(f"Volume={rt_ing}/server.key:/run/caddy-tls/server.key:ro{z_priv}")
    if ing["tls_mode"] == "acme":
        vol_file = unit_dir / f"{pname}-caddy-data.volume"
        vol_file.write_text(
            f"[Unit]\nDescription=Booeluo Main Caddy ACME storage\n\n[Volume]\nLabel=io.booeluo.platform={pname}\n",
            encoding="utf-8",
        )
        vol_lines.append(f"Volume={vol_file.name}:/data:rw{z_priv}")
        extra_units = [vol_file.name]
    else:
        extra_units = []
    data_tmpfs = "Tmpfs=/data:rw,nosuid,nodev,noexec,size=16m,mode=1777\n" if ing["tls_mode"] != "acme" else ""

    after_fe = f"Wants={pname}-frontend.service\nAfter={pname}-frontend.service\n" if cfg.services["frontend"]["enabled"] else ""
    ufile = unit_dir / f"{pname}-caddy.container"
    ufile.write_text(
        f"[Quadlet]\nDefaultDependencies=false\n\n"
        f"[Unit]\n"
        f"Description=Booeluo Main Caddy Ingress (single HTTPS entrypoint)\n"
        f"{after_fe}\n"
        f"[Container]\n"
        f"ContainerName={pname}-caddy\n"
        f"Image={cfg.lock.infra_ref('caddy')}\n"
        f"Pull=never\n"
        f"LogDriver=journald\n"
        f"Label=io.booeluo.platform={pname}\n"
        f"Label=io.booeluo.service=ingress\n"
        f"Network={net_name}.network\n"
        f"PublishPort={ing['bind_host']}:{ing['https_port']}:{ing['https_port']}\n"
        f"User=1000:1000\n"
        f"UserNS=keep-id:uid=1000,gid=1000\n"
        f"ReadOnly=true\n"
        f"Tmpfs=/tmp:rw,nosuid,nodev,noexec,size=32m,mode=1777\n"
        f"Tmpfs=/config:rw,nosuid,nodev,noexec,size=16m,mode=1777\n"
        f"{data_tmpfs}"
        f"DropCapability=ALL\n"
        f"NoNewPrivileges=true\n"
        + "\n".join(vol_lines) + "\n"
        f"Exec=caddy run --config /etc/caddy/Caddyfile --adapter caddyfile\n"
        f"PodmanArgs=--network-alias=booeluo-ingress --read-only-tmpfs=false "
        f"--pids-limit=64 --memory=256m --memory-swap=256m --cpus=1 --ulimit=core=0:0\n\n"
        f"[Service]\nRestart=on-failure\nRestartSec=5\nTimeoutStartSec=45\n\n"
        f"[Install]\nWantedBy=default.target\n",
        encoding="utf-8",
    )
    return {"units": [*extra_units, ufile.name], "configs": ["caddy/Caddyfile"]}
