"""Render the platform's only Caddy: http, internal_ca, manual or cf_dns."""

from __future__ import annotations

from pathlib import Path
from urllib.parse import urlparse

from .schema import LoadedConfig
from .units import Output, apply_tokens, container_unit, networks, volume_unit

IDLE = '\trespond "Booeluo ingress is idle" 503'


def _oidc_block(cfg: LoadedConfig) -> str:
    alias = cfg.services["security"]["keycloak_alias"]
    return (
        "\thandle @oidc {\n"
        f"\t\treverse_proxy https://{alias}:8443 {{\n"
        "\t\t\theader_up Host {http.request.hostport}\n"
        "\t\t\ttransport http {\n"
        "\t\t\t\ttls_trust_pool file /run/caddy-trust/ca.crt\n"
        f"\t\t\t\ttls_server_name {alias}\n"
        "\t\t\t}\n\t\t}\n\t}\n"
    )


def _site_body(cfg: LoadedConfig) -> str:
    ing, security = cfg.ingress, cfg.services["security"]
    forwarded = ["header_up -Forwarded"]
    if not ing["cloudflare"]["behind_proxy"]:
        # With trusted_proxies Caddy itself drops values from untrusted peers.
        forwarded += ["header_up -X-Forwarded-For", "header_up -X-Forwarded-Host"]
    forwarded.append(f"header_up X-Forwarded-Proto {urlparse(ing['public_origin']).scheme}")
    root_ca = (
        "\thandle /ca.crt {\n\t\troot * /run/caddy-trust\n\t\theader Content-Type application/x-pem-file\n"
        "\t\theader Cache-Control no-store\n\t\tfile_server\n\t}\n"
    )
    # Only our realm: the master realm and the admin console stay on Keycloak's loopback port.
    oidc_paths = f"/realms/{security['keycloak_realm']}/* /resources/*"
    form_action = "" if ing["oidc_proxy"] or not security["enabled"] else f" {security['keycloak_url']}"
    return apply_tokens((cfg.repo_root / "templates/caddy/site.tmpl").read_text(encoding="utf-8"), {
        # Keycloak sends its own headers; ours would break its login pages.
        "HEADER_MATCHER": "@app " if ing["oidc_proxy"] else "",
        "OIDC_MATCHERS": (
            f"\t@oidc path {oidc_paths}\n\t@app not path {oidc_paths}\n" if ing["oidc_proxy"] else ""
        ),
        "CSP_EXTRA_FORM_ACTION": form_action,
        "ROOT_CA_BLOCK": root_ca if ing["publish_root_ca"] else "",
        "OIDC_PROXY_BLOCK": _oidc_block(cfg) if ing["oidc_proxy"] else "",
        "FORWARDED_HEADERS": "\n".join("\t\t\t" + line for line in forwarded),
    }).rstrip("\n")


def render_ingress(cfg: LoadedConfig, out_dir: Path) -> dict[str, list[str]]:
    out = Output(out_dir)
    ing = cfg.ingress
    if not ing["enabled"]:
        return out.result()
    pname, mode = cfg.platform["name"], ing["tls_mode"]
    priv, shared = cfg.label_flag(), cfg.label_flag(shared=True)
    port = ing["http_port"] if mode == "http" else ing["https_port"]

    snippet, site_tls, auto = "", "", "off"
    # A port-only address also matches clients that dial an IP literal and send no SNI.
    address = f"{'http' if mode == 'http' else 'https'}://:{port}"
    if mode in ("internal_ca", "manual"):
        site_tls = "\ttls /run/caddy-tls/server.crt /run/caddy-tls/server.key"
    elif mode == "cf_dns":
        auto = "disable_redirects"
        address = f"https://{urlparse(ing['public_origin']).hostname}:{port}"
        snippet = "(cf_tls) {\n\ttls {\n\t\tdns cloudflare {file./run/caddy-dns/token}\n\t}\n}\n"
        site_tls = "\timport cf_tls"
    trusted = ing["cloudflare"]["trusted_proxies"]
    caddyfile = apply_tokens((cfg.repo_root / "templates/caddy/Caddyfile.tmpl").read_text(encoding="utf-8"), {
        "AUTO_HTTPS": auto,
        "TRUSTED_PROXIES": "\t\ttrusted_proxies static " + " ".join(map(str, trusted)) if trusted else "",
        "CF_SNIPPET": snippet,
        "SITE_ADDRESS": address,
        "SITE_TLS": site_tls,
        "SITE_BODY": _site_body(cfg) if cfg.gateway else IDLE,
    })
    caddyfile = "\n".join(line for line in caddyfile.splitlines() if line.strip()) + "\n"
    path = out.config("caddy/Caddyfile", caddyfile)

    rt = cfg.paths.runtime_dir / "ingress"
    body = [
        f"PublishPort={'[' + ing['bind_host'] + ']' if ':' in ing['bind_host'] else ing['bind_host']}:{port}:{port}",
        "Tmpfs=/tmp:rw,nosuid,nodev,noexec,size=32m,mode=1777",
        "Tmpfs=/config:rw,nosuid,nodev,noexec,size=16m,mode=1777",
        f"Volume={path}:/etc/caddy/Caddyfile:ro{priv}",
    ]
    if ing["oidc_proxy"] or ing["publish_root_ca"]:
        body.append(f"Volume={rt}/trust:/run/caddy-trust:ro{priv}")
    if cfg.gateway:
        body.append(f"Volume={cfg.paths.runtime_dir}/frontend/socket:/run/booeluo-gateway:rw{shared}")
    if mode in ("internal_ca", "manual"):
        body.append(f"Volume={rt}/tls:/run/caddy-tls:ro{priv}")
    if mode == "cf_dns":
        volume = f"{pname}-caddy-data"
        out.unit(f"{volume}.volume", volume_unit(cfg, volume, "Booeluo Caddy certificates (keep: ACME rate limits)"))
        body += [f"Volume={volume}.volume:/data:rw,U", f"Volume={rt}/dns:/run/caddy-dns:ro{priv}"]
    else:
        body.append("Tmpfs=/data:rw,nosuid,nodev,noexec,size=16m,mode=1777")
    body.append("Exec=caddy run --config /etc/caddy/Caddyfile --adapter caddyfile")

    out.unit(f"{pname}-caddy.container", container_unit(
        cfg, f"{pname}-caddy",
        description=f"Booeluo Caddy ingress ({mode})",
        image=ing["caddy_image_override"] or cfg.lock.infra_ref("caddy"), service="ingress",
        nets=networks(cfg, "caddy"), after=[f"{pname}-frontend.service"] if cfg.gateway else [],
        alias="booeluo-ingress", memory="256m", pids=64, cpus=1, body=body,
    ))
    return out.result()
