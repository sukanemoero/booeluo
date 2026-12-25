"""Shared Quadlet builder: every container gets the same hardening from one place."""

from __future__ import annotations

from pathlib import Path
from typing import Iterable

from .paths import write_file
from .schema import LoadedConfig

# Without this every unit waits up to 90 s for network-online.target, which some hosts never reach.
QUADLET = "[Quadlet]\nDefaultDependencies=false\n\n"


def apply_tokens(template: str, tokens: dict[str, str]) -> str:
    for key, value in tokens.items():
        template = template.replace(f"@{key}@", value)
    return template


def env_lines(pairs: Iterable[tuple[str, str]]) -> str:
    return "".join(f"{key}={value}\n" for key, value in pairs)


def egress_network(cfg: LoadedConfig) -> str:
    return f"{cfg.platform['name']}-egress"


def networks(cfg: LoadedConfig, unit: str) -> list[str]:
    """The platform network has no route out; only units that need one also join egress."""
    names = [cfg.platform["network_name"]]
    if cfg.needs_egress(unit):
        names.append(egress_network(cfg))
    return names


def network_unit(cfg: LoadedConfig, name: str, *, internal: bool) -> str:
    pname = cfg.platform["name"]
    return (
        f"{QUADLET}[Unit]\nDescription=Booeluo {'internal' if internal else 'egress'} network ({pname})\n\n"
        f"[Network]\nNetworkName={name}\nDriver=bridge\n"
        + ("Internal=true\n" if internal else "")
        + f"Label=io.booeluo.platform={pname}\n"
    )


def volume_unit(cfg: LoadedConfig, name: str, description: str) -> str:
    """VolumeName keeps the name the fail-closed secret guard looks up."""
    return (
        f"{QUADLET}[Unit]\nDescription={description}\n\n"
        f"[Volume]\nVolumeName={name}\nLabel=io.booeluo.platform={cfg.platform['name']}\n"
    )


def container_unit(
    cfg: LoadedConfig,
    name: str,
    *,
    description: str,
    image: str,
    service: str,
    body: list[str],
    memory: str,
    pids: int | str,
    cpus: int | str,
    uid: int = 1000,
    nets: list[str] | None = None,
    after: Iterable[str] = (),
    alias: str = "",
    args: str = "",
    labels: Iterable[str] = (),
    header: str = "",
    start_timeout: int = 60,
) -> str:
    """Render one unit. There is no [Install] section: certificates live on tmpfs, so
    after a reboot `make up` must stage them before any container can start."""
    pname = cfg.platform["name"]
    deps = " ".join([*(f"{n}-network.service" for n in nets or []), *after])
    lines = [header] if header else []
    lines += [f"{QUADLET}[Unit]", f"Description={description}"]
    if deps:
        lines += [f"Wants={deps}", f"After={deps}"]
    lines += [
        "", "[Container]", f"ContainerName={name}", f"Image={image}", "Pull=never", "LogDriver=journald",
        f"Label=io.booeluo.platform={pname}", f"Label=io.booeluo.service={service}",
        *(f"Label={label}" for label in labels),
        *([f"Network={n}.network" for n in nets] if nets else ["Network=none"]),
        f"User={uid}:{uid}", f"UserNS=keep-id:uid={uid},gid={uid}",
        "ReadOnly=true", "DropCapability=ALL", "NoNewPrivileges=true",
        *body,
        "PodmanArgs=" + " ".join(filter(None, [
            f"--network-alias={alias}" if alias else "", args, "--read-only-tmpfs=false", "--ulimit=core=0:0",
            f"--pids-limit={pids}", f"--memory={memory}", f"--memory-swap={memory}", f"--cpus={cpus}",
        ])),
        "", "[Service]", "Restart=on-failure", "RestartSec=5", f"TimeoutStartSec={start_timeout}", "",
    ]
    return "\n".join(lines)


class Output:
    """Collects what one renderer wrote."""

    def __init__(self, out_dir: Path) -> None:
        self.quadlet = out_dir / "quadlet"
        self.configs = out_dir / "configs"
        self.units: list[str] = []
        self.files: list[str] = []

    def unit(self, name: str, text: str) -> None:
        write_file(self.quadlet / name, text, 0o644)
        self.units.append(name)

    def config(self, rel: str, text: str, mode: int = 0o644) -> Path:
        path = self.configs / rel
        write_file(path, text, mode)
        self.files.append(rel)
        return path

    def result(self) -> dict[str, list[str]]:
        return {"units": self.units, "configs": self.files}
