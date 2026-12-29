"""Bootstrap CA and leaf certificates (OpenSSL 3.x/4.x).

One CA serves the whole platform. With delegated Security it is handed over as
Security's external-file trust, so there is never a second, competing root.

  - <pki_dir>/ca/root.key stays 0600 on the host and is never staged or mounted.
  - An existing CA is never replaced unless --force is given.
  - A leaf is reissued only when it nears expiry or its identity or CA changes.
"""

from __future__ import annotations

import ipaddress
import json
import shutil
import ssl
import subprocess
import tempfile
import time
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Sequence
from urllib.parse import urlparse

from .constants import NATS_CLIENT_CNS
from .paths import check_private_file, ensure_private_dir, write_file
from .schema import LoadedConfig

LOCAL = ("localhost", "127.0.0.1", "::1")


class PKIError(RuntimeError):
    """Raised when PKI generation or validation fails."""


@dataclass(frozen=True)
class Leaf:
    """A certificate at <pki_dir>/<path>.crt with its key at <path>.key."""

    path: str
    cn: str
    org: str = ""
    hosts: tuple[str, ...] = ()  # non-empty: server certificate; empty: client certificate
    uris: tuple[str, ...] = ()
    dns: tuple[str, ...] = ()  # client-cert DNS SANs (does not flip EKU to serverAuth)
    der: bool = False
    pinned: bool = False  # a peer stores this exact certificate, so it is never reissued


def run_openssl(args: Sequence[str], *, env: dict[str, str] | None = None) -> str:
    openssl = shutil.which("openssl")
    if not openssl:
        raise PKIError("openssl CLI not found in PATH")
    proc = subprocess.run([openssl, *args], capture_output=True, env=env, check=False)
    if proc.returncode != 0:
        err = proc.stderr.decode("utf-8", errors="replace").strip()
        raise PKIError(f"openssl {args[0]} failed ({proc.returncode}): {err}")
    return proc.stdout.decode("utf-8", errors="replace")


def _san(leaf: Leaf) -> str:
    entries = []
    for host in leaf.hosts:
        try:
            ipaddress.ip_address(host)
            entries.append(f"IP:{host}")
        except ValueError:
            entries.append(f"DNS:{host}")
    return ",".join(dict.fromkeys([*entries, *(f"DNS:{d}" for d in leaf.dns), *(f"URI:{u}" for u in leaf.uris)]))


def required_leaves(cfg: LoadedConfig) -> list[Leaf]:
    """Every certificate this configuration needs; also the layout for pki.provider=external."""
    org = cfg.pki["organization"]
    svc = cfg.services
    out: list[Leaf] = []

    def server(path: str, *names: str) -> None:
        out.append(Leaf(path, names[0], org, (*LOCAL, *(n for n in names if n))))

    for name, inst in cfg.managed_pg().items():
        server(f"postgres/{name}/server", inst["alias"])
    for name, inst in cfg.managed_nats().items():
        server(f"nats/{name}/server", inst["alias"])
    if svc["backend"]["enabled"]:
        be = svc["backend"]
        nats_org = cfg.nats_instances[be["nats_instance"]]["organization"]
        out += [Leaf(f"nats-clients/{cn}", cn, nats_org) for cn in NATS_CLIENT_CNS]
        server("backend/api-server", be["alias"])
        # Keycloak compares the whole subject with "CN=<client id>", so there is no O=.
        out.append(Leaf("backend/workload", be["delegation_client_id"], uris=(be["delegation_required_spiffe_san"],)))
        # Separate OpenBao cert-auth identity for API credential writer vs worker reader (C04).
        writer_san = f"spiffe://{cfg.pki['spiffe_trust_domain']}/workload/backend-writer"
        out.append(Leaf("backend/credential-writer", "backend-credential-writer", uris=(writer_san,)))
        if cfg.pg_instances[be["postgres_instance"]]["auth_mode"] == "cert":
            out += [Leaf("backend/db-migrator", be["migrator_user"], org), Leaf("backend/db-runtime", be["runtime_user"], org)]
    if svc["core"]["enabled"]:
        core = svc["core"]
        server("core/server", core["alias"], core["public_host"], *core["allowed_hosts"])
        if cfg.pg_instances[core["postgres_instance"]]["auth_mode"] == "cert":
            out += [Leaf("core/db-migrator", core["migrator_user"], org), Leaf("core/db-runtime", core["runtime_user"], org)]
        if core["direct_ingestion"]:
            server("core/scan", "scan.core.internal")
            server("core/decode", "decode.core.internal")
            out.append(Leaf("core/ingestion-client", "core-ingestion", org, dns=("rails.core.internal",)))
    if svc["frontend"]["enabled"]:
        server("frontend/frontend-server", "booeluo-frontend", urlparse(cfg.frontend_origin).hostname or "")
        out.append(Leaf("frontend/frontend-client", "frontend-gateway", org,
                        uris=(f"spiffe://{cfg.pki['spiffe_trust_domain']}/workload/frontend",)))
    if cfg.delegated_security:
        sec = svc["security"]
        server("security/keycloak", sec["keycloak_alias"])
        server("security/openbao", sec["openbao_alias"])
        if not sec["postgres_instance"]:
            server("security/db", "security-db")
        out.append(Leaf("security/keycloak-db", "keycloak", org, der=True))
        out.append(Leaf("security/operator", "security-operator", org, pinned=True))
    if cfg.ingress["enabled"] and cfg.ingress["tls_mode"] == "internal_ca":
        server("ingress/server", urlparse(cfg.ingress["public_origin"]).hostname or "localhost", cfg.platform["domain"])
    return out


def days_left(crt: Path) -> int:
    end = run_openssl(["x509", "-in", str(crt), "-noout", "-enddate"]).strip().removeprefix("notAfter=")
    return int((ssl.cert_time_to_seconds(end) - time.time()) // 86400)


def _public_key(path: Path, *, certificate: bool = False, der: bool = False) -> str:
    if certificate:
        return run_openssl(["x509", "-in", str(path), "-noout", "-pubkey"])
    return run_openssl(["pkey", "-in", str(path), "-pubout", *(["-inform", "DER"] if der else [])])


def ca_problem(cfg: LoadedConfig) -> str:
    """Why a CA may not be created now, or an empty string."""
    ca_dir = cfg.paths.pki_dir / "ca"
    if cfg.pki["provider"] == "external" or (ca_dir / "root.key").exists() or (ca_dir / "root.crt").exists():
        return ""
    trusted_by = _has_openbao_data(cfg)
    return trusted_by and (f"no CA in {ca_dir}, but {trusted_by} already trusts one. Restore the directory from backup, "
                           "or run `pki-init --force` to accept a new CA that OpenBao does not know")


def _has_openbao_data(cfg: LoadedConfig) -> str:
    base = cfg.paths.data_dir / "security/openbao"
    for path in (base / "raft", base / "unseal"):
        try:
            # booeluo-security leaves an empty .lock behind even when nothing was initialized.
            if path.is_dir() and any(p.name != ".lock" for p in path.iterdir()):
                return str(path)
        except PermissionError:
            return str(path)
    return ""


def _init_root_ca(ca_dir: Path, org: str, days: int, force: bool) -> tuple[Path, Path]:
    ensure_private_dir(ca_dir, "CA directory")
    key, crt = ca_dir / "root.key", ca_dir / "root.crt"
    if key.is_symlink() or crt.is_symlink():
        raise PKIError(f"symlink rejected in CA directory {ca_dir}")
    if not force and (key.exists() or crt.exists()):
        if not (key.exists() and crt.exists()):
            raise PKIError(f"partial CA state in {ca_dir}: restore the missing file from backup, or pass --force to replace the CA")
        check_private_file(key, "CA key")
        return crt, key
    with tempfile.TemporaryDirectory() as td:
        conf = Path(td) / "ca.cnf"
        conf.write_text(
            "[req]\ndistinguished_name = dn\nx509_extensions = v3_ca\nprompt = no\n"
            f"[dn]\nO = {org}\nCN = Booeluo Bootstrap CA\n"
            "[v3_ca]\nsubjectKeyIdentifier = hash\nauthorityKeyIdentifier = keyid:always,issuer\n"
            "basicConstraints = critical, CA:TRUE, pathlen:0\nkeyUsage = critical, keyCertSign, cRLSign\n",
            encoding="utf-8",
        )
        write_file(key, b"")  # openssl keeps the 0600 mode of an existing file
        run_openssl(["genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:P-256", "-out", str(key)])
        run_openssl(["req", "-x509", "-new", "-key", str(key), "-sha256", "-days", str(days), "-out", str(crt), "-config", str(conf)])
    key.chmod(0o600)
    crt.chmod(0o644)
    return crt, key


def _issue(leaf: Leaf, base: Path, ca_crt: Path, ca_key: Path, days: int) -> None:
    key, crt = base.with_suffix(".key"), base.with_suffix(".crt")
    if key.is_symlink() or crt.is_symlink():
        raise PKIError(f"symlink rejected at {base}")
    server = bool(leaf.hosts)
    with tempfile.TemporaryDirectory(dir=base.parent) as td:
        new_key, new_crt, csr, ext = (Path(td) / n for n in ("k", "c", "r", "e"))
        run_openssl(["genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:P-256", "-out", str(new_key)])
        new_key.chmod(0o600)
        subject = (f"/O={leaf.org}" if leaf.org else "") + f"/CN={leaf.cn}"
        run_openssl(["req", "-new", "-key", str(new_key), "-subj", subject, "-out", str(csr)])
        lines = [
            "basicConstraints = CA:FALSE", "subjectKeyIdentifier = hash", "authorityKeyIdentifier = keyid,issuer",
            f"keyUsage = critical, {'digitalSignature,keyEncipherment' if server else 'digitalSignature'}",
            f"extendedKeyUsage = {'serverAuth' if server else 'clientAuth'}",
        ]
        if san := _san(leaf):
            lines.append(f"subjectAltName = {san}")
        ext.write_text("\n".join(lines) + "\n", encoding="utf-8")
        run_openssl(["x509", "-req", "-in", str(csr), "-CA", str(ca_crt), "-CAkey", str(ca_key),
                     "-out", str(new_crt), "-days", str(days), "-sha256", "-extfile", str(ext)])
        run_openssl(["verify", "-CAfile", str(ca_crt), str(new_crt)])
        got = run_openssl(["x509", "-in", str(new_crt), "-noout", "-subject", "-nameopt", "RFC2253"]).strip()
        want = f"CN={leaf.cn}" + (f",O={leaf.org}" if leaf.org else "")
        if got.removeprefix("subject=").strip() != want:
            raise PKIError(f"{base}: subject is {got!r}, expected {want!r}")
        if leaf.der:
            der = Path(td) / "d"
            run_openssl(["pkcs8", "-topk8", "-in", str(new_key), "-outform", "DER", "-out", str(der), "-nocrypt"])
            write_file(base.with_suffix(".der"), der.read_bytes())
        new_crt.chmod(0o644)
        new_key.replace(key)
        new_crt.replace(crt)


def _leaf_meta(leaf: Leaf) -> dict[str, object]:
    data = json.loads(json.dumps(asdict(leaf)))
    if not data.get("dns"):
        data.pop("dns", None)
    return data


def _still_valid(leaf: Leaf, base: Path, ca_crt: Path, days: int) -> bool:
    key, crt, meta = (base.with_suffix(s) for s in (".key", ".crt", ".json"))
    if not (key.is_file() and crt.is_file() and meta.is_file()) or (leaf.der and not base.with_suffix(".der").is_file()):
        return False
    if json.loads(meta.read_text(encoding="utf-8")) != _leaf_meta(leaf):
        return False
    try:
        run_openssl(["verify", "-CAfile", str(ca_crt), str(crt)])
        run_openssl(["x509", "-in", str(crt), "-noout", "-checkend", "0" if leaf.pinned else str(days * 86400 // 3)])
        # An interrupted renewal may leave files that do not belong together.
        public = _public_key(crt, certificate=True)
        if _public_key(key) != public or (leaf.der and _public_key(base.with_suffix(".der"), der=True) != public):
            return False
    except PKIError:
        return False
    return True


def init_pki(cfg: LoadedConfig, *, force: bool = False) -> dict[str, list[str]]:
    """Create the CA once and issue whatever is missing, changed or close to expiry."""
    root = cfg.paths.pki_dir
    leaves = required_leaves(cfg)
    if cfg.pki["provider"] == "external":
        if force:
            raise PKIError("pki.provider=external: booeluo never creates or replaces an external CA")
        missing = [f for f in ("ca.crt", *(f"{leaf.path}{s}" for leaf in leaves for s in (".crt", ".key", *([".der"] if leaf.der else []))))
                   if not (root / f).is_file()]
        if missing:
            raise PKIError(f"pki.provider=external: supply these files under {root}:\n  - " + "\n  - ".join(missing))
        return {"issued": [], "reused": [leaf.path for leaf in leaves]}

    if not force and (problem := ca_problem(cfg)):
        raise PKIError(problem)
    ensure_private_dir(root, "pki.dir")
    ca_crt, ca_key = _init_root_ca(root / "ca", cfg.pki["organization"], cfg.pki["ca_days"], force)
    ca_left = days_left(ca_crt)
    if ca_left < 1:
        raise PKIError(f"the CA certificate {ca_crt} has expired; see docs/operations.md, section Rotate")
    write_file(root / "ca.crt", ca_crt.read_bytes(), 0o644)
    issued, reused = [], []
    for leaf in leaves:
        base = root / leaf.path
        # A pinned certificate outlives normal rotation, within the CA's own lifetime.
        days = min(825 if leaf.pinned else cfg.pki["leaf_days"], ca_left)
        if _still_valid(leaf, base, ca_crt, days):
            reused.append(leaf.path)
            continue
        base.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        _issue(leaf, base, ca_crt, ca_key, days)
        write_file(base.with_suffix(".json"), json.dumps(_leaf_meta(leaf), indent=1) + "\n")
        issued.append(leaf.path)
    return {"issued": issued, "reused": reused}


def export_truststore(ca_crt: Path, destination: Path, password_file: Path) -> None:
    """Write a PKCS#12 truststore that Java accepts, with whichever tool is available."""
    destination.unlink(missing_ok=True)
    if shutil.which("keytool"):
        proc = subprocess.run([
            "keytool", "-importcert", "-noprompt", "-trustcacerts", "-alias", "booeluo-ca", "-file", str(ca_crt),
            "-keystore", str(destination), "-storetype", "PKCS12", "-storepass:file", str(password_file),
        ], capture_output=True, text=True, check=False)
        if proc.returncode:
            raise PKIError(f"keytool failed: {(proc.stderr or proc.stdout).strip()}")
    else:
        try:
            run_openssl(["pkcs12", "-export", "-nokeys", "-in", str(ca_crt), "-out", str(destination),
                         "-name", "booeluo-ca", "-jdktrust", "anyExtendedKeyUsage", "-passout", f"file:{password_file}"])
        except PKIError as exc:
            raise PKIError(f"cannot build the Keycloak truststore: install keytool (a JRE) or OpenSSL >= 3.2 ({exc})") from None
    destination.chmod(0o600)
