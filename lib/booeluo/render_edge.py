"""Optional branches, both off by default: cloudflared and the Kuma skeleton."""

from __future__ import annotations

from pathlib import Path

from .schema import LoadedConfig
from .units import Output, apply_tokens, container_unit, networks

UNQUALIFIED = "# STATUS: UNQUALIFIED - DO NOT USE IN PRODUCTION"


def render_cloudflared(cfg: LoadedConfig, out_dir: Path) -> dict[str, list[str]]:
    out = Output(out_dir)
    conf = cfg.edge["cloudflared"]
    if conf["enabled"]:
        name = f"{cfg.platform['name']}-cloudflared"
        out.unit(f"{name}.container", container_unit(
            cfg, name,
            description="Booeluo Cloudflare Tunnel connector", image=cfg.resolved_ref("cloudflared"), service="cloudflared",
            nets=networks(cfg, "cloudflared"), after=[f"{cfg.platform['name']}-caddy.service"],
            memory="128m", pids=64, cpus=1,
            body=[
                "Tmpfs=/tmp:rw,nosuid,nodev,noexec,size=16m,mode=1777",
                # A file, because `podman inspect` shows arguments and environment variables.
                f"Volume={cfg.paths.runtime_dir}/cloudflared:/run/cloudflared:ro{cfg.label_flag()}",
                "Exec=tunnel --no-autoupdate run --token-file /run/cloudflared/token",
            ],
        ))
    return out.result()


def render_mesh(cfg: LoadedConfig, out_dir: Path) -> dict[str, list[str]]:
    out = Output(out_dir)
    mesh = cfg.mesh
    if mesh["enabled"]:
        name = f"{cfg.platform['name']}-kuma-dp"
        priv = cfg.label_flag()
        dataplane = out.config("mesh/dataplane.yaml", apply_tokens(
            (cfg.repo_root / "templates/mesh/kuma/dataplane.yaml.tmpl").read_text(encoding="utf-8"),
            {"NAME": name, "ZONE": str(mesh["zone"])}))
        out.unit(f"{name}.container", container_unit(
            cfg, name, header=UNQUALIFIED,
            description="Booeluo Kuma data plane (UNQUALIFIED)", image=cfg.resolved_ref("kuma-dp"), service="kuma-dp",
            nets=networks(cfg, "kuma-dp"), alias="booeluo-kuma-dp", memory="256m", pids=128, cpus=1,
            body=[
                "Tmpfs=/tmp:rw,nosuid,nodev,noexec,size=32m,mode=1777",
                f"Volume={dataplane}:/etc/kuma/dataplane.yaml:ro{priv}",
                f"Volume={cfg.paths.runtime_dir}/kuma:/run/kuma:ro{priv}",
                f"Exec=run --cp-address={mesh['control_plane_url']} --dataplane-token-file=/run/kuma/token "
                "--dataplane-file=/etc/kuma/dataplane.yaml",
            ],
        ))
    return out.result()
