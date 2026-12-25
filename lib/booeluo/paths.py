"""Resolve and protect the platform's host paths.

secrets_dir  persistent, 0700 dir / 0600 files: everything that must survive a reboot
runtime_dir  tmpfs, 0700: staged leaf certificates, sockets and per-boot files
data_dir     persistent service data, PKI state and generated non-secret state
rendered_dir generated Quadlets and non-secret configuration
"""

from __future__ import annotations

import os
import re
import stat
import subprocess
from dataclasses import dataclass
from pathlib import Path

_VAR_RE = re.compile(r"\$\{([A-Za-z_.]+)(?::-([^{}]*))?\}|\$([A-Za-z_]+)")
_ENV_ALLOWED = ("HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME")
# Quadlet and `podman -v` split on ':' and systemd expands '%'; reject instead of quoting.
_SAFE_PATH_RE = re.compile(r"^/[A-Za-z0-9/_.@+-]+$")


class PathError(RuntimeError):
    """Raised when a host path is missing, unsafe or badly protected."""


@dataclass
class ResolvedPaths:
    secrets_dir: Path
    runtime_dir: Path
    data_dir: Path
    rendered_dir: Path
    pki_dir: Path
    clamav_signatures_dir: Path


def expand(raw: str, *, label: str, refs: dict[str, Path] | None = None, base: Path | None = None) -> Path:
    """Expand ~, $VAR, ${VAR}, ${VAR:-default} and ${paths.x}; the result is absolute."""

    def sub(match: re.Match[str]) -> str:
        name = match.group(1) or match.group(3)
        if name.startswith("paths."):
            key = name.removeprefix("paths.")
            if not refs or key not in refs:
                raise PathError(f"{label}: unknown reference ${{{name}}}")
            return str(refs[key])
        if name not in _ENV_ALLOWED:
            raise PathError(f"{label}: unsupported variable {name!r} (allowed: {', '.join(_ENV_ALLOWED)})")
        value = os.environ.get(name, "")
        if name == "HOME" and not value:
            value = str(Path.home())
        if name == "XDG_RUNTIME_DIR" and not value:
            value = f"/run/user/{os.getuid()}"
        if value:
            return value
        if match.group(2) is None:
            raise PathError(f"{label}: ${name} is not set")
        return match.group(2)

    text = raw.strip()
    # A default may itself start with $HOME, e.g. ${XDG_DATA_HOME:-$HOME/.local/share}.
    text = _VAR_RE.sub(sub, text.replace(":-$HOME", f":-{Path.home()}"))
    if text == "~" or text.startswith("~/"):
        text = str(Path.home()) + text[1:]
    path = Path(text)
    if not path.is_absolute():
        if base is None:
            raise PathError(f"{label} must be an absolute path, got {raw!r}")
        path = base / path
    path = Path(os.path.normpath(path))
    if not _SAFE_PATH_RE.match(str(path)):
        raise PathError(f"{label} contains unsupported characters: {str(path)!r}")
    return path


def is_within(path: Path, parent: Path) -> bool:
    path, parent = Path(os.path.realpath(path)), Path(os.path.realpath(parent))
    return path == parent or parent in path.parents


def reject_inside_repo(path: Path, repo_root: Path, label: str) -> None:
    if is_within(path, repo_root):
        raise PathError(f"{label} must be outside the Git working tree: {path}")


def ensure_private_dir(path: Path, label: str = "directory") -> Path:
    """Create a 0700 directory, or verify that an existing one is owned and private."""
    if path.is_symlink():
        raise PathError(f"{label} must not be a symlink: {path}")
    if not path.exists():
        path.mkdir(parents=True, mode=0o700)
        os.chmod(path, 0o700)
    check_private_dir(path, label)
    return path


def check_private_dir(path: Path, label: str = "directory") -> None:
    try:
        info = path.lstat()
    except FileNotFoundError:
        raise PathError(f"{label} does not exist: {path}") from None
    if not stat.S_ISDIR(info.st_mode):
        raise PathError(f"{label} must be a real directory, not a symlink or file: {path}")
    if info.st_uid != os.getuid():
        raise PathError(f"{label} is not owned by the current user: {path}")
    if info.st_mode & 0o077:
        raise PathError(f"{label} must be mode 0700 (is {info.st_mode & 0o777:04o}): chmod 700 {path}")


def check_private_file(path: Path, label: str = "file") -> None:
    try:
        info = path.lstat()
    except FileNotFoundError:
        raise PathError(f"{label} does not exist: {path}") from None
    if not stat.S_ISREG(info.st_mode):
        raise PathError(f"{label} must be a regular file, not a symlink: {path}")
    if info.st_uid != os.getuid():
        raise PathError(f"{label} is not owned by the current user: {path}")
    if info.st_mode & 0o077:
        raise PathError(f"{label} must be mode 0600 (is {info.st_mode & 0o777:04o}): chmod 600 {path}")


def write_file(path: Path, data: bytes | str, mode: int = 0o600) -> None:
    """Write in place (bind mounts keep the inode) without ever widening permissions.

    An unchanged file is left alone, so restaging never disturbs a running container."""
    raw = data.encode("utf-8") if isinstance(data, str) else data
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    if path.is_file() and not path.is_symlink() and path.stat().st_mode & 0o777 == mode and path.read_bytes() == raw:
        return
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC | os.O_NOFOLLOW, mode)
    with os.fdopen(fd, "wb") as handle:
        os.fchmod(handle.fileno(), mode)
        handle.write(raw)


def is_tmpfs(path: Path) -> bool:
    probe = path
    while not probe.exists() and probe != probe.parent:
        probe = probe.parent
    out = subprocess.run(["stat", "-f", "-c", "%T", str(probe)], capture_output=True, text=True, check=False)
    return out.stdout.strip() in ("tmpfs", "ramfs")


def read_env_value(path: Path, keys: tuple[str, ...], label: str) -> str:
    """Read one value from a private KEY=VALUE file without evaluating it."""
    check_private_file(path, label)
    for line in path.read_text(encoding="utf-8").splitlines():
        key, sep, value = line.strip().partition("=")
        if sep and key.strip() in keys:
            value = value.strip().strip("'\"")
            if value:
                if re.search(r"\s", value):
                    raise PathError(f"{label}: {key.strip()} in {path} contains whitespace")
                return value
    raise PathError(f"{label}: {' or '.join(keys)} is missing or empty in {path}")
