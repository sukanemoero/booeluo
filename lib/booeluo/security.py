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

from .paths import PathError, check_private_dir, check_private_file, ensure_private_dir, expand, is_tmpfs
from .pki import export_truststore
from .schema import LoadedConfig
from .secret_store import read_secret
from .stage import Stage

FINGERPRINT_RE = re.compile(r"^(?:[A-F0-9]{40}|[A-F0-9]{64})$")
MARKER = ".booeluo-security-lifecycle"


class SecurityError(RuntimeError):
    """Raised when the delegated Security deployment cannot proceed."""


def repo_dir(cfg: LoadedConfig) -> Path:
    return expand(cfg.services["security"]["repo_dir"], label="services.security.repo_dir", base=cfg.repo_root)


def _gpg_paths(cfg: LoadedConfig) -> tuple[Path, str, Path | None]:
    sec = cfg.services["security"]
    home = cfg.host_path(sec["gpg_home"], "services.security.gpg_home")
    passphrase = sec["gpg_passphrase_file"]
    return (
        home,
        str(sec["gpg_recipient"]).replace(" ", "").upper(),
        cfg.host_path(passphrase, "services.security.gpg_passphrase_file") if passphrase else None,
    )


def preflight(cfg: LoadedConfig) -> list[str]:
    """Everything the operator must supply before OpenBao can be initialized or unsealed."""
    if not cfg.delegated_security:
        return []
    sec = cfg.services["security"]
    problems = []
    repo = repo_dir(cfg)
    if not all((repo / "scripts" / name).is_file() for name in ("securityctl.py", "render-quadlets.py")):
        problems.append(f"booeluo-security not found at {repo}: clone it there or set services.security.repo_dir")
    if not sec["gpg_home"] or not sec["gpg_recipient"]:
        problems.append("set services.security.gpg_home and gpg_recipient: OpenBao unseal shares are GPG-encrypted")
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
        if sec["gpg_require_tmpfs"] and not is_tmpfs(path):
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
    s.put("security/client/workloads.json", json.dumps({"workloads": [{
        "name": "backend-provider-reader",
        "uri_san": cfg.services["backend"]["delegation_required_spiffe_san"],
        "ca_file": str(root / "client/ca.crt"),
        "secret_paths": list(sec["provider_secret_paths"]),
    }]}, indent=1) + "\n")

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
        "SECURITY_GPG_REQUIRE_TMPFS": "1" if sec["gpg_require_tmpfs"] else "0",
        "SECURITY_OIDC_ISSUER": cfg.issuer,
        "SECURITY_OIDC_CA": root / "client/ca.crt",
        "SECURITY_READY_TIMEOUT": "240",
    }
    if passphrase:
        env["SECURITY_GPG_PASSPHRASE_FILE"] = passphrase
    if urlparse(cfg.issuer).hostname not in ("127.0.0.1", "localhost", "::1"):
        env["SECURITY_OIDC_DISCOVERY_URL"] = f"{sec['keycloak_url']}/realms/{sec['keycloak_realm']}"
    s.put("security/security.env", "".join(f"{key}={value}\n" for key, value in env.items()))


def _environment(cfg: LoadedConfig) -> dict[str, str]:
    # SECURITY_CONFIG never overrides the environment, so inherited SECURITY_* must go.
    # DOCKER_HOST is for Docker clients; Podman ignores it but booeluo-security refuses it.
    env = {k: v for k, v in os.environ.items() if not k.startswith("SECURITY_") and k != "DOCKER_HOST"}
    # No bytecode cache: we never write into the Security checkout.
    return env | {"SECURITY_CONFIG": str(config_path(cfg)), "PYTHONDONTWRITEBYTECODE": "1"}


def _call(cfg: LoadedConfig, argv: list[str], *, capture: bool = False) -> subprocess.CompletedProcess:
    return subprocess.run(argv, env=_environment(cfg), text=True, capture_output=capture, check=False)


def lifecycle(cfg: LoadedConfig, action: str, *, capture: bool = False) -> subprocess.CompletedProcess:
    """Run `<lifecycle_command> <action>`; the default is make in the Security repository."""
    if not config_path(cfg).is_file():
        raise SecurityError(f"{config_path(cfg)} is missing; run `make up` first")
    command = cfg.services["security"]["lifecycle_command"] or f"make --no-print-directory -C {repo_dir(cfg)}"
    return _call(cfg, [*shlex.split(command), action], capture=capture)


def require(cfg: LoadedConfig, action: str) -> None:
    if lifecycle(cfg, action).returncode:
        raise SecurityError(f"booeluo-security `{action}` failed; its message is above")


def _installed_dir(cfg: LoadedConfig) -> Path:
    base = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home() / ".config")
    return base / "containers/systemd" / cfg.services["security"]["instance"]


def unit_files(cfg: LoadedConfig) -> list[Path]:
    return sorted(_installed_dir(cfg).glob("*.container"))


def _contents(directory: Path) -> dict[str, bytes]:
    return {p.name: p.read_bytes() for p in directory.iterdir() if p.is_file() and p.name != MARKER} if directory.is_dir() else {}


def install_units(cfg: LoadedConfig) -> bool:
    """Render and install Security's units. Returns False when they are already current."""
    sec, repo, root = cfg.services["security"], repo_dir(cfg), cfg.paths.runtime_dir / "security"
    image = subprocess.run(
        ["podman", "image", "inspect", "--format", "{{.Id}}", cfg.lock.service_ref("security-keycloak")],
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
        if _contents(Path(output)) == _contents(_installed_dir(cfg)):
            return False
        if _call(cfg, [sys.executable, "-B", str(repo / "scripts/securityctl.py"), "install-quadlets",
                       "--instance", sec["instance"], "--from", output]).returncode:
            raise SecurityError("booeluo-security could not install its Quadlets; its message is above")
    return True

