"""Delegate Keycloak and OpenBao to the booeluo-security repository.

This module only prepares inputs (certificates, configuration, realm, SECURITY_CONFIG)
and calls that repository's own scripts. Unit files, OpenBao initialization, unseal
and the encrypted unseal shares stay under its control; its working tree is only read.
"""

from __future__ import annotations

import json
import os
import re
import secrets
import shlex
import subprocess
import sys
import tempfile
from pathlib import Path
from urllib.parse import urlparse

from .paths import PathError, check_private_dir, check_private_file, ensure_private_dir, expand, is_tmpfs, write_file
from .pki import export_truststore
from .schema import LoadedConfig
from .secret_store import read_secret
from .stage import Stage

FINGERPRINT_RE = re.compile(r"^(?:[A-F0-9]{40}|[A-F0-9]{64})$")
MARKER = ".booeluo-security-lifecycle"


class SecurityError(RuntimeError):
    """Raised when the delegated Security deployment cannot proceed."""


def managed_repo(cfg: LoadedConfig) -> bool:
    """With an empty repo_dir we keep our own checkout at the locked commit."""
    return not cfg.services["security"]["repo_dir"]


def repo_dir(cfg: LoadedConfig) -> Path:
    if managed_repo(cfg):
        return cfg.paths.data_dir / "security/source"
    return expand(cfg.services["security"]["repo_dir"], label="services.security.repo_dir", base=cfg.repo_root)


def managed_gpg(cfg: LoadedConfig) -> bool:
    """With empty gpg_* settings the key lives in <data_dir>/gpg and `make install` creates it."""
    sec = cfg.services["security"]
    return not (sec["gpg_home"] or sec["gpg_recipient"] or sec["gpg_passphrase_file"])


def gpg_dir(cfg: LoadedConfig) -> Path:
    return cfg.paths.data_dir / "gpg"


def unseal_shares(cfg: LoadedConfig) -> bool:
    directory = cfg.paths.data_dir / "security/openbao/unseal"
    return directory.is_dir() and any(p.name != ".lock" for p in directory.iterdir())


def _git(*args: str, cwd: Path | None = None) -> subprocess.CompletedProcess:
    return subprocess.run(["git", *(["-C", str(cwd)] if cwd else []), *args], capture_output=True, text=True, check=False)


def _locked(cfg: LoadedConfig) -> tuple[str, str]:
    """Return (git_url, commit) matching the resolved security-keycloak image provenance."""
    from .constants import STABLE_SERVICE_IMAGES
    from .images import load_deployed_resolved_images, load_resolved_state
    for source in (cfg.resolved_images, load_resolved_state(cfg), load_deployed_resolved_images(cfg)):
        res = source.get("security-keycloak")
        if res and res.source_repository and res.source_commit:
            repo = res.source_repository
            url = repo if "://" in repo else f"https://github.com/{repo}.git"
            return url, res.source_commit
    entry = cfg.lock.services["security-keycloak"] if cfg.lock is not None else STABLE_SERVICE_IMAGES["security-keycloak"]
    return f"https://github.com/{entry['repository']}.git", entry["commit"]


def ensure_source(cfg: LoadedConfig) -> bool:
    """Bring our own checkout to the locked commit. A configured repo_dir is never changed."""
    if not managed_repo(cfg):
        return False
    url, commit = _locked(cfg)
    repo = repo_dir(cfg)
    if (repo / ".git").is_dir() and _git("rev-parse", "HEAD", cwd=repo).stdout.strip() == commit:
        return False
    if not (repo / ".git").is_dir():
        ensure_private_dir(repo, "Security checkout")
        _git("init", "--quiet", cwd=repo)
    for args in (("fetch", "--quiet", "--depth=1", url, commit), ("checkout", "--quiet", "--detach", "--force", commit)):
        proc = _git(*args, cwd=repo)
        if proc.returncode:
            raise SecurityError(f"cannot get booeluo-security {commit[:12]} from {url}: {proc.stderr.strip()}")
    return True


def version_drift(cfg: LoadedConfig) -> str:
    """A warning when a configured checkout deploys something else than the locked commit."""
    repo, (_, commit) = repo_dir(cfg), _locked(cfg)
    if managed_repo(cfg) or not (repo / ".git").exists():
        return ""
    proc = _git("diff", "--quiet", commit, "--", "scripts", "deploy", "Makefile", cwd=repo)
    return "" if proc.returncode == 0 else (
        f"{repo} differs from the locked commit {commit[:12]}; update it, or leave services.security.repo_dir empty")


def _gpg_complete(cfg: LoadedConfig) -> bool:
    return (gpg_dir(cfg) / "fingerprint").is_file() and (gpg_dir(cfg) / "home").is_dir()


def _gpg_recoverable(cfg: LoadedConfig) -> bool:
    return all((gpg_dir(cfg) / name).is_file() for name in ("backup.asc", "passphrase"))


def ensure_gpg(cfg: LoadedConfig) -> bool:
    """Create the key that encrypts the unseal shares, once, with a passphrase and an export for backup.

    With only backup.asc and passphrase present, the key ring is rebuilt from them."""
    base = gpg_dir(cfg)
    if not managed_gpg(cfg) or _gpg_complete(cfg):
        return False
    recover = _gpg_recoverable(cfg)
    if unseal_shares(cfg) and not recover:
        raise SecurityError(_lost_gpg(cfg))
    home, passphrase = base / "home", base / "passphrase"
    ensure_private_dir(base, "GPG directory")
    ensure_private_dir(home, "GPG home")
    # An agent of a folder that was moved away would still answer for this path.
    subprocess.run(["gpgconf", "--homedir", str(home), "--kill", "all"], capture_output=True, check=False)
    for name in ("backup.asc", "passphrase"):
        if (base / name).exists():
            check_private_file(base / name, f"GPG {name}")
    if not passphrase.exists():
        write_file(passphrase, secrets.token_urlsafe(32) + "\n")
    gpg = ["gpg", "--homedir", str(home), "--batch", "--no-tty", "--pinentry-mode", "loopback", "--passphrase-file", str(passphrase)]

    def run(*args: str) -> str:
        proc = subprocess.run([*gpg, *args], capture_output=True, text=True, check=False)
        if proc.returncode:
            raise SecurityError(f"gpg failed: {proc.stderr.strip()}")
        return proc.stdout

    def fingerprint() -> str:
        return next((line.split(":")[9] for line in run("--with-colons", "--list-secret-keys").splitlines()
                     if line.startswith("fpr:")), "")

    if recover:
        run("--import", str(base / "backup.asc"))
    if not fingerprint():
        run("--quick-gen-key", f"booeluo {cfg.platform['name']} unseal shares", "rsa3072", "cert,sign", "never")
    key = fingerprint()
    if "ssb:" not in run("--with-colons", "--list-secret-keys", key):
        run("--quick-add-key", key, "rsa3072", "encr", "never")
    if not recover:
        write_file(base / "backup.asc", run("--armor", "--export-secret-keys", key))
    write_file(base / "fingerprint", key + "\n")  # last: marks the key as complete
    return True


def require_tmpfs(cfg: LoadedConfig) -> bool:
    return cfg.services["security"]["gpg_require_tmpfs"] and not managed_gpg(cfg)


def _lost_gpg(cfg: LoadedConfig) -> str:
    return (f"OpenBao is initialized but its GPG key is not in {gpg_dir(cfg)}. Put backup.asc and passphrase back there; "
            "a new key cannot open the existing unseal shares")


def _gpg_paths(cfg: LoadedConfig) -> tuple[Path, str, Path | None]:
    if managed_gpg(cfg):
        base = gpg_dir(cfg)
        check_private_file(base / "fingerprint", "GPG fingerprint")
        return base / "home", (base / "fingerprint").read_text(encoding="utf-8").strip(), base / "passphrase"
    sec = cfg.services["security"]
    home = cfg.host_path(sec["gpg_home"], "services.security.gpg_home")
    passphrase = sec["gpg_passphrase_file"]
    return (
        home,
        str(sec["gpg_recipient"]).replace(" ", "").upper(),
        cfg.host_path(passphrase, "services.security.gpg_passphrase_file") if passphrase else None,
    )


def preflight(cfg: LoadedConfig, *, will_prepare: bool = False) -> list[str]:
    """What stops OpenBao from being initialized or unsealed. `make install` creates what will_prepare skips."""
    if not cfg.delegated_security:
        return []
    sec = cfg.services["security"]
    problems = []
    repo = repo_dir(cfg)
    if not all((repo / "scripts" / name).is_file() for name in ("securityctl.py", "render-quadlets.py")):
        if not managed_repo(cfg):
            problems.append(f"booeluo-security not found at {repo}: clone it there, or leave services.security.repo_dir empty")
        elif not will_prepare:
            problems.append("booeluo-security is not downloaded yet; run `make install`")
    if managed_gpg(cfg):
        if not _gpg_complete(cfg):
            if unseal_shares(cfg) and not _gpg_recoverable(cfg):
                problems.append(_lost_gpg(cfg))
            elif not will_prepare:
                problems.append("there is no GPG key yet; run `make install`")
            return problems
    elif not sec["gpg_home"] or not sec["gpg_recipient"]:
        problems.append("set both services.security.gpg_home and gpg_recipient, or neither to let Booeluo manage the key")
        return problems
    home, fingerprint, passphrase = _gpg_paths(cfg)
    if not FINGERPRINT_RE.match(fingerprint):
        problems.append("services.security.gpg_recipient must be the full 40 or 64 digit key fingerprint")
        return problems
    checks = [(check_private_dir, home, "services.security.gpg_home")]
    if passphrase:
        checks.append((check_private_file, passphrase, "services.security.gpg_passphrase_file"))
    for check, path, label in checks:
        try:
            check(path, label)
        except PathError as exc:
            hint = " (tmpfs is empty after a reboot: provide it again from your key store)" if not path.exists() else ""
            problems.append(f"{exc}{hint}")
            continue
        if require_tmpfs(cfg) and not is_tmpfs(path):
            problems.append(f"{label} must be on tmpfs, for example below $XDG_RUNTIME_DIR: {path}")
    if not problems:
        listing = subprocess.run(
            ["gpg", "--homedir", str(home), "--batch", "--no-tty", "--with-colons", "--list-secret-keys", fingerprint],
            capture_output=True, text=True, check=False)
        keys = [line.split(":") for line in listing.stdout.splitlines() if line.startswith("sec:")]
        if listing.returncode or not keys:
            problems.append(f"no GPG secret key for the configured recipient in {home}")
        elif "E" not in keys[0][11]:  # upper case: capability of the whole key, expired subkeys excluded
            problems.append("the configured GPG key cannot encrypt: add an encryption subkey")
    return problems


def _realm(cfg: LoadedConfig, source: Path) -> str:
    """The reviewed realm with this platform's URLs, identity and client secret filled in."""
    realm = json.loads(source.read_text(encoding="utf-8"))
    realm["realm"] = cfg.services["security"]["keycloak_realm"]
    clients = {client["clientId"]: client for client in realm["clients"]}
    try:
        execution = clients[cfg.services["backend"]["delegation_client_id"]]
        execution["attributes"]["booeluo.execution.required.mtls.san"] = (
            cfg.services["backend"]["delegation_required_spiffe_san"])
        browser = clients[cfg.services["core"]["oidc_client_id"]]
        browser["redirectUris"] = [cfg.core_redirect_uri]
        browser["attributes"]["post.logout.redirect.uris"] = cfg.core_redirect_uri
        if cfg.services["frontend"]["enabled"]:
            frontend = clients[cfg.services["frontend"]["oidc_client_id"]]
            origin = cfg.frontend_origin
            frontend["redirectUris"] = [f"{origin}/auth/callback"]
            frontend["webOrigins"] = [origin]
            frontend["attributes"]["post.logout.redirect.uris"] = f"{origin}/posts"
            frontend["secret"] = read_secret(cfg, "frontend-oidc-client-secret")
        if "booeluo-realm-sync" in clients:
            realm_sync_secret = cfg.paths.secrets_dir / "keycloak-realm-sync-client.secret"
            if realm_sync_secret.is_file():
                clients["booeluo-realm-sync"]["secret"] = read_secret(cfg, "keycloak-realm-sync-client.secret")
    except KeyError as exc:
        raise SecurityError(f"client or attribute {exc} is not in {source}; check the services.*.oidc_client_id settings") from None
    return json.dumps(realm, indent=1) + "\n"


def _keycloak_conf(cfg: LoadedConfig) -> str:
    sec = cfg.services["security"]
    if sec["postgres_instance"]:
        host, port, _ = cfg.pg_endpoint(sec["postgres_instance"])
    else:
        host, port = "security-db", 5432
    return "\n".join([
        f"hostname={cfg.issuer.removesuffix('/realms/' + sec['keycloak_realm'])}",
        "http-enabled=false",
        "https-certificate-file=/run/security/server.crt",
        "https-certificate-key-file=/run/security/server.key",
        "https-port=8443",
        # Frontend and Backend present client certificates; Keycloak needs their CA.
        "https-trust-store-file=/run/security/workload-truststore.p12",
        f"https-trust-store-password={read_secret(cfg, 'keycloak-truststore.password')}",
        "https-trust-store-type=PKCS12",
        "db=postgres",
        "db-username=keycloak",
        f"db-url=jdbc:postgresql://{host}:{port}/keycloak?sslmode=verify-full&sslrootcert=/run/security/db-ca.crt"
        "&sslcert=/run/security/db-client.crt&sslkey=/run/security/db-client.der",
        "cache=local",
        "bootstrap-admin-username=bootstrap-admin",
        f"bootstrap-admin-password={read_secret(cfg, 'keycloak-bootstrap-admin.password')}",
        "",
    ])


def config_path(cfg: LoadedConfig) -> Path:
    return cfg.paths.runtime_dir / "security/security.env"


def stage_security(s: Stage) -> None:
    """Fill the runtime directories that booeluo-security mounts. All files are 0600."""
    cfg = s.cfg
    sec, repo, root = cfg.services["security"], repo_dir(cfg), s.rt / "security"
    pg_name = sec["postgres_instance"]

    s.pair("security/keycloak", "security/auth/server.crt", "security/auth/server.key")
    s.put("security/auth/db-ca.crt", s.ca_for(cfg.pg_instances[pg_name]) if pg_name else s.ca)
    s.put("security/auth/db-client.crt", (s.pki / "security/keycloak-db.crt").read_bytes())
    s.put("security/auth/db-client.der", (s.pki / "security/keycloak-db.der").read_bytes())
    s.put(f"security/auth/import/{sec['keycloak_realm']}-realm.json", _realm(cfg, repo / "deploy/keycloak/realm.json"))
    # PKCS#12 output is salted, so rebuild it only when the CA or its password changed.
    conf, trust, seen = _keycloak_conf(cfg), root / "auth/workload-truststore.p12", root / "auth/workload-ca.crt"
    conf_path = root / "auth/keycloak.conf"
    if not (trust.is_file() and seen.is_file() and seen.read_bytes() == s.ca
            and conf_path.is_file() and conf_path.read_text(encoding="utf-8") == conf):
        export_truststore(s.pki / "ca.crt", trust, cfg.paths.secrets_dir / "keycloak-truststore.password")
    s.put("security/auth/workload-ca.crt", s.ca)
    s.put("security/auth/keycloak.conf", conf)

    if not pg_name:
        s.pair("security/db", "security/db/server.crt", "security/db/server.key")
        s.put("security/db/client-ca.crt", s.ca)
        s.put("security/db/pg_hba.conf", (repo / "deploy/postgres/pg_hba.conf").read_bytes())
        if not (root / "db/bootstrap-password").exists():
            s.put("security/db/bootstrap-password", secrets.token_hex(24) + "\n")

    s.pair("security/openbao", "security/vault/server.crt", "security/vault/server.key")
    s.put("security/vault/transport-ca.crt", s.ca)
    s.put("security/vault/bao.hcl", (repo / "deploy/openbao/bao.hcl").read_text(encoding="utf-8")
          .replace("https://127.0.0.1:18200", sec["openbao_url"]))

    s.pair("security/operator", "security/client/operator.crt", "security/client/operator.key")
    s.put("security/client/ca.crt", s.ca)
    writer_san = f"spiffe://{cfg.pki['spiffe_trust_domain']}/workload/backend-writer"
    s.put("security/client/workloads.json", json.dumps({"workloads": [
        {
            "name": "backend-provider-reader",
            "uri_san": cfg.services["backend"]["delegation_required_spiffe_san"],
            "ca_file": str(root / "client/ca.crt"),
            "access": "read",
            "secret_paths": list(sec["provider_secret_paths"]),
        },
        {
            "name": "backend-credential-writer",
            "uri_san": writer_san,
            "ca_file": str(root / "client/ca.crt"),
            "access": "write_only",
            "secret_paths": list(sec["provider_secret_paths"]),
        },
    ]}, indent=1) + "\n")

    home, fingerprint, passphrase = _gpg_paths(cfg)
    exported = subprocess.run(["gpg", "--homedir", str(home), "--batch", "--no-tty", "--export", fingerprint],
                              capture_output=True, check=False)
    if exported.returncode or not exported.stdout:
        raise SecurityError(f"cannot export the public key of the configured GPG recipient from {home}")
    s.put("security/client/gpg-public.key", exported.stdout)

    env = {
        "SECURITY_INSTANCE": sec["instance"],
        "SECURITY_VAULT_URL": sec["openbao_url"],
        "SECURITY_VAULT_CA": root / "client/ca.crt",
        "SECURITY_VAULT_OPERATOR_CERT": root / "client/operator.crt",
        "SECURITY_VAULT_OPERATOR_KEY": root / "client/operator.key",
        "SECURITY_VAULT_WORKLOADS": root / "client/workloads.json",
        "SECURITY_UNSEAL_DIR": cfg.paths.data_dir / "security/openbao/unseal",
        "SECURITY_GPG_HOME": home,
        "SECURITY_GPG_FINGERPRINT": fingerprint,
        "SECURITY_GPG_PUBLIC_KEY": root / "client/gpg-public.key",
        "SECURITY_GPG_REQUIRE_TMPFS": "1" if require_tmpfs(cfg) else "0",
        "SECURITY_OIDC_ISSUER": cfg.issuer,
        "SECURITY_OIDC_CA": root / "client/ca.crt",
        "SECURITY_READY_TIMEOUT": "240",
    }
    if passphrase:
        env["SECURITY_GPG_PASSPHRASE_FILE"] = passphrase
    if urlparse(cfg.issuer).hostname not in ("127.0.0.1", "localhost", "::1"):
        env["SECURITY_OIDC_DISCOVERY_URL"] = f"{sec['keycloak_url']}/realms/{sec['keycloak_realm']}"
    s.put("security/security.env", "".join(f"{key}={value}\n" for key, value in env.items()))


def _environment(cfg: LoadedConfig, *, allow_reconcile: bool = True) -> dict[str, str]:
    # SECURITY_CONFIG never overrides the environment, so inherited SECURITY_* must go.
    # DOCKER_HOST is for Docker clients; Podman ignores it but booeluo-security refuses it.
    env = {k: v for k, v in os.environ.items() if not k.startswith("SECURITY_") and k != "DOCKER_HOST"}
    # No bytecode cache: we never write into the Security checkout.
    env["PYTHONDONTWRITEBYTECODE"] = "1"
    # Only the declared managed two-role provider namespace may undergo the
    # recognized legacy migration. The Security source verifies the exact
    # previous workload digest, identity, and encrypted share set.
    # Never silently expand an explicitly configured exact-path allowlist.
    if allow_reconcile and cfg.delegated_security and cfg.services["security"]["provider_secret_paths"] == ["providers/+"]:
        env["SECURITY_RECONCILE_PROVIDER_PATHS"] = "1"
    return env | ({"SECURITY_CONFIG": str(config_path(cfg))} if config_path(cfg).is_file() else {})


def _call(cfg: LoadedConfig, argv: list[str], *, capture: bool = False, allow_reconcile: bool = True) -> subprocess.CompletedProcess:
    return subprocess.run(argv, env=_environment(cfg, allow_reconcile=allow_reconcile), text=True, capture_output=capture, check=False)


def lifecycle(cfg: LoadedConfig, action: str, *, capture: bool = False, allow_reconcile: bool | None = None) -> subprocess.CompletedProcess:
    """Run `<lifecycle_command> <action>`; the default is make in the Security repository."""
    if not config_path(cfg).is_file():
        raise SecurityError(f"{config_path(cfg)} is missing; run `make up` first")
    command = cfg.services["security"]["lifecycle_command"] or f"make --no-print-directory -C {repo_dir(cfg)}"
    reconcile = (action in ("up", "restart", "reconcile-workloads")) if allow_reconcile is None else allow_reconcile
    return _call(cfg, [*shlex.split(command), action], capture=capture, allow_reconcile=reconcile)


def require(cfg: LoadedConfig, action: str, *, allow_reconcile: bool | None = None) -> None:
    if action in ("up", "restart") and cfg.services["security"]["provider_secret_paths"] == ["providers/default"]:
        print("WARNING: OpenBao grants only providers/default; new Core-owned Connection credentials require "
              "services.security.provider_secret_paths: [providers/+] and workload reconciliation. "
              "Exact-path policies are not expanded automatically.", file=sys.stderr)
    if lifecycle(cfg, action, allow_reconcile=allow_reconcile).returncode:
        raise SecurityError(f"booeluo-security `{action}` failed; its message is above")


def installed_dir(cfg: LoadedConfig) -> Path:
    base = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home() / ".config")
    return base / "containers/systemd" / cfg.services["security"]["instance"]


def foreign_units(cfg: LoadedConfig) -> bool:
    directory = installed_dir(cfg)
    return directory.is_dir() and any(directory.iterdir()) and not (directory / MARKER).is_file()


def unit_files(cfg: LoadedConfig) -> list[Path]:
    return sorted(installed_dir(cfg).glob("*.container"))


def _contents(directory: Path) -> dict[str, bytes]:
    return {p.name: p.read_bytes() for p in directory.iterdir() if p.is_file() and p.name != MARKER} if directory.is_dir() else {}


def install_units(cfg: LoadedConfig) -> bool:
    """Render and install Security's units. Returns False when they are already current."""
    sec, repo, root = cfg.services["security"], repo_dir(cfg), cfg.paths.runtime_dir / "security"
    image = subprocess.run(
        ["podman", "image", "inspect", "--format", "{{.Id}}", cfg.resolved_ref("security-keycloak")],
        capture_output=True, text=True, check=False)
    if image.returncode:
        raise SecurityError("the pinned Keycloak image is not present; run `make pull` first")
    # A host directory instead of the default volume: the volume unit of v0.2.0 sets User=100,
    # which does not match the container's keep-id mapping, and OpenBao cannot write to it.
    storage = cfg.paths.data_dir / "security/openbao/raft"
    ensure_private_dir(storage, "OpenBao storage")
    with tempfile.TemporaryDirectory(dir=root) as output:
        argv = [
            sys.executable, "-B", str(repo / "scripts/render-quadlets.py"), "--output", output, "--instance", sec["instance"],
            "--auth-runtime", str(root / "auth"), "--vault-runtime", str(root / "vault"),
            "--vault-storage", str(storage),
            "--keycloak-image", image.stdout.strip(), "--platform-network", cfg.platform["network_name"],
            "--keycloak-alias", sec["keycloak_alias"], "--vault-alias", sec["openbao_alias"],
            "--keycloak-port", str(sec["keycloak_port"]), "--vault-port", str(sec["openbao_port"]),
        ]
        argv += ["--external-db"] if sec["postgres_instance"] else ["--db-runtime", str(root / "db")]
        if _call(cfg, argv).returncode:
            raise SecurityError("booeluo-security could not render its Quadlets; its message is above")
        if _contents(Path(output)) == _contents(installed_dir(cfg)):
            return False
        if _call(cfg, [sys.executable, "-B", str(repo / "scripts/securityctl.py"), "install-quadlets",
                       "--instance", sec["instance"], "--from", output]).returncode:
            raise SecurityError("booeluo-security could not install its Quadlets; its message is above")
    return True



def uninstall_units(cfg: LoadedConfig) -> None:
    script = repo_dir(cfg) / "scripts/securityctl.py"
    if installed_dir(cfg).is_dir() and script.is_file():
        if _call(cfg, [sys.executable, "-B", str(script), "uninstall-quadlets", "--instance",
                       cfg.services["security"]["instance"]]).returncode:
            raise SecurityError("booeluo-security could not remove its units; its message is above")
