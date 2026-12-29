"""Command-line interface of booeluo-ctl."""

from __future__ import annotations

import argparse
import fcntl
import json
import os
import sys
from pathlib import Path
from typing import Any

from . import __version__, lifecycle, operate, security
from .pki import init_pki
from .schema import load_and_validate_config
from .verify import verify_rendered_dir

COMMANDS = {
    "install": "set up everything from nothing; safe to repeat",
    "up": "start everything in dependency order",
    "down": "stop everything; data and keys stay",
    "restart": "down, then up",
    "validate": "check the configuration",
    "preflight": "list conflicts and what the operator must supply",
    "plan": "show units, images and excluded external instances",
    "pull": "pull every image by digest",
    "install-quadlets": "copy rendered units to the systemd user directory",
    "stage": "write certificates and secrets to the runtime directory",
    "provision": "start managed databases and NATS, apply roles and databases",
    "migrate": "run one-shot schema migrations",
    "clamav-update": "download the ClamAV signatures",
}
# These change the host, so only one of them may run at a time (boot also runs `up`).
EXCLUSIVE = {"install", "sync", "up", "down", "restart", "install-quadlets", "stage", "provision", "migrate",
             "pki-init", "restore", "uninstall"}


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(prog="booeluo-ctl", description="Booeluo on rootless Podman and Quadlet")
    parser.add_argument("--version", action="version", version=f"booeluo-ctl {__version__}")
    parser.add_argument("-c", "--config", default="booeluo.yaml", help="configuration file")
    parser.add_argument("--lock-file", default=None, help="optional release preset lockfile")
    sub = parser.add_subparsers(dest="command", required=True)
    for name, text in COMMANDS.items():
        p = sub.add_parser(name, help=text)
        if name == "install":
            p.add_argument("--channel", choices=("stable", "dev"), default=None,
                           help="image channel for fresh config creation only (never overrides existing config)")
    sync = sub.add_parser("sync", help="apply the current configuration and locked versions")
    sync.add_argument("--dry-run", action="store_true", help="only show what would change")
    for name, text in (("status", "report unit and Security state"), ("doctor", "check host, permissions, units and configuration")):
        sub.add_parser(name, help=text).add_argument("--json", action="store_true")
    logs = sub.add_parser("logs", help="show the log of every service whose name contains the given text")
    logs.add_argument("service")
    logs.add_argument("--follow", action="store_true")
    render = sub.add_parser("render", help="write units and configuration, then audit them")
    render.add_argument("--output", default=None)
    verify = sub.add_parser("verify", help="audit a rendered directory")
    verify.add_argument("--dir", required=True)
    verify.add_argument("--allow-non-loopback-ingress", action="store_true")
    pki = sub.add_parser("pki-init", help="create the bootstrap CA and missing certificates")
    pki.add_argument("--force", action="store_true", help="replace the CA: every certificate changes")
    backup = sub.add_parser("backup", help="dump managed databases")
    backup.add_argument("--dest", default="", help="default: <data_dir>/backups")
    restore = sub.add_parser("restore", help="replace the databases with a backup")
    restore.add_argument("archive")
    uninstall = sub.add_parser("uninstall", help="remove containers and units; data and keys stay")
    uninstall.add_argument("--purge", action="store_true", help="also delete all data and keys")
    delegated = sub.add_parser("security", help="pass one action to booeluo-security")
    delegated.add_argument("action", choices=("status", "unseal", "logs", "reconcile-workloads"))
    clamav = sub.add_parser("clamav-check", help="check the age of the ClamAV signatures")
    clamav.add_argument("--max-age-hours", type=int, default=48)
    args = parser.parse_args(argv)

    os.umask(0o077)
    repo_root = Path(__file__).resolve().parents[2]
    source = Path(args.config).absolute()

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

        if args.command == "install" and operate.create_config(source, repo_root, channel=args.channel):
            print(f"==> created {source}")
        elif args.command == "install" and args.channel:
            print(f"NOTE: {source} already exists; CHANNEL={args.channel} does not override existing configuration", file=sys.stderr)
        elif not source.is_file():
            raise RuntimeError(f"{source} does not exist; `make install` creates it")
        cfg = load_and_validate_config(
            source, repo_root,
            allow_pending_digests=args.command == "validate",
            lock_override=Path(args.lock_file).absolute() if args.lock_file else None,
        )
        for warning in cfg.warnings:
            print(f"WARNING: {warning}", file=sys.stderr)

        if args.command in EXCLUSIVE:
            cfg.paths.data_dir.mkdir(parents=True, exist_ok=True)
            guard = open(cfg.paths.data_dir / ".ctl.lock", "w", encoding="utf-8")  # held until the process ends
            try:
                fcntl.flock(guard, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                raise RuntimeError("another booeluo-ctl command is running for this platform; wait for it to finish") from None

        match args.command:
            case "install":
                operate.apply(cfg, first=True)
                result = lifecycle.status(cfg)
                print("\n" + operate.status_text(result, cfg) + "\n\n" + operate.welcome(cfg))
                return 0 if result["ready"] else 1
            case "sync":
                if args.dry_run:
                    found = operate.changes(cfg)
                    print("\n".join(found) if found else "nothing would change")
                    for problem in (blocked := operate.conflicts(cfg)):
                        print(f"CONFLICT: {problem}", file=sys.stderr)
                    return 1 if blocked else 0
                operate.apply(cfg, first=False)
                result = lifecycle.status(cfg)
                print("\n" + operate.status_text(result, cfg))
                return 0 if result["ready"] else 1
            case "restore":
                operate.confirm(cfg, f"This replaces the content of all managed databases with {args.archive}.")
                before = lifecycle.backup(cfg, cfg.paths.data_dir / "backups")
                print(f"==> saved the current content to {before}")
                lifecycle.restore(cfg, Path(args.archive).absolute())
                lifecycle.provision(cfg)
                lifecycle.migrate(cfg)
                lifecycle.up(cfg)
                operate.sync_keycloak(cfg) if cfg.delegated_security and cfg.services["frontend"]["enabled"] else None
                print("OK: restored " + args.archive)
            case "uninstall":
                print("\n".join(f"OK: {line}" for line in operate.uninstall(cfg, purge=args.purge)))
            case "logs":
                return operate.logs(cfg, args.service, follow=args.follow)
            case "validate":
                print(f"OK: {cfg.source_path} ({cfg.platform['channel']} {cfg.platform['release']})")
            case "preflight":
                problems = [*lifecycle.preflight(cfg, will_prepare=True), *operate.conflicts(cfg)]
                for problem in problems:
                    print(f"CONFLICT: {problem}", file=sys.stderr)
                if problems:
                    return 1
                print("OK: ready to install")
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
                print(f"OK: {len(lifecycle.pull_images(cfg))} images resolved and present")
            case "provision":
                return show({"provisioned": lifecycle.provision(cfg)})
            case "migrate":
                lifecycle.stage_all(cfg)
                return show({"migrated": lifecycle.migrate(cfg)})
            case "up":
                print(f"OK: {len(lifecycle.up(cfg)['started'])} units are running")
            case "down":
                print(f"OK: {len(lifecycle.down(cfg)['stopped'])} units are stopped; data and keys stay")
            case "restart":
                print(f"OK: {len(lifecycle.restart(cfg)['started'])} units are running")
            case "status":
                result = lifecycle.status(cfg)
                show(result) if args.json else print(operate.status_text(result, cfg))
                return 0 if result["ready"] else 1
            case "doctor":
                result = lifecycle.doctor(cfg)
                show(result) if args.json else print(operate.doctor_text(result))
                return 0 if result["ok"] else 1
            case "backup":
                print(f"OK: {lifecycle.backup(cfg, Path(args.dest) if args.dest else cfg.paths.data_dir / 'backups')}")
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
