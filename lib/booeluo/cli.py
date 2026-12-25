"""Command-line interface of booeluo-ctl."""

from __future__ import annotations

import argparse
import json
import os
import sys
from pathlib import Path
from typing import Any

from . import __version__, lifecycle, security
from .pki import init_pki
from .schema import load_and_validate_config
from .verify import verify_rendered_dir

COMMANDS = {
    "validate": "check the configuration and the image lockfile",
    "preflight": "check what the operator must supply before an installation",
    "install": "first installation: pull, render, install, provision, migrate, up, doctor",
    "plan": "show units, images and excluded external instances",
    "pull": "pull every image by digest",
    "install-quadlets": "copy rendered units to the systemd user directory",
    "stage": "write certificates and secrets to the runtime directory",
    "provision": "start managed databases and NATS, apply roles and databases",
    "migrate": "run one-shot schema migrations",
    "up": "start everything in dependency order",
    "down": "stop everything; data and keys stay",
    "restart": "down, then up",
    "status": "report unit and Security state",
    "doctor": "check host, permissions, units and configuration",
}


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(prog="booeluo-ctl", description="Booeluo on rootless Podman and Quadlet")
    parser.add_argument("--version", action="version", version=f"booeluo-ctl {__version__}")
    parser.add_argument("-c", "--config", default="booeluo.yaml", help="configuration file")
    parser.add_argument("--lock-file", default=None, help="use another image lockfile")
    sub = parser.add_subparsers(dest="command", required=True)
    for name, text in COMMANDS.items():
        sub.add_parser(name, help=text)
    render = sub.add_parser("render", help="write units and configuration, then audit them")
    render.add_argument("--output", default=None)
    verify = sub.add_parser("verify", help="audit a rendered directory")
    verify.add_argument("--dir", required=True)
    verify.add_argument("--allow-non-loopback-ingress", action="store_true")
    pki = sub.add_parser("pki-init", help="create the bootstrap CA and missing certificates")
    pki.add_argument("--force", action="store_true", help="replace the CA: every certificate changes")
    backup = sub.add_parser("backup", help="dump managed databases")
    backup.add_argument("--dest", default="backups")
    delegated = sub.add_parser("security", help="pass one action to booeluo-security")
    delegated.add_argument("action", choices=("status", "unseal", "logs"))
    clamav = sub.add_parser("clamav-check", help="check the age of the ClamAV signatures")
    clamav.add_argument("--max-age-hours", type=int, default=48)
    sub.add_parser("clamav-update", help="download the ClamAV signatures")
    args = parser.parse_args(argv)

    os.umask(0o077)

    def show(value: Any) -> int:
        print(json.dumps(value, indent=2))
        return 0

    try:
        if args.command == "verify":
            errors = verify_rendered_dir(Path(args.dir), allow_non_loopback_ingress=args.allow_non_loopback_ingress)
            for error in errors:
                print(f"FAIL: {error}", file=sys.stderr)
            if not errors:
                print(f"OK: {args.dir} passes the security audit")
            return 1 if errors else 0

        cfg = load_and_validate_config(
            Path(args.config).absolute(), Path(__file__).resolve().parents[2],
            allow_pending_digests=args.command == "validate",
            lock_override=Path(args.lock_file).absolute() if args.lock_file else None,
        )
        for warning in cfg.warnings:
            print(f"WARNING: {warning}", file=sys.stderr)

        match args.command:
            case "validate":
                print(f"OK: {cfg.source_path} ({cfg.lock.channel} {cfg.lock.release})")
            case "preflight":
                problems = lifecycle.preflight(cfg)
                for problem in problems:
                    print(f"MISSING: {problem}", file=sys.stderr)
                if problems:
                    return 1
                print("OK: ready to install")
            case "install":
                return show(lifecycle.install(cfg))
            case "plan":
                return show(lifecycle.build_plan(cfg))
            case "render":
                manifest = lifecycle.render_all(cfg, Path(args.output) if args.output else None)
                print(f"OK: {len(manifest['units'])} units, {len(manifest['configs'])} files in {manifest['output_dir']}; audit passed")
            case "pki-init":
                result = init_pki(cfg, force=args.force)
                print(f"OK: {len(result['issued'])} issued, {len(result['reused'])} kept in {cfg.paths.pki_dir}")
            case "stage":
                lifecycle.stage_all(cfg)
                print(f"OK: staged {cfg.paths.runtime_dir}")
            case "install-quadlets":
                print(f"OK: installed {lifecycle.install_quadlets(cfg)}")
            case "pull":
                print(f"OK: {len(lifecycle.pull_images(cfg))} images present")
            case "provision":
                return show({"provisioned": lifecycle.provision(cfg)})
            case "migrate":
                lifecycle.stage_all(cfg)
                return show({"migrated": lifecycle.migrate(cfg)})
            case "up":
                return show(lifecycle.up(cfg))
            case "down":
                return show(lifecycle.down(cfg))
            case "restart":
                return show(lifecycle.restart(cfg))
            case "status":
                result = lifecycle.status(cfg)
                show(result)
                return 0 if result["ready"] else 1
            case "doctor":
                result = lifecycle.doctor(cfg)
                show(result)
                return 0 if result["ok"] else 1
            case "backup":
                print(f"OK: {lifecycle.backup(cfg, Path(args.dest))}")
            case "security":
                if not cfg.delegated_security:
                    raise RuntimeError("services.security.mode is not delegated")
                return security.lifecycle(cfg, args.action).returncode
            case "clamav-update":
                lifecycle.update_clamav(cfg)
                print(f"OK: signatures are in {cfg.paths.clamav_signatures_dir}")
            case "clamav-check":
                result = lifecycle.check_clamav_freshness(cfg, args.max_age_hours)
                show(result)
                return 0 if result["ok"] else 1
    except (RuntimeError, ValueError, OSError) as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1
    return 0
