"""Portable OpenSSL 3.x / 4.x PKI bootstrapper (offline Root CA + leaf certs).

Security invariants:
  - Root CA private key stays in <pki_dir>/ca/root.key (mode 0600) and is NEVER
    mounted into any container or copied into runtime dirs.
  - Existing CA is NEVER overwritten on routine runs (fail-closed unless --force).
  - Avoids OpenSSL version-specific flags (-not_before/-not_after).
  - Exports Keycloak JDBC client private key as unencrypted PKCS#8 DER (.der).
  - Generates all 8 NATS client certs and verifies exact RFC2253 subject DNs.
"""

from __future__ import annotations

import ipaddress
import os
import secrets
import shutil
import subprocess
import tempfile
from pathlib import Path
from typing import Sequence
from urllib.parse import urlparse

from .constants import NATS_CLIENT_CNS
from .schema import LoadedConfig


class PKIError(RuntimeError):
    """Raised when PKI generation or validation fails."""


def _run_openssl(args: Sequence[str], *, env: dict[str, str] | None = None, input_bytes: bytes | None = None) -> str:
    openssl = shutil.which("openssl")
    if not openssl:
        raise PKIError("openssl CLI not found in PATH")
    proc = subprocess.run(
        [openssl, *args],
        input=input_bytes,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=env,
        check=False,
    )
    if proc.returncode != 0:
        err = proc.stderr.decode("utf-8", errors="replace").strip()
        raise PKIError(f"openssl {' '.join(args[:3])} failed ({proc.returncode}): {err}")
    return proc.stdout.decode("utf-8", errors="replace")


def _mkdir_private(path: Path) -> None:
    path.mkdir(parents=True, exist_ok=True)
    os.chmod(path, 0o700)


def _write_private(path: Path, data: bytes | str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "wb") as f:
        f.write(data.encode("utf-8") if isinstance(data, str) else data)


def _write_public(path: Path, data: bytes | str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o644)
    with os.fdopen(fd, "wb") as f:
        f.write(data.encode("utf-8") if isinstance(data, str) else data)


def _san_entries(hosts: Sequence[str], uris: Sequence[str] = ()) -> str:
    seen: list[str] = []
    for raw in hosts:
        h = raw.strip()
        if not h:
            continue
        try:
            ipaddress.ip_address(h)
            entry = f"IP:{h}"
        except ValueError:
            entry = f"DNS:{h}"
        if entry not in seen:
            seen.append(entry)
    for u in uris:
        entry = f"URI:{u}"
        if entry not in seen:
            seen.append(entry)
    return ",".join(seen)


def _init_root_ca(ca_dir: Path, org: str, days: int, force: bool) -> tuple[Path, Path]:
    _mkdir_private(ca_dir)
    key_path = ca_dir / "root.key"
    crt_path = ca_dir / "root.crt"
    serial_path = ca_dir / "root.srl"

    if key_path.exists() or crt_path.exists():
        if not force:
            if key_path.exists() and crt_path.exists():
                return crt_path, key_path
            raise PKIError(f"partial CA state detected in {ca_dir}; refusing to regenerate (recover or pass --force)")
    if key_path.is_symlink() or crt_path.is_symlink():
        raise PKIError(f"symlink rejected in CA directory {ca_dir}")

    _run_openssl([
        "genpkey", "-algorithm", "EC",
        "-pkeyopt", "ec_paramgen_curve:P-256",
        "-out", str(key_path),
    ])
    os.chmod(key_path, 0o600)

    with tempfile.NamedTemporaryFile("w", delete=False) as cfg:
        cfg.write(
            "[req]\n"
            "distinguished_name = dn\n"
            "x509_extensions = v3_ca\n"
            "prompt = no\n"
            "[dn]\n"
            f"O = {org}\n"
            "CN = Booeluo Local Root CA\n"
            "[v3_ca]\n"
            "subjectKeyIdentifier = hash\n"
            "authorityKeyIdentifier = keyid:always,issuer\n"
            "basicConstraints = critical, CA:TRUE, pathlen:0\n"
            "keyUsage = critical, keyCertSign, cRLSign\n"
        )
        cfg_path = Path(cfg.name)

    try:
        _run_openssl([
            "req", "-x509", "-new",
            "-key", str(key_path),
            "-sha256", "-days", str(days),
            "-out", str(crt_path),
            "-config", str(cfg_path),
        ])
    finally:
        cfg_path.unlink(missing_ok=True)
    os.chmod(crt_path, 0o644)
    if not serial_path.exists():
        _write_private(serial_path, "01\n")
    return crt_path, key_path


def _issue_leaf(
    ca_crt: Path,
    ca_key: Path,
    out_dir: Path,
    basename: str,
    *,
    cn: str,
    org: str,
    days: int,
    eku: str,
    key_usage: str,
    hosts: Sequence[str] = (),
    uris: Sequence[str] = (),
    export_pkcs8_der: bool = False,
) -> tuple[Path, Path]:
    _mkdir_private(out_dir)
    key_path = out_dir / f"{basename}.key"
    crt_path = out_dir / f"{basename}.crt"
    if key_path.is_symlink() or crt_path.is_symlink():
        raise PKIError(f"symlink rejected at {out_dir}/{basename}")

    _run_openssl([
        "genpkey", "-algorithm", "EC",
        "-pkeyopt", "ec_paramgen_curve:P-256",
        "-out", str(key_path),
    ])
    os.chmod(key_path, 0o600)

    san = _san_entries(hosts, uris)
    with tempfile.TemporaryDirectory() as td:
        td_path = Path(td)
        csr_path = td_path / "req.csr"
        ext_path = td_path / "ext.cnf"
        _run_openssl([
            "req", "-new",
            "-key", str(key_path),
            "-subj", f"/O={org}/CN={cn}",
            "-out", str(csr_path),
        ])
        ext_lines = [
            "basicConstraints = CA:FALSE",
            "subjectKeyIdentifier = hash",
            "authorityKeyIdentifier = keyid,issuer",
            f"keyUsage = critical, {key_usage}",
            f"extendedKeyUsage = {eku}",
        ]
        if san:
            ext_lines.append(f"subjectAltName = {san}")
        ext_path.write_text("\n".join(ext_lines) + "\n", encoding="utf-8")

        _run_openssl([
            "x509", "-req",
            "-in", str(csr_path),
            "-CA", str(ca_crt),
            "-CAkey", str(ca_key),
            "-CAcreateserial",
            "-out", str(crt_path),
            "-days", str(days),
            "-sha256",
            "-extfile", str(ext_path),
        ])
    os.chmod(crt_path, 0o644)

    if export_pkcs8_der:
        der_path = out_dir / f"{basename}.der"
        _run_openssl([
            "pkcs8", "-topk8",
            "-inform", "PEM", "-in", str(key_path),
            "-outform", "DER", "-out", str(der_path),
            "-nocrypt",
        ])
        os.chmod(der_path, 0o600)

    return crt_path, key_path


def _verify_rfc2253_subject(crt_path: Path, expected_cn: str, expected_org: str) -> str:
    out = _run_openssl(["x509", "-in", str(crt_path), "-noout", "-subject", "-nameopt", "RFC2253"]).strip()
    subject = out.removeprefix("subject=").strip()
    expected = f"CN={expected_cn},O={expected_org}"
    if subject != expected:
        raise PKIError(f"{crt_path}: RFC2253 subject mismatch: got {subject!r}, expected {expected!r}")
    return subject


def _export_ca_p12(ca_crt: Path, out_p12: Path, password_file: Path) -> None:
    if not password_file.exists():
        pw = secrets.token_urlsafe(24)
        _write_private(password_file, pw + "\n")
    env = dict(os.environ)
    env["BOOELUO_P12_PW"] = password_file.read_text(encoding="utf-8").strip()
    try:
        # Public truststore containing ONLY the CA cert (no private key)
        _run_openssl([
            "pkcs12", "-export", "-nokeys",
            "-in", str(ca_crt),
            "-out", str(out_p12),
            "-name", "booeluo-root-ca",
            "-passout", "env:BOOELUO_P12_PW",
        ], env=env)
    except PKIError:
        # Fallback for OpenSSL builds requiring -cacerts or keytool; do not fail if optional
        return
    os.chmod(out_p12, 0o644)


def verify_cert_chain(ca_crt: Path, leaf_crt: Path) -> None:
    _run_openssl(["verify", "-CAfile", str(ca_crt), str(leaf_crt)])


def _copy_file(src: Path, dst: Path, mode: int) -> None:
    dst.parent.mkdir(parents=True, exist_ok=True)
    data = src.read_bytes()
    fd = os.open(dst, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, mode)
    with os.fdopen(fd, "wb") as f:
        f.write(data)


def init_pki(cfg: LoadedConfig, *, force: bool = False) -> dict[str, list[str]]:
    """Initialize internal Root CA, issue all service/infra leaf certs, and stage runtime dirs."""
    if cfg.pki["mode"] != "internal_ca":
        raise PKIError("pki.mode is 'external'; refusing to generate an internal CA")

    pki_dir = cfg.paths.pki_dir
    ca_dir = pki_dir / "ca"
    org = cfg.pki["organization"]
    trust_domain = cfg.pki["spiffe_trust_domain"]
    leaf_days = int(cfg.pki["leaf_days"])
    ca_days = int(cfg.pki["ca_days"])

    ca_crt, ca_key = _init_root_ca(ca_dir, org, ca_days, force=force)
    _write_public(pki_dir / "ca.crt", ca_crt.read_bytes())

    issued: list[str] = []
    common_local = ["localhost", "127.0.0.1", "::1"]

    # PostgreSQL managed servers
    for pg_name, inst in cfg.managed_pg().items():
        hosts = [*common_local, inst["alias"]]
        c, _ = _issue_leaf(
            ca_crt, ca_key, pki_dir / "postgres" / pg_name, "server",
            cn=inst["alias"], org=org, days=leaf_days,
            eku="serverAuth", key_usage="digitalSignature,keyEncipherment",
            hosts=hosts,
        )
        verify_cert_chain(ca_crt, c)
        issued.append(f"postgres/{pg_name}/server")

    # NATS managed servers + 8 exact RFC2253 client identities
    for nats_name, inst in cfg.managed_nats().items():
        hosts = [*common_local, inst["alias"]]
        c, _ = _issue_leaf(
            ca_crt, ca_key, pki_dir / "nats" / nats_name, "server",
            cn=inst["alias"], org=org, days=leaf_days,
            eku="serverAuth", key_usage="digitalSignature,keyEncipherment",
            hosts=hosts,
        )
        verify_cert_chain(ca_crt, c)
        issued.append(f"nats/{nats_name}/server")

    if cfg.services["backend"]["enabled"]:
        nats_org = next(iter(cfg.nats_instances.values()))["organization"]
        for cn in NATS_CLIENT_CNS:
            c, _ = _issue_leaf(
                ca_crt, ca_key, pki_dir / "nats-clients", cn,
                cn=cn, org=nats_org, days=leaf_days,
                eku="clientAuth", key_usage="digitalSignature",
            )
            verify_cert_chain(ca_crt, c)
            _verify_rfc2253_subject(c, cn, nats_org)
            issued.append(f"nats-clients/{cn}")

    # Security: Keycloak + OpenBao + JDBC client (.der)
    if cfg.services["security"]["enabled"]:
        sec = cfg.services["security"]
        kc_host = urlparse(sec["keycloak_public_url"]).hostname or ""
        ob_host = urlparse(sec["openbao_url"]).hostname or ""
        ing_host = urlparse(cfg.ingress["public_origin"]).hostname or ""

        c, _ = _issue_leaf(
            ca_crt, ca_key, pki_dir / "security/keycloak", "server",
            cn=sec["keycloak_alias"], org=org, days=leaf_days,
            eku="serverAuth", key_usage="digitalSignature,keyEncipherment",
            hosts=[*common_local, sec["keycloak_alias"], kc_host, ing_host],
        )
        verify_cert_chain(ca_crt, c)
        issued.append("security/keycloak/server")

        c, _ = _issue_leaf(
            ca_crt, ca_key, pki_dir / "security/keycloak", "db-client",
            cn=sec["db_user"], org=org, days=leaf_days,
            eku="clientAuth", key_usage="digitalSignature",
            export_pkcs8_der=True,
        )
        verify_cert_chain(ca_crt, c)
        issued.append("security/keycloak/db-client(+der)")

        _export_ca_p12(
            ca_crt,
            pki_dir / "security/keycloak/workload-truststore.p12",
            pki_dir / "security/keycloak/truststore-password",
        )

        c, _ = _issue_leaf(
            ca_crt, ca_key, pki_dir / "security/openbao", "server",
            cn=sec["openbao_alias"], org=org, days=leaf_days,
            eku="serverAuth", key_usage="digitalSignature,keyEncipherment",
            hosts=[*common_local, sec["openbao_alias"], ob_host],
        )
        verify_cert_chain(ca_crt, c)
        issued.append("security/openbao/server")

    # Core: server + client certs (migrator & runtime)
    if cfg.services["core"]["enabled"]:
        core = cfg.services["core"]
        c, _ = _issue_leaf(
            ca_crt, ca_key, pki_dir / "core", "server",
            cn=core["alias"], org=org, days=leaf_days,
            eku="serverAuth", key_usage="digitalSignature,keyEncipherment",
            hosts=[*common_local, core["alias"], core["public_host"]],
        )
        verify_cert_chain(ca_crt, c)
        issued.append("core/server")

        for role_key, pg_role in (("db-migrator", core["migrator_user"]), ("db-runtime", core["runtime_user"])):
            c, _ = _issue_leaf(
                ca_crt, ca_key, pki_dir / "core", role_key,
                cn=pg_role, org=org, days=leaf_days,
                eku="clientAuth", key_usage="digitalSignature",
            )
            verify_cert_chain(ca_crt, c)
            issued.append(f"core/{role_key}")

    # Backend: API server + workload mTLS cert (CN=core-backend-execution + SPIFFE SAN) + DB roles
    if cfg.services["backend"]["enabled"]:
        be = cfg.services["backend"]
        c, _ = _issue_leaf(
            ca_crt, ca_key, pki_dir / "backend", "api-server",
            cn=be["alias"], org=org, days=leaf_days,
            eku="serverAuth", key_usage="digitalSignature,keyEncipherment",
            hosts=[*common_local, be["alias"]],
        )
        verify_cert_chain(ca_crt, c)
        issued.append("backend/api-server")

        c, _ = _issue_leaf(
            ca_crt, ca_key, pki_dir / "backend", "workload",
            cn=be["delegation_client_id"], org=org, days=leaf_days,
            eku="clientAuth", key_usage="digitalSignature",
            uris=[be["delegation_required_spiffe_san"]],
        )
        verify_cert_chain(ca_crt, c)
        issued.append("backend/workload(spiffe+cn)")

        for role_key, pg_role in (("db-migrator", be["migrator_user"]), ("db-runtime", be["runtime_user"])):
            c, _ = _issue_leaf(
                ca_crt, ca_key, pki_dir / "backend", role_key,
                cn=pg_role, org=org, days=leaf_days,
                eku="clientAuth", key_usage="digitalSignature",
            )
            verify_cert_chain(ca_crt, c)
            issued.append(f"backend/{role_key}")

    # Frontend: standalone HTTPS server cert + mTLS workload client cert
    if cfg.services["frontend"]["enabled"]:
        fe_host = urlparse(cfg.ingress["public_origin"]).hostname or "localhost"
        c, _ = _issue_leaf(
            ca_crt, ca_key, pki_dir / "frontend", "frontend-server",
            cn="booeluo-frontend", org=org, days=leaf_days,
            eku="serverAuth", key_usage="digitalSignature,keyEncipherment",
            hosts=[*common_local, "booeluo-frontend", fe_host],
        )
        verify_cert_chain(ca_crt, c)
        issued.append("frontend/frontend-server")

        c, _ = _issue_leaf(
            ca_crt, ca_key, pki_dir / "frontend", "frontend-client",
            cn="frontend-gateway", org=org, days=leaf_days,
            eku="clientAuth", key_usage="digitalSignature",
            uris=[f"spiffe://{trust_domain}/workload/frontend"],
        )
        verify_cert_chain(ca_crt, c)
        issued.append("frontend/frontend-client(spiffe)")

    # Main Caddy ingress server cert (for internal_ca TLS mode)
    if cfg.ingress["enabled"] and cfg.ingress["tls_mode"] == "internal_ca":
        ing_host = urlparse(cfg.ingress["public_origin"]).hostname or "localhost"
        c, _ = _issue_leaf(
            ca_crt, ca_key, pki_dir / "ingress", "server",
            cn=ing_host, org=org, days=leaf_days,
            eku="serverAuth", key_usage="digitalSignature,keyEncipherment",
            hosts=[*common_local, cfg.platform["domain"], ing_host],
        )
        verify_cert_chain(ca_crt, c)
        issued.append("ingress/server")

    # Stage runtime material (public ca.crt + leaf certs/keys ONLY; root.key NEVER copied!)
    stage_runtime_materials(cfg)

    return {"issued": issued, "ca_cert": [str(pki_dir / "ca.crt")]}


def _ensure_secret_file(path: Path, length: int = 32) -> None:
    if path.exists():
        return
    _write_private(path, secrets.token_hex(length) + "\n")


def stage_runtime_materials(cfg: LoadedConfig) -> None:
    """Copy ONLY public CA certs and role-scoped leaf certs/keys into runtime_dir."""
    pki = cfg.paths.pki_dir
    rt = cfg.paths.runtime_dir
    ca_crt = pki / "ca.crt"
    if not ca_crt.is_file():
        raise PKIError(f"missing CA certificate: {ca_crt} (run `make pki-init` first)")

    # Ensure root.key is never inside runtime_dir
    _mkdir_private(rt)

    # Managed PostgreSQL runtime dirs
    for pg_name, inst in cfg.managed_pg().items():
        d = rt / f"postgres-{pg_name}"
        _mkdir_private(d)
        pg_tls = pki / "postgres" / pg_name
        if inst["version"] == "17":
            _copy_file(pg_tls / "server.crt", d / "server.crt", 0o644)
            _copy_file(pg_tls / "server.key", d / "server.key", 0o600)
            _copy_file(ca_crt, d / "client-ca.crt", 0o644)
            _ensure_secret_file(d / "bootstrap-password", 24)
        elif pg_name == cfg.services["core"]["postgres_instance"] and cfg.services["core"]["enabled"] and not (
            cfg.services["backend"]["enabled"] and cfg.services["backend"]["postgres_instance"] == pg_name
        ):
            _copy_file(pg_tls / "server.crt", d / "db.pem", 0o644)
            _copy_file(pg_tls / "server.key", d / "db-key.pem", 0o600)
            _copy_file(ca_crt, d / "client-ca.pem", 0o644)
            _ensure_secret_file(d / "bootstrap-password", 24)
        else:
            # Backend PG18+pgvector (or shared PG18): provide both naming conventions cleanly
            _copy_file(pg_tls / "server.crt", d / "db.crt", 0o644)
            _copy_file(pg_tls / "server.key", d / "db.key", 0o600)
            _copy_file(ca_crt, d / "client-ca.crt", 0o644)
            _copy_file(pg_tls / "server.crt", d / "db.pem", 0o644)
            _copy_file(pg_tls / "server.key", d / "db-key.pem", 0o600)
            _copy_file(ca_crt, d / "client-ca.pem", 0o644)
            _ensure_secret_file(d / "bootstrap-password", 24)

    # Managed NATS runtime dirs + JetStream AES encryption key file
    for nats_name in cfg.managed_nats():
        d = rt / f"nats-{nats_name}"
        _mkdir_private(d)
        nt_tls = pki / "nats" / nats_name
        _copy_file(nt_tls / "server.crt", d / "server.crt", 0o644)
        _copy_file(nt_tls / "server.key", d / "server.key", 0o600)
        _copy_file(ca_crt, d / "ca.crt", 0o644)
        _ensure_secret_file(d / "jetstream.key", 32)

    # Security runtime dirs
    if cfg.services["security"]["enabled"]:
        sec_kc = rt / "security-keycloak"
        _mkdir_private(sec_kc)
        _mkdir_private(sec_kc / "import")
        _copy_file(pki / "security/keycloak/server.crt", sec_kc / "server.crt", 0o644)
        _copy_file(pki / "security/keycloak/server.key", sec_kc / "server.key", 0o600)
        _copy_file(pki / "security/keycloak/db-client.crt", sec_kc / "db-client.crt", 0o644)
        _copy_file(pki / "security/keycloak/db-client.key", sec_kc / "db-client.key", 0o600)
        _copy_file(pki / "security/keycloak/db-client.der", sec_kc / "db-client.der", 0o600)
        _copy_file(ca_crt, sec_kc / "db-ca.crt", 0o644)
        p12 = pki / "security/keycloak/workload-truststore.p12"
        if p12.is_file():
            _copy_file(p12, sec_kc / "workload-truststore.p12", 0o644)

        sec_ob = rt / "security-openbao"
        _mkdir_private(sec_ob)
        _copy_file(pki / "security/openbao/server.crt", sec_ob / "server.crt", 0o644)
        _copy_file(pki / "security/openbao/server.key", sec_ob / "server.key", 0o600)
        _copy_file(ca_crt, sec_ob / "transport-ca.crt", 0o644)

    # Core runtime dirs (matches booeluo-core/script/core/runtime & config/puma.rb)
    if cfg.services["core"]["enabled"]:
        core_cfg = cfg.services["core"]
        db_host, db_port, _ = cfg.pg_endpoint(core_cfg["postgres_instance"])
        pg_inst = cfg.pg_instances[core_cfg["postgres_instance"]]
        db_name = core_cfg["database"]

        cd = rt / "core/app"
        _mkdir_private(cd)
        _copy_file(pki / "core/server.crt", cd / "server.crt", 0o644)
        _copy_file(pki / "core/server.key", cd / "server.key", 0o600)
        _copy_file(pki / "core/server.crt", cd / "core_tls_cert", 0o644)
        _copy_file(pki / "core/server.key", cd / "core_tls_key", 0o600)
        _copy_file(pki / "core/db-runtime.crt", cd / "db-client.crt", 0o644)
        _copy_file(pki / "core/db-runtime.key", cd / "db-client.key", 0o600)
        _copy_file(ca_crt, cd / "core_tls_ca", 0o644)
        _copy_file(ca_crt, cd / "db-ca.crt", 0o644)
        _ensure_secret_file(cd / "core_session_key", 64)
        rt_url = (
            f"postgresql://{core_cfg['runtime_user']}@{db_host}:{db_port}/{db_name}"
            "?sslmode=verify-full&sslrootcert=/run/core/db-ca.crt"
            "&sslcert=/run/core/db-client.crt&sslkey=/run/core/db-client.key"
            if pg_inst["auth_mode"] == "cert"
            else f"postgresql://{core_cfg['runtime_user']}@{db_host}:{db_port}/{db_name}"
            "?sslmode=verify-full&sslrootcert=/run/core/db-ca.crt"
        )
        _write_private(cd / "core_database_url", rt_url + "\n")

        # Dedicated migrator runtime dir (avoids nested mounts; passes script/core/runtime non-strict TLS check)
        cm = rt / "core/migrator"
        _mkdir_private(cm)
        _copy_file(cd / "core_session_key", cm / "core_session_key", 0o600)
        _copy_file(pki / "core/server.crt", cm / "core_tls_cert", 0o644)
        _copy_file(pki / "core/server.key", cm / "core_tls_key", 0o600)
        _copy_file(ca_crt, cm / "core_tls_ca", 0o644)
        _copy_file(ca_crt, cm / "db-ca.crt", 0o644)
        _copy_file(pki / "core/db-migrator.crt", cm / "db-migrator.crt", 0o644)
        _copy_file(pki / "core/db-migrator.key", cm / "db-migrator.key", 0o600)
        mig_url = (
            f"postgresql://{core_cfg['migrator_user']}@{db_host}:{db_port}/{db_name}"
            "?sslmode=verify-full&sslrootcert=/run/core/db-ca.crt"
            "&sslcert=/run/core/db-migrator.crt&sslkey=/run/core/db-migrator.key"
            if pg_inst["auth_mode"] == "cert"
            else f"postgresql://{core_cfg['migrator_user']}@{db_host}:{db_port}/{db_name}"
            "?sslmode=verify-full&sslrootcert=/run/core/db-ca.crt"
        )
        _write_private(cm / "core_database_url", mig_url + "\n")

        if core_cfg["direct_ingestion"]:
            for sub in ("scan", "decode", "sockets/clamd", "sockets/scan", "sockets/decode"):
                _mkdir_private(rt / "core" / sub)

    # Backend runtime dirs (shared tls + secrets + per-role nats certs)
    if cfg.services["backend"]["enabled"]:
        bd_tls = rt / "backend/tls"
        bd_sec = rt / "backend/secrets"
        _mkdir_private(bd_tls)
        _mkdir_private(bd_sec)
        _copy_file(ca_crt, bd_tls / "db-ca.crt", 0o644)
        _copy_file(ca_crt, bd_tls / "nats-ca.crt", 0o644)
        _copy_file(ca_crt, bd_tls / "security-ca.crt", 0o644)
        _copy_file(ca_crt, bd_tls / "openbao-ca.crt", 0o644)
        _copy_file(ca_crt, bd_tls / "core-ca.crt", 0o644)
        _copy_file(pki / "backend/api-server.crt", bd_tls / "api-server.crt", 0o644)
        _copy_file(pki / "backend/api-server.key", bd_tls / "api-server.key", 0o600)
        _copy_file(pki / "backend/workload.crt", bd_tls / "workload.crt", 0o644)
        _copy_file(pki / "backend/workload.key", bd_tls / "workload.key", 0o600)
        _copy_file(pki / "backend/db-runtime.crt", bd_tls / "db-client.crt", 0o644)
        _copy_file(pki / "backend/db-runtime.key", bd_tls / "db-client.key", 0o600)
        _copy_file(pki / "backend/db-migrator.crt", bd_tls / "db-migrator.crt", 0o644)
        _copy_file(pki / "backend/db-migrator.key", bd_tls / "db-migrator.key", 0o600)
        # Copy per-role NATS client cert/key pairs
        for cn in NATS_CLIENT_CNS:
            src_c = pki / "nats-clients" / f"{cn}.crt"
            src_k = pki / "nats-clients" / f"{cn}.key"
            if src_c.is_file() and src_k.is_file():
                _mkdir_private(bd_tls / "nats" / cn)
                _copy_file(src_c, bd_tls / "nats" / cn / "client.crt", 0o644)
                _copy_file(src_k, bd_tls / "nats" / cn / "client.key", 0o600)
        # Default client symlink/copy for tools expecting /run/tls/nats-client.*
        if (pki / "nats-clients/nats_outbox.crt").is_file():
            _copy_file(pki / "nats-clients/nats_outbox.crt", bd_tls / "nats-client.crt", 0o644)
            _copy_file(pki / "nats-clients/nats_outbox.key", bd_tls / "nats-client.key", 0o600)
        _ensure_secret_file(bd_sec / "postgres_password", 24)

    # Frontend runtime dirs (owner-private socket dir — NOT tmpfs!)
    if cfg.services["frontend"]["enabled"]:
        fe_tls = rt / "frontend/tls"
        fe_sec = rt / "frontend/secrets"
        fe_sock = rt / "frontend/socket"
        _mkdir_private(fe_tls)
        _mkdir_private(fe_sec)
        _mkdir_private(fe_sock)
        _copy_file(ca_crt, fe_tls / "ca.crt", 0o644)
        _copy_file(pki / "frontend/frontend-server.crt", fe_tls / "frontend-server.crt", 0o644)
        _copy_file(pki / "frontend/frontend-server.key", fe_tls / "frontend-server.key", 0o600)
        _copy_file(pki / "frontend/frontend-client.crt", fe_tls / "frontend-client.crt", 0o644)
        _copy_file(pki / "frontend/frontend-client.key", fe_tls / "frontend-client.key", 0o600)
        _ensure_secret_file(fe_sec / "oidc-client-secret", 24)

    # Main Caddy ingress runtime dir (public ca.crt copy only)
    if cfg.ingress["enabled"]:
        ing_rt = rt / "ingress"
        _mkdir_private(ing_rt)
        _copy_file(ca_crt, ing_rt / "ca.crt", 0o644)
        if cfg.ingress["tls_mode"] == "internal_ca":
            _copy_file(pki / "ingress/server.crt", ing_rt / "server.crt", 0o644)
            _copy_file(pki / "ingress/server.key", ing_rt / "server.key", 0o600)
