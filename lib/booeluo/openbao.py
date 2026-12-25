"""Fail-closed OpenBao bootstrap & local GPG-encrypted Shamir unseal helper.

Design boundary:
  - If services.security.lifecycle_command is configured (e.g. standalone
    booeluo-security checkout's `scripts/securityctl.py`), booeluo delegates
    directly without touching unseal shares.
  - Otherwise, supports zero-clone initialization and unsealing using ONLY
    GPG-encrypted Shamir shares under unseal_dir (0700 dir, 0600 files).
  - Refuses plaintext persistence, symlinks, missing/invalid keys, or partial
    storage/share mismatches (fail-closed).
  - Keeps decrypted shares and initial root token strictly in memory; revokes
    root token immediately after provisioning the operator & backend cert auth path.
"""

from __future__ import annotations

import fcntl
import json
import os
import shutil
import ssl
import subprocess
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any

from .schema import LoadedConfig


class OpenBaoError(RuntimeError):
    """Raised when OpenBao operations cannot proceed safely."""


def _validate_private_dir(path: Path) -> None:
    if path.is_symlink():
        raise OpenBaoError(f"unseal directory must not be a symlink: {path}")
    if path.exists():
        st = path.lstat()
        if st.st_uid != os.getuid():
            raise OpenBaoError(f"unseal directory not owned by current user: {path}")
        if (st.st_mode & 0o777) != 0o700:
            raise OpenBaoError(f"unseal directory must have mode 0700: {path}")


def _validate_private_file(path: Path) -> None:
    if path.is_symlink():
        raise OpenBaoError(f"secret file must not be a symlink: {path}")
    st = path.lstat()
    if st.st_uid != os.getuid():
        raise OpenBaoError(f"secret file not owned by current user: {path}")
    if (st.st_mode & 0o777) not in (0o400, 0o600):
        raise OpenBaoError(f"secret file must have mode 0400 or 0600: {path}")


def _ssl_context(cfg: LoadedConfig) -> ssl.SSLContext:
    ctx = ssl.create_default_context(cafile=str(cfg.paths.pki_dir / "ca.crt"))
    if cfg.services["backend"]["enabled"]:
        cert = cfg.paths.pki_dir / "backend/workload.crt"
        key = cfg.paths.pki_dir / "backend/workload.key"
        if cert.is_file() and key.is_file():
            ctx.load_cert_chain(certfile=str(cert), keyfile=str(key))
    return ctx


def _bao_request(cfg: LoadedConfig, method: str, api_path: str, payload: dict[str, Any] | None = None, token: str | None = None) -> tuple[int, dict[str, Any]]:
    url = cfg.services["security"]["openbao_url"].rstrip("/") + api_path
    data = json.dumps(payload).encode("utf-8") if payload is not None else None
    headers = {"Accept": "application/json"}
    if data is not None:
        headers["Content-Type"] = "application/json"
    if token:
        headers["X-Vault-Token"] = token
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    ctx = _ssl_context(cfg)
    try:
        with urllib.request.urlopen(req, context=ctx, timeout=15) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            return resp.status, json.loads(raw) if raw else {}
    except urllib.error.HTTPError as exc:
        raw = exc.read().decode("utf-8", errors="replace")
        try:
            body = json.loads(raw) if raw else {}
        except json.JSONDecodeError:
            body = {"raw": raw[:200]}
        return exc.code, body


def _gpg_base_args(cfg: LoadedConfig) -> list[str]:
    gpg = shutil.which("gpg")
    if not gpg:
        raise OpenBaoError("gpg CLI not found; refusing plaintext OpenBao unseal key storage")
    sec = cfg.services["security"]
    args = [gpg, "--batch", "--yes", "--no-tty"]
    if sec["gpg_home"]:
        args.extend(["--homedir", str(sec["gpg_home"])])
    if sec["gpg_passphrase_file"]:
        pf = Path(sec["gpg_passphrase_file"])
        _validate_private_file(pf)
        args.extend(["--pinentry-mode", "loopback", "--passphrase-file", str(pf)])
    return args


def _gpg_encrypt(cfg: LoadedConfig, plaintext: bytes) -> bytes:
    recipient = str(cfg.services["security"]["gpg_recipient"] or "").strip()
    if not recipient:
        raise OpenBaoError(
            "services.security.gpg_recipient is unset; refusing plaintext Shamir share persistence "
            "(configure GPG or delegate via services.security.lifecycle_command)"
        )
    cmd = [*_gpg_base_args(cfg), "--encrypt", "--trust-model", "always", "--recipient", recipient]
    proc = subprocess.run(cmd, input=plaintext, stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=False)
    if proc.returncode != 0:
        raise OpenBaoError(f"gpg encrypt failed: {proc.stderr.decode('utf-8', errors='replace').strip()}")
    return proc.stdout


def _gpg_decrypt(cfg: LoadedConfig, ciphertext: bytes) -> bytes:
    cmd = [*_gpg_base_args(cfg), "--decrypt"]
    proc = subprocess.run(cmd, input=ciphertext, stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=False)
    if proc.returncode != 0:
        raise OpenBaoError(f"gpg decrypt failed: {proc.stderr.decode('utf-8', errors='replace').strip()}")
    return proc.stdout


def _delegate(cfg: LoadedConfig, action: str) -> int | None:
    cmd_str = str(cfg.services["security"]["lifecycle_command"] or "").strip()
    if not cmd_str:
        return None
    proc = subprocess.run([cmd_str, action], check=False)
    return proc.returncode


def status(cfg: LoadedConfig) -> dict[str, Any]:
    code, body = _bao_request(cfg, "GET", "/v1/sys/health")
    # OpenBao health HTTP status codes: 200 active, 429 standby, 501 not init, 503 sealed
    return {
        "http_status": code,
        "initialized": bool(body.get("initialized", False)),
        "sealed": bool(body.get("sealed", code == 503)),
        "version": body.get("version", ""),
    }


def _atomic_write_private(path: Path, data: bytes) -> None:
    tmp = path.with_suffix(path.suffix + ".tmp")
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "wb") as f:
        f.write(data)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, path)


def init_and_bootstrap(cfg: LoadedConfig) -> dict[str, Any]:
    delegated = _delegate(cfg, "up")
    if delegated is not None:
        return {"delegated": True, "exit_code": delegated}

    unseal_dir = cfg.paths.unseal_dir
    _validate_private_dir(unseal_dir)
    unseal_dir.mkdir(parents=True, exist_ok=True)
    os.chmod(unseal_dir, 0o700)

    lock_path = unseal_dir / ".lock"
    shares_path = unseal_dir / "shares.json.gpg"

    with open(lock_path, "a+") as lockf:
        os.chmod(lock_path, 0o600)
        fcntl.flock(lockf.fileno(), fcntl.LOCK_EX)
        st = status(cfg)
        if st["initialized"]:
            if not shares_path.is_file():
                raise OpenBaoError(
                    f"OpenBao is already initialized, but encrypted shares are missing at {shares_path}; "
                    "failing closed (never reinitialize existing storage)"
                )
            return unseal_locked(cfg, shares_path)

        if shares_path.exists():
            raise OpenBaoError(
                f"OpenBao reports uninitialized storage, but encrypted shares already exist at {shares_path}; "
                "failing closed to prevent state mismatch/data loss"
            )

        # Require working GPG BEFORE calling /v1/sys/init so we never strand unencrypted shares
        _gpg_encrypt(cfg, b"preflight-check")

        code, body = _bao_request(cfg, "POST", "/v1/sys/init", {"secret_shares": 5, "secret_threshold": 3})
        if code != 200 or "keys_base64" not in body or "root_token" not in body:
            raise OpenBaoError(f"OpenBao init failed (HTTP {code})")

        shares = body["keys_base64"]
        root_token = body["root_token"]
        encrypted = _gpg_encrypt(cfg, json.dumps({"shares": shares, "threshold": 3}).encode("utf-8"))
        _atomic_write_private(shares_path, encrypted)

        # Unseal using in-memory shares
        for share in shares[:3]:
            ucode, _ = _bao_request(cfg, "POST", "/v1/sys/unseal", {"key": share})
            if ucode != 200:
                raise OpenBaoError(f"OpenBao unseal step failed (HTTP {ucode})")

        # Bootstrap KVv2 mount, least-privilege policy, cert auth role, and revoke root token
        kv_mount = cfg.services["security"]["openbao_kv_mount"]
        kv_prefix = cfg.services["backend"]["openbao_kv_prefix"]
        cert_role = cfg.services["security"]["openbao_cert_role"]
        spiffe_san = cfg.services["backend"]["delegation_required_spiffe_san"]

        _bao_request(cfg, "POST", f"/v1/sys/mounts/{kv_mount}", {"type": "kv", "options": {"version": "2"}}, token=root_token)
        policy_hcl = (
            f'path "{kv_mount}/data/{kv_prefix}/*" {{ capabilities = ["read"] }}\n'
            f'path "{kv_mount}/metadata/{kv_prefix}/*" {{ capabilities = ["read"] }}\n'
        )
        _bao_request(cfg, "PUT", "/v1/sys/policies/acl/backend-provider-reader", {"policy": policy_hcl}, token=root_token)
        _bao_request(cfg, "POST", "/v1/sys/auth/cert", {"type": "cert"}, token=root_token)

        ca_pem = (cfg.paths.pki_dir / "ca.crt").read_text(encoding="utf-8")
        _bao_request(
            cfg, "POST", f"/v1/auth/cert/certs/{cert_role}",
            {
                "certificate": ca_pem,
                "token_policies": ["backend-provider-reader"],
                "allowed_uri_sans": [spiffe_san],
                "token_ttl": 300,
                "token_max_ttl": 900,
            },
            token=root_token,
        )

        # Create replacement operator policy (operator issues short-lived token manually when needed)
        op_policy = (cfg.repo_root / "templates/security/bao-policy-operator.hcl").read_text(encoding="utf-8")
        _bao_request(cfg, "PUT", "/v1/sys/policies/acl/booeluo-operator", {"policy": op_policy}, token=root_token)

        # Revoke initial root token (zero long-lived root token retained)
        rcode, _ = _bao_request(cfg, "POST", "/v1/auth/token/revoke-self", token=root_token)
        root_revoked = rcode in (200, 204)
        return {"initialized": True, "sealed": False, "root_token_revoked": root_revoked, "shares_file": str(shares_path)}


def unseal_locked(cfg: LoadedConfig, shares_path: Path) -> dict[str, Any]:
    _validate_private_file(shares_path)
    st = status(cfg)
    if not st["initialized"]:
        raise OpenBaoError("OpenBao is not initialized; run `booeluo-ctl openbao init` explicitly")
    if not st["sealed"]:
        return {"initialized": True, "sealed": False, "action": "already_unsealed"}
    plaintext = _gpg_decrypt(cfg, shares_path.read_bytes())
    data = json.loads(plaintext.decode("utf-8"))
    shares = data.get("shares") or []
    threshold = int(data.get("threshold", 3))
    if len(shares) < threshold:
        raise OpenBaoError("encrypted shares file contains fewer shares than threshold")
    last_body: dict[str, Any] = {}
    for share in shares[:threshold]:
        code, last_body = _bao_request(cfg, "POST", "/v1/sys/unseal", {"key": share})
        if code != 200:
            raise OpenBaoError(f"OpenBao unseal failed (HTTP {code})")
    if last_body.get("sealed", True):
        raise OpenBaoError("OpenBao remained sealed after submitting threshold shares")
    return {"initialized": True, "sealed": False, "action": "unsealed"}


def unseal(cfg: LoadedConfig) -> dict[str, Any]:
    delegated = _delegate(cfg, "unseal")
    if delegated is not None:
        return {"delegated": True, "exit_code": delegated}
    unseal_dir = cfg.paths.unseal_dir
    _validate_private_dir(unseal_dir)
    shares_path = unseal_dir / "shares.json.gpg"
    if not shares_path.is_file():
        raise OpenBaoError(f"missing encrypted OpenBao shares: {shares_path}")
    lock_path = unseal_dir / ".lock"
    with open(lock_path, "a+") as lockf:
        os.chmod(lock_path, 0o600)
        fcntl.flock(lockf.fileno(), fcntl.LOCK_EX)
        return unseal_locked(cfg, shares_path)
