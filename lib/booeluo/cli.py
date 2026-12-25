"""Command-line interface for booeluo-ctl."""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

from . import __version__, lifecycle, openbao
from .pki import init_pki
from .schema import ConfigError, load_and_validate_config
from .verify import verify_rendered_dir


def _repo_root() -> Path:
    return Path(__file__).resolve().parents[2]


def _load(args: argparse.Namespace, *, allow_pending: bool = False):
    root = _repo_root()
    cfg_path = Path(args.config)
    if not cfg_path.is_absolute():
        cfg_path = Path.cwd() / cfg_path
    lock_override = Path(args.lock_file) if getattr(args, "lock_file", None) else None
    return load_and_validate_config(
        cfg_path,
        root,
        allow_pending_digests=allow_pending,
        lock_override=lock_override,
    )


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        prog="booeluo-ctl",
        description="Booeluo zero-clone Rootless Podman + Quadlet distribution orchestrator",
    )
    parser.add_argument("--version", action="version", version=f"booeluo-ctl {__version__}")
    parser.add_argument("-c", "--config", default="booeluo.yaml", help="Path to booeluo.yaml (or .json)")
    parser.add_argument("--lock-file", default=None, help="Override image lockfile path")
    parser.add_argument("--json", action="store_true", help="Emit JSON output where applicable")

    sub = parser.add_subparsers(dest="command", required=True)

    sub.add_parser("validate", help="Validate booeluo.yaml and image lockfile")
    sub.add_parser("plan", help="Show execution order, pinned images, and external exclusions")

    p_render = sub.add_parser("render", help="Render configs and Rootless Podman Quadlets + security audit")
    p_render.add_argument("--output", default=None, help="Override output directory")

    p_ver = sub.add_parser("verify", help="Run static security baseline audit on rendered directory")
    p_ver.add_argument("--dir", required=True, help="Rendered directory containing quadlet/ and configs/")
    p_ver.add_argument("--allow-non-loopback-ingress", action="store_true")

    p_pki = sub.add_parser("pki-init", help="Generate offline Root CA + leaf certs + stage runtime dirs")
    p_pki.add_argument("--force", action="store_true", help="Regenerate existing CA (DESTRUCTIVE)")

    sub.add_parser("install-quadlets", help="Copy rendered Quadlets to ~/.config/containers/systemd and daemon-reload")
    sub.add_parser("pull", help="Pull all required @sha256-pinned images via Podman")
    sub.add_parser("provision", help="Start managed DBs/NATS and apply idempotent SQL provisioning")
    sub.add_parser("migrate", help="Explicitly run one-shot schema migrations (never run by `up`)")
    sub.add_parser("up", help="Start managed services in dependency order")
    sub.add_parser("down", help="Stop managed services (preserves volumes, keys, and external infra)")
    sub.add_parser("restart", help="Restart managed services")
    sub.add_parser("status", help="Report systemd unit states and external exclusions")
    sub.add_parser("doctor", help="Check host prerequisites, PKI hygiene, ClamAV freshness, and unseal safety")

    p_bak = sub.add_parser("backup", help="Dump managed PostgreSQL instances and lockfile into tar.gz")
    p_bak.add_argument("--dest", default="backups", help="Backup output directory")

    p_bao = sub.add_parser("openbao", help="OpenBao GPG-encrypted Shamir lifecycle (or delegate)")
    p_bao.add_argument("bao_action", choices=("status", "init", "unseal"))

    p_clam = sub.add_parser("clamav-check", help="Verify offline ClamAV signatures are <= max-age-hours")
    p_clam.add_argument("--max-age-hours", type=int, default=48)

    args = parser.parse_args(argv)
    try:
        if args.command == "verify":
            errs = verify_rendered_dir(Path(args.dir), allow_non_loopback_ingress=args.allow_non_loopback_ingress)
            if errs:
                for e in errs:
                    print(f"FAIL: {e}", file=sys.stderr)
                return 1
            print("OK: all Quadlet, NATS ACL, and PostgreSQL TLS baseline checks passed")
            return 0

        allow_pending = args.command in ("validate", "doctor")
        cfg = _load(args, allow_pending=allow_pending)
        for w in cfg.warnings:
            print(f"WARNING: {w}", file=sys.stderr)

        if args.command == "validate":
            out = {"ok": True, "platform": cfg.platform["name"], "channel": cfg.lock.channel, "release": cfg.lock.release, "warnings": cfg.warnings}
            print(json.dumps(out, indent=2) if args.json else f"OK: {cfg.source_path} valid (channel={cfg.lock.channel}, release={cfg.lock.release})")
            return 0

        if args.command == "plan":
            plan = lifecycle.build_plan(cfg)
            print(json.dumps(plan, indent=2))
            return 0

        if args.command == "render":
            out_dir = Path(args.output) if args.output else None
            manifest = lifecycle.render_all(cfg, out_dir=out_dir)
            print(json.dumps(manifest, indent=2) if args.json else f"OK: rendered {len(manifest['units'])} units and {len(manifest['configs'])} configs -> {manifest['output_dir']}")
            return 0

        if args.command == "pki-init":
            res = init_pki(cfg, force=args.force)
            print(json.dumps(res, indent=2) if args.json else f"OK: issued {len(res['issued'])} certificates under {cfg.paths.pki_dir}")
            return 0

        if args.command == "install-quadlets":
            dest = lifecycle.install_quadlets(cfg)
            print(f"OK: installed Quadlets -> {dest}")
            return 0

        if args.command == "pull":
            imgs = lifecycle.pull_images(cfg)
            print(f"OK: pulled {len(imgs)} digest-pinned images")
            return 0

        if args.command == "provision":
            res = lifecycle.provision(cfg)
            print(json.dumps(res, indent=2))
            return 0

        if args.command == "migrate":
            res = lifecycle.migrate(cfg)
            print(json.dumps({"migrated": res}, indent=2))
            return 0

        if args.command == "up":
            res = lifecycle.up(cfg)
            print(json.dumps(res, indent=2))
            return 0

        if args.command == "down":
            res = lifecycle.down(cfg)
            print(json.dumps(res, indent=2))
            return 0

        if args.command == "restart":
            res = lifecycle.restart(cfg)
            print(json.dumps(res, indent=2))
            return 0

        if args.command == "status":
            res = lifecycle.status(cfg)
            print(json.dumps(res, indent=2))
            return 0

        if args.command == "doctor":
            res = lifecycle.doctor(cfg)
            print(json.dumps(res, indent=2))
            return 0 if res["ok"] else 1

        if args.command == "backup":
            arch = lifecycle.backup(cfg, Path(args.dest))
            print(f"OK: backup saved -> {arch}")
            return 0

        if args.command == "openbao":
            if args.bao_action == "status":
                print(json.dumps(openbao.status(cfg), indent=2))
            elif args.bao_action == "init":
                print(json.dumps(openbao.init_and_bootstrap(cfg), indent=2))
            else:
                print(json.dumps(openbao.unseal(cfg), indent=2))
            return 0

        if args.command == "clamav-check":
            res = lifecycle.check_clamav_freshness(cfg, max_age_hours=args.max_age_hours)
            print(json.dumps(res, indent=2))
            return 0 if res["ok"] else 1

    except (ConfigError, RuntimeError, ValueError, FileNotFoundError) as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1
    return 0
