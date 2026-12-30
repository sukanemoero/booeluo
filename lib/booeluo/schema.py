"""Strict configuration validation, topology resolution, and drift checks."""

from __future__ import annotations

import ipaddress
import re
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any
from urllib.parse import urlparse

from .constants import (
    ALIAS_RE,
    BACKEND_ALL_ROLES,
    BACKEND_WORKERS,
    CORE_MAX_UPLOAD_CEILING,
    DEFAULT_RELEASE,
    DEV_SERVICE_IMAGES,
    IDENT_RE,
    IMAGE_REF_RE,
    MAX_NATS_BACKENDS,
    HOST_RE,
    NAME_RE,
    ORG_RE,
    PINNED_IMAGE_RE,
    PULL_POLICIES,
    SCOPE_RE,
    SPIFFE_RE,
    WORKERS_NEEDING_BOORU,
)
from .images import ImageResolutionError, ImageSpec, ResolvedImage, build_image_specs, is_immutable_ref, load_deployed_resolved_images, load_resolved_state
from .lockfile import ImageLock, load_lockfile
from .paths import PathError, ResolvedPaths, expand, reject_inside_repo
from .yaml_lite import load_config_file


SIZE_RE = re.compile(r"[1-9][0-9]*([kKmMgGtT][bB]?)?")
CPUS_RE = re.compile(r"[0-9]+(\.[0-9]+)?")
COUNT_RE = re.compile(r"[1-9][0-9]*")


class ConfigError(ValueError):
    """Raised on invalid booeluo.yaml configuration."""


# Keys of the v0.1.0 layout and where they went.
RENAMED_KEYS = {
    "platform.data_dir": "moved to paths.data_dir",
    "platform.runtime_dir": "moved to paths.runtime_dir (tmpfs only; durable secrets live in paths.secrets_dir)",
    "platform.config_out_dir": "moved to paths.rendered_dir",
    "pki.mode": "replaced by pki.provider (openbao_pki | external | local_bootstrap)",
    "ingress.tls_email": "tls_mode acme was replaced by cf_dns",
    "services.security.keycloak_public_url": "renamed to keycloak_url",
    "services.security.unseal_dir": "unseal shares are owned by booeluo-security",
    "services.security.enable_step_ca": "step-ca is owned by booeluo-security",
    "services.security.openbao_cert_role": "fixed by the delegated workload role backend-provider-reader",
    "services.security.db_user": "fixed to keycloak",
    "services.security.database": "fixed to keycloak",
}
PG_KEYS = {
    "mode", "sslmode", "auth_mode", "max_conns", "password_file", "migrator_password_file", "version", "image_ref",
    "image", "imagePullPolicy",
    "port", "alias", "memory", "cpus", "pids_limit", "storage", "pgvector", "host", "ca_file",
}
NATS_KEYS = {
    "mode", "organization", "max_memory_store", "max_file_store", "image_ref", "image", "imagePullPolicy",
    "port", "alias", "memory", "cpus", "pids_limit", "encryption", "jetstream_key_file", "url", "ca_file",
}
SECTIONS = ("schema_version", "platform", "paths", "pki", "ingress", "edge", "mesh", "infrastructure", "services")


@dataclass
class LoadedConfig:
    source_path: Path
    repo_root: Path
    raw: dict[str, Any]
    lock: ImageLock | None
    paths: ResolvedPaths
    warnings: list[str] = field(default_factory=list)
    ports: dict[int, str] = field(default_factory=dict)  # published host port -> owner
    resolved_images: dict[str, ResolvedImage] = field(default_factory=dict)

    def image_specs(self) -> dict[str, ImageSpec]:
        return build_image_specs(self)

    def resolved_ref(self, key: str) -> str:
        """Return an immutable image reference for rendering/starting.

        Order:
        1. In-memory resolved image (from `resolve_images` in current invocation).
        2. Persisted `deployment-state.json` / `resolved-images.json` matching the requested ref.
        3. The requested ref directly ONLY if it is already immutable (`@sha256:` or `sha256:`).
        Otherwise fails closed with ImageResolutionError.
        """
        if key in self.resolved_images:
            return self.resolved_images[key].resolved_reference
        spec = self.image_specs().get(key)
        if spec is None:
            raise ImageResolutionError(f"unknown image key {key!r}")
        for source in (load_resolved_state(self), load_deployed_resolved_images(self)):
            entry = source.get(key)
            if entry and entry.requested == spec.requested and is_immutable_ref(entry.resolved_reference):
                return entry.resolved_reference
        if is_immutable_ref(spec.requested):
            return spec.requested
        raise ImageResolutionError(
            f"image {key!r} ({spec.requested}) is not yet resolved to an immutable digest or local image ID; "
            "run `make pull` or `make sync`"
        )

    @property
    def platform(self) -> dict[str, Any]:
        return self.raw["platform"]

    @property
    def pki(self) -> dict[str, Any]:
        return self.raw["pki"]

    @property
    def ingress(self) -> dict[str, Any]:
        return self.raw["ingress"]

    @property
    def edge(self) -> dict[str, Any]:
        return self.raw["edge"]

    @property
    def mesh(self) -> dict[str, Any]:
        return self.raw["mesh"]

    @property
    def gateway(self) -> bool:
        """True when Caddy fronts the Frontend socket."""
        return self.ingress["enabled"] and self.ingress["mode"] == "gateway"

    @property
    def delegated_security(self) -> bool:
        security = self.services["security"]
        return security["enabled"] and security["mode"] == "delegated"

    @property
    def keycloak_internal_url(self) -> str:
        """Keycloak as dialled by containers; see issuer for the public name."""
        security = self.services["security"]
        if self.delegated_security:
            return f"https://{security['keycloak_alias']}:8443"
        return security["keycloak_internal_url"] or security["keycloak_url"]

    @property
    def openbao_internal_url(self) -> str:
        security = self.services["security"]
        if self.delegated_security:
            return f"https://{security['openbao_alias']}:8200"
        return security["openbao_internal_url"] or security["openbao_url"]

    @property
    def issuer(self) -> str:
        security = self.services["security"]
        base = self.ingress["public_origin"] if self.ingress["oidc_proxy"] else security["keycloak_url"]
        return f"{base}/realms/{security['keycloak_realm']}"

    @property
    def frontend_origin(self) -> str:
        """The origin browsers use for the Frontend."""
        if self.gateway:
            return self.ingress["public_origin"]
        return f"https://127.0.0.1:{self.services['frontend']['listen_port']}"

    @property
    def core_redirect_uri(self) -> str:
        core = self.services["core"]
        return f"https://{core['public_host']}:{core['port']}/core/auth/callback"

    def security_db_volume(self) -> str:
        security = self.services["security"]
        if security["postgres_instance"]:
            name = security["postgres_instance"]
            return f"{self.platform['name']}-pg-{name}" if self.pg_instances[name]["mode"] == "managed" else ""
        return f"systemd-{security['instance']}-db-data"

    def host_path(self, raw: str, label: str) -> Path:
        """Resolve a configured file path; relative paths start at the config file."""
        refs = {k: getattr(self.paths, k) for k in ("secrets_dir", "runtime_dir", "data_dir", "rendered_dir")}
        return expand(raw, label=label, refs=refs, base=self.source_path.resolve().parent)

    def needs_egress(self, unit: str) -> bool:
        """Which units also join the routable network. Everything else stays internal-only."""
        if unit == "caddy":
            return self.ingress["tls_mode"] == "cf_dns"
        if unit in ("cloudflared", "kuma-dp"):
            return True
        external_security = self.services["security"]["enabled"] and not self.delegated_security
        if external_security or self.platform["transport_mode"] == "explicit_proxy":
            return True
        if unit == "core":
            return self.pg_instances[self.services["core"]["postgres_instance"]]["mode"] == "external"
        if unit == "backend":
            backend = self.services["backend"]
            nats = [backend["nats_instance"], *(b["instance"] for b in backend["extra_nats_bindings"].values())]
            return (
                self.pg_instances[backend["postgres_instance"]]["mode"] == "external"
                or any(self.nats_instances[n]["mode"] == "external" for n in nats)
                or bool(backend["overlay_file"])
                or "worker-vision" in backend["workers"]
            )
        return False

    @property
    def pg_instances(self) -> dict[str, dict[str, Any]]:
        return self.raw["infrastructure"]["postgres"]["instances"]

    @property
    def nats_instances(self) -> dict[str, dict[str, Any]]:
        return self.raw["infrastructure"]["nats"]["instances"]

    @property
    def services(self) -> dict[str, dict[str, Any]]:
        return self.raw["services"]

    def managed_pg(self) -> dict[str, dict[str, Any]]:
        return {k: v for k, v in self.pg_instances.items() if v["mode"] == "managed"}

    def managed_nats(self) -> dict[str, dict[str, Any]]:
        return {k: v for k, v in self.nats_instances.items() if v["mode"] == "managed"}

    def pg_endpoint(self, name: str) -> tuple[str, int, str]:
        """Return (host, port, mode) for a named PostgreSQL instance."""
        inst = self.pg_instances[name]
        if inst["mode"] == "external":
            return inst["host"], int(inst["port"]), "external"
        return inst["alias"], 5432, "managed"

    def nats_endpoint(self, name: str) -> tuple[str, str]:
        """Return (url, mode) for a named NATS JetStream instance."""
        inst = self.nats_instances[name]
        if inst["mode"] == "external":
            return inst["url"], "external"
        return f"tls://{inst['alias']}:4222", "managed"

    def label_flag(self, shared: bool = False) -> str:
        mode = self.platform["selinux_label_mode"]
        if mode == "none":
            return ""
        if mode == "z":
            return ",z" if shared else ",Z"
        # auto: Podman handles :z/:Z safely as no-ops when SELinux is disabled
        return ",z" if shared else ",Z"


def _require_bool(val: Any, label: str) -> bool:
    if not isinstance(val, bool):
        raise ConfigError(f"{label} must be a boolean")
    return val


def _require_port(val: Any, label: str) -> int:
    if not isinstance(val, int) or isinstance(val, bool) or not (1024 <= val <= 65535):
        raise ConfigError(f"{label} must be an integer between 1024 and 65535 (got {val!r})")
    return val


def _require_https_url(val: Any, label: str) -> str:
    if not isinstance(val, str) or not val:
        raise ConfigError(f"{label} must be a non-empty HTTPS URL")
    u = urlparse(val)
    if u.scheme != "https" or not u.hostname:
        raise ConfigError(f"{label} must use https:// with a valid hostname (got {val!r})")
    return val.rstrip("/")


def _require_choice(val: Any, choices: tuple[str, ...], label: str) -> str:
    if val not in choices:
        raise ConfigError(f"{label} must be one of {choices}, got {val!r}")
    return str(val)


def _section(name: str, defaults: dict[str, Any], raw: Any) -> dict[str, Any]:
    """Merge user values over defaults; a misspelt key must never be ignored silently."""
    raw = raw or {}
    if not isinstance(raw, dict):
        raise ConfigError(f"{name} must be a mapping")
    for key in raw:
        if key not in defaults:
            hint = RENAMED_KEYS.get(f"{name}.{key}")
            raise ConfigError(f"unknown key {name}.{key}" + (f": {hint}" if hint else ""))
    return _merge_defaults(defaults, raw)


def _require_pinned(val: Any, label: str) -> str:
    if not PINNED_IMAGE_RE.match(str(val or "")):
        raise ConfigError(f"{label} must be a full image reference pinned by digest (<image>@sha256:<64 hex>)")
    return str(val)


def _reject_control_characters(value: Any, label: str) -> None:
    """A line break in any value could add lines to a rendered unit, env file or OpenSSL request."""
    if isinstance(value, dict):
        for key, item in value.items():
            _reject_control_characters(str(key), label)
            _reject_control_characters(item, f"{label}.{key}" if label else str(key))
    elif isinstance(value, list):
        for item in value:
            _reject_control_characters(item, label)
    elif isinstance(value, str) and any(ord(ch) < 32 or ord(ch) == 127 for ch in value):
        raise ConfigError(f"{label} contains a control character")


def _require_match(pattern: re.Pattern[str], val: Any, label: str) -> None:
    if not pattern.fullmatch(str(val)):
        raise ConfigError(f"invalid {label}: {val!r}")


def _check_limits(inst: dict[str, Any], label: str) -> None:
    _require_match(SIZE_RE, inst["memory"], f"{label}.memory")
    _require_match(CPUS_RE, inst["cpus"], f"{label}.cpus")
    _require_match(COUNT_RE, inst["pids_limit"], f"{label}.pids_limit")


def _env_value(val: Any, label: str) -> str:
    """Values written into env files or Caddyfiles must stay a single harmless token."""
    text = str(val or "")
    if any(ch.isspace() or ch in "\"'`{}\\$" for ch in text):
        raise ConfigError(f"{label} contains whitespace or quoting characters")
    return text


def _merge_defaults(defaults: dict[str, Any], raw: dict[str, Any]) -> dict[str, Any]:
    out = dict(defaults)
    for k, v in raw.items():
        if isinstance(v, dict) and isinstance(out.get(k), dict):
            out[k] = _merge_defaults(out[k], v)
        else:
            out[k] = v
    return out


def _validate_image_spec(image: Any, policy: Any, label: str) -> tuple[str, str]:
    img = str(image or "").strip()
    pol = str(policy or "").strip()
    if img and not IMAGE_REF_RE.match(img):
        raise ConfigError(f"{label}.image: invalid image reference {img!r}")
    if pol and pol not in PULL_POLICIES:
        raise ConfigError(f"{label}.imagePullPolicy must be one of {', '.join(PULL_POLICIES)}, got {pol!r}")
    return img, pol


def _validate_image_block(label: str, raw_block: Any) -> dict[str, str]:
    block = _section(label, {"image": "", "imagePullPolicy": ""}, raw_block)
    img, pol = _validate_image_spec(block["image"], block["imagePullPolicy"], label)
    return {"image": img, "imagePullPolicy": pol}


def load_and_validate_config(
    config_path: Path,
    repo_root: Path,
    *,
    allow_pending_digests: bool = False,
    lock_override: Path | None = None,
) -> LoadedConfig:
    raw = load_config_file(config_path)
    if raw.get("schema_version") != 1:
        raise ConfigError("schema_version must be 1")

    _reject_control_characters(raw, "")
    for key in raw:
        if key not in SECTIONS:
            raise ConfigError(f"unknown section {key!r}")

    warnings: list[str] = []

    platform = _section(
        "platform",
        {
            "name": "booeluo",
            "domain": "booeluo.local",
            "release": DEFAULT_RELEASE,
            "channel": "stable",
            "lock_file": "",
            "imagePullPolicy": "",
            "autostart": True,
            "network_name": "booeluo-internal",
            "transport_mode": "native_tls",
            "explicit_proxy_url": "",
            "selinux_label_mode": "auto",
        },
        raw.get("platform"),
    )
    if not NAME_RE.match(str(platform["name"])):
        raise ConfigError(f"invalid platform.name: {platform['name']!r}")
    if not NAME_RE.match(str(platform["network_name"])):
        raise ConfigError(f"invalid platform.network_name: {platform['network_name']!r}")
    _require_match(HOST_RE, platform["domain"], "platform.domain")
    _require_bool(platform["autostart"], "platform.autostart")
    _require_choice(platform["channel"], ("stable", "dev"), "platform.channel")
    _, platform["imagePullPolicy"] = _validate_image_spec("", platform["imagePullPolicy"], "platform")
    _require_choice(platform["transport_mode"], ("native_tls", "explicit_proxy"), "platform.transport_mode")
    _require_choice(platform["selinux_label_mode"], ("auto", "z", "none"), "platform.selinux_label_mode")
    if platform["transport_mode"] == "explicit_proxy":
        proxy = _env_value(platform["explicit_proxy_url"], "platform.explicit_proxy_url")
        u = urlparse(proxy)
        if u.scheme not in ("http", "https") or not u.hostname:
            raise ConfigError("platform.explicit_proxy_url must be a valid http(s) URL when transport_mode=explicit_proxy")

    paths_raw = _section(
        "paths",
        {
            "secrets_dir": "${XDG_DATA_HOME:-$HOME/.local/share}/" + platform["name"] + "/secrets",
            "runtime_dir": "${XDG_RUNTIME_DIR}/" + platform["name"],
            "data_dir": "${XDG_DATA_HOME:-$HOME/.local/share}/" + platform["name"],
            "rendered_dir": "rendered/" + platform["name"],
        },
        raw.get("paths"),
    )

    pki = _section(
        "pki",
        {
            "provider": "openbao_pki",
            "organization": "booeluo-local",
            "spiffe_trust_domain": "security.example.internal",
            "ca_days": 1825,
            "leaf_days": 90,
            "dir": "",
        },
        raw.get("pki"),
    )
    _require_match(HOST_RE, pki["spiffe_trust_domain"], "pki.spiffe_trust_domain")
    _require_choice(pki["provider"], ("openbao_pki", "external", "local_bootstrap"), "pki.provider")
    if not ORG_RE.match(str(pki["organization"])):
        raise ConfigError(f"invalid pki.organization: {pki['organization']!r}")
    if not isinstance(pki["ca_days"], int) or not (30 <= pki["ca_days"] <= 3650):
        raise ConfigError("pki.ca_days must be 30..3650")
    if not isinstance(pki["leaf_days"], int) or not (1 <= pki["leaf_days"] <= 397):
        raise ConfigError("pki.leaf_days must be 1..397")

    ingress = _section(
        "ingress",
        {
            "enabled": True,
            "mode": "gateway",
            "bind_host": "127.0.0.1",
            "http_port": 8080,
            "https_port": 8443,
            "tls_mode": "http",
            "public_origin": "http://127.0.0.1:8080",
            "publish_root_ca": False,
            "oidc_proxy": False,
            "cert_file": "",
            "key_file": "",
            "image": "",
            "imagePullPolicy": "",
            "caddy_image_override": "",
            "cf_dns": {"env_file": ".env"},
            "cloudflare": {"behind_proxy": False, "trusted_proxies": []},
        },
        raw.get("ingress"),
    )
    _section("ingress.cf_dns", {"env_file": ""}, ingress["cf_dns"])
    _section("ingress.cloudflare", {"behind_proxy": False, "trusted_proxies": []}, ingress["cloudflare"])
    for key in ("enabled", "publish_root_ca", "oidc_proxy"):
        _require_bool(ingress[key], f"ingress.{key}")
    _require_choice(ingress["mode"], ("disabled", "idle", "gateway"), "ingress.mode")
    if ingress["mode"] == "disabled":
        ingress["enabled"] = False
    _require_port(ingress["http_port"], "ingress.http_port")
    _require_port(ingress["https_port"], "ingress.https_port")
    _require_choice(ingress["tls_mode"], ("http", "internal_ca", "manual", "cf_dns"), "ingress.tls_mode")
    try:
        ipaddress.ip_address(str(ingress["bind_host"]))
    except ValueError:
        raise ConfigError("ingress.bind_host must be an IP address") from None
    if ingress["enabled"] and ingress["tls_mode"] == "http" and not ipaddress.ip_address(str(ingress["bind_host"])).is_loopback:
        raise ConfigError("ingress.tls_mode=http listens on loopback only; choose another tls_mode to use a different bind_host")
    origin = urlparse(_env_value(ingress["public_origin"], "ingress.public_origin"))
    if origin.scheme not in ("http", "https") or not origin.hostname or origin.path not in ("", "/") or origin.query:
        raise ConfigError("ingress.public_origin must be an http(s) origin without a path")
    ingress["public_origin"] = f"{origin.scheme}://{origin.netloc}"
    gateway = ingress["enabled"] and ingress["mode"] == "gateway"
    if origin.scheme == "http" and origin.hostname not in ("127.0.0.1", "localhost", "::1"):
        raise ConfigError("ingress.public_origin may use http:// only for loopback; browsers need HTTPS elsewhere")
    if gateway and ingress["tls_mode"] != "http" and origin.scheme != "https":
        raise ConfigError(f"ingress.public_origin must use https:// when ingress.tls_mode={ingress['tls_mode']}")
    if ingress["caddy_image_override"]:
        _require_pinned(ingress["caddy_image_override"], "ingress.caddy_image_override")
    ingress["image"], ingress["imagePullPolicy"] = _validate_image_spec(ingress["image"], ingress["imagePullPolicy"], "ingress")
    if ingress["enabled"] and ingress["tls_mode"] == "cf_dns":
        try:
            ipaddress.ip_address(origin.hostname)
        except ValueError:
            pass
        else:
            raise ConfigError("ingress.tls_mode=cf_dns needs a DNS name in ingress.public_origin, not an IP address")
        if "." not in origin.hostname:
            raise ConfigError("ingress.tls_mode=cf_dns needs a public DNS name in ingress.public_origin")
        if not (ingress["caddy_image_override"] or ingress["image"]):
            raise ConfigError(
                "ingress.tls_mode=cf_dns needs a Caddy with the Cloudflare plugin: "
                "run `make build-caddy` and set ingress.image (or ingress.caddy_image_override)"
            )
        if not ingress["cf_dns"]["env_file"]:
            raise ConfigError("ingress.cf_dns.env_file is required when ingress.tls_mode=cf_dns")
    if ingress["enabled"] and ingress["tls_mode"] == "manual" and not (ingress["cert_file"] and ingress["key_file"]):
        raise ConfigError("ingress.cert_file and ingress.key_file are required when ingress.tls_mode=manual")
    if ingress["oidc_proxy"] and (origin.scheme != "https" or not gateway):
        raise ConfigError("ingress.oidc_proxy needs ingress.mode=gateway and an https:// ingress.public_origin")
    cloudflare = ingress["cloudflare"]
    _require_bool(cloudflare["behind_proxy"], "ingress.cloudflare.behind_proxy")
    if not isinstance(cloudflare["trusted_proxies"], list):
        raise ConfigError("ingress.cloudflare.trusted_proxies must be a list of CIDR ranges")
    for cidr in cloudflare["trusted_proxies"]:
        try:
            net = ipaddress.ip_network(str(cidr))
        except ValueError:
            raise ConfigError(f"ingress.cloudflare.trusted_proxies: invalid CIDR range {cidr!r}") from None
        if net.prefixlen == 0:
            raise ConfigError("ingress.cloudflare.trusted_proxies must not trust every address")
    if cloudflare["behind_proxy"] != bool(cloudflare["trusted_proxies"]):
        raise ConfigError("ingress.cloudflare.behind_proxy and a non-empty trusted_proxies must be set together")

    edge_raw = _section("edge", {"cloudflared": {}}, raw.get("edge"))
    cloudflared = _section(
        "edge.cloudflared",
        {"enabled": False, "image": "", "imagePullPolicy": "", "image_digest": "", "env_file": ".env"},
        edge_raw["cloudflared"],
    )
    _require_bool(cloudflared["enabled"], "edge.cloudflared.enabled")
    cloudflared["image"], cloudflared["imagePullPolicy"] = _validate_image_spec(
        cloudflared["image"], cloudflared["imagePullPolicy"], "edge.cloudflared"
    )
    if cloudflared["enabled"]:
        if cloudflared["image_digest"]:
            _require_pinned(cloudflared["image_digest"], "edge.cloudflared.image_digest")
        if not (cloudflared["image"] or cloudflared["image_digest"]):
            raise ConfigError("edge.cloudflared.image (or image_digest) is required when edge.cloudflared.enabled=true")
        if not cloudflared["env_file"]:
            raise ConfigError("edge.cloudflared.env_file is required when edge.cloudflared.enabled=true")
        if not gateway:
            raise ConfigError("edge.cloudflared needs ingress.enabled=true and ingress.mode=gateway as its origin")
        if origin.scheme != "https":
            raise ConfigError("edge.cloudflared needs the tunnel's https:// hostname in ingress.public_origin")

    mesh = _section(
        "mesh",
        {
            "enabled": False,
            "provider": "none",
            "mode": "explicit_proxy",
            "control_plane_url": "",
            "image": "",
            "imagePullPolicy": "",
            "kuma_image_digest": "",
            "zone": "default",
        },
        raw.get("mesh"),
    )
    _require_bool(mesh["enabled"], "mesh.enabled")
    _require_choice(mesh["provider"], ("none", "kuma"), "mesh.provider")
    mesh["image"], mesh["imagePullPolicy"] = _validate_image_spec(mesh["image"], mesh["imagePullPolicy"], "mesh")
    if mesh["mode"] != "explicit_proxy":
        raise ConfigError("mesh.mode must be explicit_proxy; transparent interception is not supported under rootless Podman")
    if mesh["enabled"]:
        if mesh["provider"] != "kuma":
            raise ConfigError("mesh.enabled=true requires mesh.provider=kuma")
        if mesh["kuma_image_digest"]:
            _require_pinned(mesh["kuma_image_digest"], "mesh.kuma_image_digest")
        if not (mesh["image"] or mesh["kuma_image_digest"]):
            raise ConfigError("mesh.image (or kuma_image_digest) is required when mesh.enabled=true")
        _require_https_url(_env_value(mesh["control_plane_url"], "mesh.control_plane_url"), "mesh.control_plane_url")
        if not NAME_RE.match(str(mesh["zone"])):
            raise ConfigError("invalid mesh.zone")
        if platform["transport_mode"] != "explicit_proxy":
            raise ConfigError("mesh.enabled=true requires platform.transport_mode=explicit_proxy")
        warnings.append("mesh.kuma is UNQUALIFIED: do not use it in production")

    # Infrastructure: PostgreSQL
    infra_raw = raw.get("infrastructure") or {}
    pg_block = infra_raw.get("postgres") or {}
    pg_defaults = _merge_defaults(
        {
            "mode": "managed", "sslmode": "verify-full", "auth_mode": "cert", "max_conns": 16,
            "password_file": "", "migrator_password_file": "",
        },
        pg_block.get("defaults") or {},
    )
    pg_raw_instances = pg_block.get("instances") or {}
    if not isinstance(pg_raw_instances, dict) or not pg_raw_instances:
        raise ConfigError("infrastructure.postgres.instances must define at least one instance")
    pg_instances: dict[str, dict[str, Any]] = {}
    for name, body in pg_raw_instances.items():
        if not NAME_RE.match(name):
            raise ConfigError(f"invalid PostgreSQL instance name: {name!r}")
        inst = _merge_defaults(pg_defaults, body or {})
        if unknown := set(inst) - PG_KEYS:
            raise ConfigError(f"unknown key postgres.{name}: {', '.join(sorted(unknown))}")
        _require_choice(inst["mode"], ("managed", "external"), f"postgres.{name}.mode")
        inst["image"], inst["imagePullPolicy"] = _validate_image_spec(
            inst.get("image", ""), inst.get("imagePullPolicy", ""), f"postgres.{name}"
        )
        _require_choice(str(inst.get("version", "18")), ("17", "18"), f"postgres.{name}.version")
        inst["version"] = str(inst.get("version", "18"))
        _require_choice(inst["sslmode"], ("verify-full",), f"postgres.{name}.sslmode")
        _require_choice(inst["auth_mode"], ("cert", "scram"), f"postgres.{name}.auth_mode")
        if inst["mode"] == "managed":
            inst["port"] = _require_port(inst.get("port", 5432), f"postgres.{name}.port")
            default_alias = f"{platform['name']}-pg-{name}"
            inst["alias"] = str(inst.get("alias") or default_alias)
            if not ALIAS_RE.match(inst["alias"]):
                raise ConfigError(f"invalid postgres.{name}.alias: {inst['alias']!r}")
            default_img = "postgres-17" if inst["version"] == "17" else ("postgres-18-pgvector" if inst.get("pgvector") else "postgres-18")
            inst["image_ref"] = str(inst.get("image_ref") or default_img)
            inst["storage"] = _require_choice(inst.get("storage", "persistent"), ("persistent", "tmpfs"), f"postgres.{name}.storage")
            inst.setdefault("memory", "1g")
            inst.setdefault("cpus", 2)
            inst.setdefault("pids_limit", 160)
            _check_limits(inst, f"postgres.{name}")
        else:
            host = str(inst.get("host") or "").strip()
            if not host:
                raise ConfigError(f"postgres.{name}.host is required when mode=external")
            _require_match(HOST_RE, host, f"postgres.{name}.host")
            inst["port"] = int(inst.get("port", 5432))
            if not (1 <= inst["port"] <= 65535):
                raise ConfigError(f"postgres.{name}.port must be 1..65535")
            if not str(inst.get("ca_file") or "").strip():
                raise ConfigError(f"postgres.{name}.ca_file is required when mode=external")
        inst["pgvector"] = bool(inst.get("pgvector", False))
        pg_instances[name] = inst

    # Infrastructure: NATS JetStream
    nats_block = infra_raw.get("nats") or {}
    nats_defaults = _merge_defaults(
        {"mode": "managed", "organization": pki["organization"], "max_memory_store": "256MB", "max_file_store": "4GB"},
        nats_block.get("defaults") or {},
    )
    nats_raw_instances = nats_block.get("instances") or {}
    if not isinstance(nats_raw_instances, dict) or not nats_raw_instances:
        raise ConfigError("infrastructure.nats.instances must define at least one instance")
    if len(nats_raw_instances) > MAX_NATS_BACKENDS:
        raise ConfigError(f"too many NATS instances ({len(nats_raw_instances)} > {MAX_NATS_BACKENDS})")
    nats_instances: dict[str, dict[str, Any]] = {}
    for name, body in nats_raw_instances.items():
        if not NAME_RE.match(name):
            raise ConfigError(f"invalid NATS instance name: {name!r}")
        inst = _merge_defaults(nats_defaults, body or {})
        if unknown := set(inst) - NATS_KEYS:
            raise ConfigError(f"unknown key nats.{name}: {', '.join(sorted(unknown))}")
        _require_choice(inst["mode"], ("managed", "external"), f"nats.{name}.mode")
        inst["image"], inst["imagePullPolicy"] = _validate_image_spec(
            inst.get("image", ""), inst.get("imagePullPolicy", ""), f"nats.{name}"
        )
        if not ORG_RE.match(str(inst["organization"])):
            raise ConfigError(f"invalid nats.{name}.organization: {inst['organization']!r}")
        if inst["mode"] == "managed":
            inst["port"] = _require_port(inst.get("port", 14222), f"nats.{name}.port")
            inst["alias"] = str(inst.get("alias") or f"{platform['name']}-nats-{name}")
            if not ALIAS_RE.match(inst["alias"]):
                raise ConfigError(f"invalid nats.{name}.alias: {inst['alias']!r}")
            inst["image_ref"] = str(inst.get("image_ref") or "nats")
            inst.setdefault("jetstream_key_file", "")
            _require_choice(inst.get("encryption", "aes"), ("aes",), f"nats.{name}.encryption")
            inst["encryption"] = "aes"
            inst.setdefault("memory", "512m")
            inst.setdefault("cpus", 1)
            inst.setdefault("pids_limit", 64)
            _check_limits(inst, f"nats.{name}")
            for key in ("max_memory_store", "max_file_store"):
                _require_match(SIZE_RE, inst[key], f"nats.{name}.{key}")
        else:
            url = str(inst.get("url") or "").strip()
            u = urlparse(url)
            if u.scheme != "tls" or not u.hostname:
                raise ConfigError(f"nats.{name}.url must use tls:// when mode=external (got {url!r})")
            _env_value(url, f"nats.{name}.url")
            if not str(inst.get("ca_file") or "").strip():
                raise ConfigError(f"nats.{name}.ca_file is required when mode=external")
        nats_instances[name] = inst

    # Services
    svc_raw = raw.get("services") or {}
    security = _section(
        "services.security",
        {
            "enabled": True,
            "mode": "delegated",
            "repo_dir": "",
            "lifecycle_command": "",
            "instance": "security",
            "postgres_instance": "",
            "keycloak_alias": "security-keycloak",
            "keycloak_port": 18443,
            "keycloak_url": "https://127.0.0.1:18443",
            "keycloak_internal_url": "",
            "keycloak_realm": "booeluo",
            "openbao_alias": "security-openbao",
            "openbao_port": 18200,
            "openbao_url": "https://127.0.0.1:18200",
            "openbao_internal_url": "",
            "openbao_kv_mount": "kv",
            "provider_secret_paths": ["providers/+"],
            "ca_file": "",
            "gpg_home": "",
            "gpg_recipient": "",
            "gpg_passphrase_file": "",
            "gpg_require_tmpfs": True,
            "imagePullPolicy": "",
            "keycloak": {},
            "step_ca": {},
            "openbao": {},
            "postgres": {},
        },
        svc_raw.get("security"),
    )
    _, security["imagePullPolicy"] = _validate_image_spec("", security["imagePullPolicy"], "services.security")
    for comp in ("keycloak", "step_ca", "openbao", "postgres"):
        security[comp] = _validate_image_block(f"services.security.{comp}", security[comp])
    _require_choice(security["mode"], ("delegated", "external"), "services.security.mode")
    _require_bool(security["gpg_require_tmpfs"], "services.security.gpg_require_tmpfs")
    for key in ("keycloak_url", "openbao_url", "keycloak_internal_url", "openbao_internal_url"):
        if security[key] or not key.endswith("internal_url"):
            security[key] = _require_https_url(_env_value(security[key], f"services.security.{key}"), f"services.security.{key}")
    if not NAME_RE.match(str(security["keycloak_realm"])):
        raise ConfigError("invalid services.security.keycloak_realm")
    if security["enabled"] and security["mode"] == "delegated":
        if not NAME_RE.match(str(security["instance"])) or security["instance"] == platform["name"]:
            raise ConfigError("services.security.instance must be a valid name different from platform.name")
        if security["postgres_instance"]:
            if security["postgres_instance"] not in pg_instances:
                raise ConfigError(f"services.security.postgres_instance {security['postgres_instance']!r} not defined")
            if pg_instances[security["postgres_instance"]]["auth_mode"] != "cert":
                raise ConfigError("services.security.postgres_instance must use auth_mode=cert")
        for alias in ("keycloak_alias", "openbao_alias"):
            if not NAME_RE.match(str(security[alias])):
                raise ConfigError(f"invalid services.security.{alias}")
        _require_port(security["keycloak_port"], "services.security.keycloak_port")
        _require_port(security["openbao_port"], "services.security.openbao_port")
        for key, port in (("keycloak_url", "keycloak_port"), ("openbao_url", "openbao_port")):
            u = urlparse(security[key])
            if u.hostname not in ("127.0.0.1", "localhost", "::1") or u.port != security[port]:
                raise ConfigError(f"services.security.{key} must be the loopback URL of {port} in delegated mode")
        if security["openbao_kv_mount"] != "kv":
            raise ConfigError("services.security.openbao_kv_mount must be kv: booeluo-security mounts KV v2 there")
        if security["ca_file"]:
            raise ConfigError("services.security.ca_file is only used with mode=external")
        secret_paths = security["provider_secret_paths"]
        if not isinstance(secret_paths, list) or not secret_paths:
            raise ConfigError("services.security.provider_secret_paths must list at least one exact KV path")
        seen_paths: set[str] = set()
        for sp in secret_paths:
            if not isinstance(sp, str) or not (sp == "providers/+" or re.fullmatch(r"[a-zA-Z0-9_-]{1,64}(?:/[a-zA-Z0-9_-]{1,64})*", sp)):
                raise ConfigError(
                    f"invalid services.security.provider_secret_paths entry {sp!r}: "
                    "use exact relative KV paths or 'providers/+' without wildcards or traversal"
                )
            if sp in seen_paths:
                raise ConfigError(f"duplicate services.security.provider_secret_paths entry: {sp!r}")
            seen_paths.add(sp)
    elif security["enabled"] and not security["ca_file"]:
        raise ConfigError("services.security.ca_file is required when services.security.mode=external")
    if ingress["oidc_proxy"] and not (security["enabled"] and security["mode"] == "delegated"):
        raise ConfigError("ingress.oidc_proxy needs services.security.mode=delegated; an external Keycloak has its own URL")
    if pki["provider"] == "openbao_pki":
        if not (security["enabled"] and security["mode"] == "delegated"):
            raise ConfigError("pki.provider=openbao_pki needs services.security.mode=delegated; use external or local_bootstrap")
        warnings.append(
            "pki: booeluo-security v0.2.0 has no OpenBao PKI issuer yet, so the shared bootstrap CA still signs all "
            "certificates (docs/architecture.md#certificates)"
        )

    core = _section(
        "services.core",
        {
            "enabled": True,
            "postgres_instance": next(iter(pg_instances)),
            "database": "booeluo_core",
            "migrator_user": "core_migrator",
            "runtime_user": "core_runtime",
            "alias": "booeluo-core",
            "port": 18444,
            "public_host": "127.0.0.1",
            "allowed_hosts": ["127.0.0.1", "localhost"],
            "media_mount_mode": "ro",
            "direct_ingestion": True,
            "max_upload_bytes": 16777216,
            "clamav_signatures_dir": "",
            "oidc_client_id": "core-browser",
            "oidc_api_audience": "core-api",
            "oidc_api_clients": ["frontend-gateway", "core-api-client"],
            "oidc_execution_audience": "core-execution",
            "oidc_execution_clients": ["core-backend-execution"],
            "execution_allowed_act_subs": [f"spiffe://{pki['spiffe_trust_domain']}/workload/backend"],
            "execution_require_peer_san": True,
            "image": "",
            "imagePullPolicy": "",
            "ingestion": {},
            "clamav": {},
        },
        svc_raw.get("core"),
    )
    core["image"], core["imagePullPolicy"] = _validate_image_spec(core["image"], core["imagePullPolicy"], "services.core")
    core["ingestion"] = _validate_image_block("services.core.ingestion", core["ingestion"])
    core["clamav"] = _validate_image_block("services.core.clamav", core["clamav"])
    _require_choice(core["media_mount_mode"], ("ro", "rw"), "services.core.media_mount_mode")
    if core["enabled"]:
        if core["postgres_instance"] not in pg_instances:
            raise ConfigError(f"services.core.postgres_instance {core['postgres_instance']!r} not defined")
        for fld in ("database", "migrator_user", "runtime_user"):
            if not IDENT_RE.match(core[fld]):
                raise ConfigError(f"services.core.{fld} must be a valid PostgreSQL identifier")
        if core["migrator_user"] == core["runtime_user"]:
            raise ConfigError("services.core.migrator_user and runtime_user must be distinct")
        _require_match(ALIAS_RE, core["alias"], "services.core.alias")
        _require_port(core["port"], "services.core.port")
        core_pg = pg_instances[core["postgres_instance"]]
        if core_pg["mode"] == "managed":
            # script/core/runtime accepts exactly these values in managed strict mode.
            if core_pg["auth_mode"] != "cert":
                raise ConfigError("Core accepts only auth_mode=cert on a managed PostgreSQL instance")
            if core_pg["alias"] != "core-db":
                raise ConfigError(f"postgres.{core['postgres_instance']}.alias must be core-db: Core requires that host name")
            if (core["runtime_user"], core["migrator_user"]) != ("core_runtime", "core_migrator"):
                raise ConfigError("Core requires the roles core_runtime and core_migrator on a managed instance")
        for host in [core["public_host"], *core["allowed_hosts"]]:
            if not HOST_RE.match(str(host)):
                raise ConfigError(f"invalid host name in services.core.public_host/allowed_hosts: {host!r}")
        if type(core["max_upload_bytes"]) is not int or not (1048576 <= core["max_upload_bytes"] <= CORE_MAX_UPLOAD_CEILING):
            raise ConfigError(f"services.core.max_upload_bytes must be 1048576..{CORE_MAX_UPLOAD_CEILING}")
        if core["oidc_api_audience"] == core["oidc_execution_audience"]:
            raise ConfigError("services.core.oidc_execution_audience must differ from oidc_api_audience")
        for sub in core["execution_allowed_act_subs"]:
            if not SPIFFE_RE.match(str(sub)):
                raise ConfigError(f"invalid SPIFFE URI in core.execution_allowed_act_subs: {sub!r}")

    backend = _section(
        "services.backend",
        {
            "enabled": True,
            "postgres_instance": next(iter(pg_instances)),
            "database": "booeluo_processing",
            "schema": "public",
            "migrator_user": "booeluo_migrator",
            "runtime_user": "booeluo_app",
            "nats_instance": next(iter(nats_instances)),
            "extra_nats_bindings": {},
            "alias": "booeluo-backend-api",
            "port": 18445,
            "rate_limit_rpm": 600,
            "uploads_enabled": False,
            "booru_enabled": False,
            "oidc_audience": "backend-api",
            "admin_scopes": ["backend.jobs.admin"],
            "max_token_lifetime": "5m",
            "jwks_cache_ttl": "60s",
            "delegation_client_id": "core-backend-execution",
            "delegation_expected_audience": "core-execution",
            "delegation_expected_scope": "core.registry.execute",
            "delegation_required_acr": "aal2",
            "delegation_required_spiffe_san": f"spiffe://{pki['spiffe_trust_domain']}/workload/backend",
            "openbao_kv_prefix": "providers",
            "openbao_secret_key": "api_key",
            "workers": (["worker-embedding", "worker-vision", "worker-ingestion", "worker-attributes"]
                        if platform["channel"] == "dev" and core["enabled"] else ["worker-embedding", "worker-vision"]),
            "overlay_file": "",
            "imagePullPolicy": "",
            "images": {},
        },
        svc_raw.get("backend"),
    )
    _, backend["imagePullPolicy"] = _validate_image_spec("", backend["imagePullPolicy"], "services.backend")
    if not isinstance(backend["images"], dict):
        raise ConfigError("services.backend.images must be a mapping of role -> image reference or {image, imagePullPolicy}")
    norm_be_images: dict[str, dict[str, str]] = {}
    for role, val in backend["images"].items():
        if role not in BACKEND_ALL_ROLES:
            raise ConfigError(f"services.backend.images: unknown role {role!r} (allowed: {', '.join(BACKEND_ALL_ROLES)})")
        if isinstance(val, str):
            img, pol = _validate_image_spec(val, "", f"services.backend.images.{role}")
            norm_be_images[role] = {"image": img, "imagePullPolicy": pol}
        elif isinstance(val, dict):
            norm_be_images[role] = _validate_image_block(f"services.backend.images.{role}", val)
        else:
            raise ConfigError(f"services.backend.images.{role} must be a string or mapping")
    backend["images"] = norm_be_images
    if backend["enabled"]:
        if backend["postgres_instance"] not in pg_instances:
            raise ConfigError(f"services.backend.postgres_instance {backend['postgres_instance']!r} not defined")
        pg_b = pg_instances[backend["postgres_instance"]]
        if not pg_b["pgvector"]:
            if pg_b["mode"] == "managed":
                raise ConfigError(f"services.backend requires pgvector=true on managed postgres instance {backend['postgres_instance']!r}")
            warnings.append(f"external postgres instance {backend['postgres_instance']!r} does not declare pgvector=true; verify extension vector is installed")
        for fld in ("database", "schema", "migrator_user", "runtime_user"):
            if not IDENT_RE.match(backend[fld]):
                raise ConfigError(f"services.backend.{fld} must be a valid PostgreSQL identifier")
        if backend["migrator_user"] == backend["runtime_user"]:
            raise ConfigError("services.backend.migrator_user and runtime_user must be distinct")
        if backend["nats_instance"] not in nats_instances:
            raise ConfigError(f"services.backend.nats_instance {backend['nats_instance']!r} not defined")
        if not isinstance(backend["extra_nats_bindings"], dict):
            raise ConfigError("services.backend.extra_nats_bindings must be a mapping")
        if 1 + len(backend["extra_nats_bindings"]) > MAX_NATS_BACKENDS:
            raise ConfigError(f"backend total NATS bindings cannot exceed {MAX_NATS_BACKENDS}")
        for bname, binding in backend["extra_nats_bindings"].items():
            label = f"services.backend.extra_nats_bindings.{bname}"
            binding = _section(label, {"instance": "", "route_revision": 1, "steps": []}, binding)
            if not NAME_RE.match(str(bname)) or binding["instance"] not in nats_instances:
                raise ConfigError(f"{label} needs a valid name and a defined NATS instance, got {binding['instance']!r}")
            if not isinstance(binding["steps"], list) or not binding["steps"]:
                raise ConfigError(f"{label}.steps must list the job steps sent to that instance")
            backend["extra_nats_bindings"][bname] = binding
        _require_match(ALIAS_RE, backend["alias"], "services.backend.alias")
        _require_port(backend["port"], "services.backend.port")
        if not SPIFFE_RE.match(str(backend["delegation_required_spiffe_san"])):
            raise ConfigError("invalid services.backend.delegation_required_spiffe_san")
        for w in backend["workers"]:
            if w not in BACKEND_WORKERS:
                raise ConfigError(f"unknown backend worker role: {w!r}")
        if not backend["overlay_file"]:
            native_only = platform["channel"] == "dev" and core["enabled"] and not backend["uploads_enabled"] and not backend["booru_enabled"]
            for w in backend["workers"]:
                if w in WORKERS_NEEDING_BOORU and not (native_only and w in ("worker-ingestion", "worker-attributes")):
                    raise ConfigError(f"{w} needs a booru: section; put it in services.backend.overlay_file")

    frontend = _section(
        "services.frontend",
        {
            "enabled": True,
            "listen_mode": "socket",
            "listen_port": 18446,
            "oidc_client_id": "frontend-gateway",
            "oidc_core_audience": "core-api",
            "oidc_core_scopes": [
                "openid", "core-api-audience", "core.library.read", "core.library.write",
                "core.favorites.write", "core.registry.read", "core.registry.use",
                "core.registry.write", "core.uploads.write", "core.execution.delegate",
                "core.accounts.admin",
            ],
            "oidc_backend_audience": "backend-api",
            "oidc_backend_scopes": [
                "openid", "backend-api-audience", "backend.jobs.read", "backend.jobs.write", "backend.jobs.admin",
            ],
            "require_at_jwt": True,
            "session_idle_seconds": 900,
            "session_max_seconds": 7200,
            "web_admin_writes": False,
            "image": "",
            "imagePullPolicy": "",
        },
        svc_raw.get("frontend"),
    )
    frontend["image"], frontend["imagePullPolicy"] = _validate_image_spec(
        frontend["image"], frontend["imagePullPolicy"], "services.frontend"
    )
    _require_choice(frontend["listen_mode"], ("socket", "https"), "services.frontend.listen_mode")
    if frontend["enabled"]:
        _require_port(frontend["listen_port"], "services.frontend.listen_port")
        if frontend["oidc_core_audience"] == frontend["oidc_backend_audience"]:
            raise ConfigError("services.frontend oidc_core_audience and oidc_backend_audience must be distinct")
        if "openid" not in frontend["oidc_core_scopes"] or "openid" not in frontend["oidc_backend_scopes"]:
            raise ConfigError("services.frontend OIDC scopes must both include 'openid'")
        expected = "socket" if gateway else "https"
        if frontend["listen_mode"] != expected:
            raise ConfigError(
                f"services.frontend.listen_mode must be {expected} when ingress is "
                f"{'in gateway mode' if gateway else 'disabled or idle'}"
            )

    for name, svc in (("backend", backend), ("frontend", frontend)):
        if svc["enabled"] and not security["enabled"]:
            raise ConfigError(f"services.{name} needs services.security (delegated or external) for OIDC")
    if ingress["enabled"] and ingress["mode"] == "gateway" and not frontend["enabled"]:
        raise ConfigError("ingress.mode=gateway needs services.frontend.enabled=true; use mode idle or disabled")
    if ingress["enabled"] and ingress["tls_mode"] == "http" and not cloudflared["enabled"] and origin.scheme == "http":
        warnings.append(
            "ingress.tls_mode=http: browsers may drop the Secure/__Host- login cookies; put HTTPS in front "
            "(cloudflared or a proxy) or set ingress.tls_mode=internal_ca"
        )

    # Backend admin scopes must be requested by the Frontend, or admin calls can never succeed
    if backend["enabled"] and frontend["enabled"]:
        missing_admin = [s for s in backend["admin_scopes"] if s not in frontend["oidc_backend_scopes"]]
        if missing_admin:
            raise ConfigError(
                f"scope drift: services.backend.admin_scopes {missing_admin} are not in services.frontend.oidc_backend_scopes"
            )
    for label, scopes in (
        ("backend.admin_scopes", backend["admin_scopes"]),
        ("frontend.oidc_core_scopes", frontend["oidc_core_scopes"]),
        ("frontend.oidc_backend_scopes", frontend["oidc_backend_scopes"]),
    ):
        for scope in scopes:
            if not SCOPE_RE.match(str(scope)):
                raise ConfigError(f"services.{label}: invalid scope {scope!r}")
    if backend["enabled"] and core["enabled"]:
        if backend["delegation_expected_audience"] != core["oidc_execution_audience"]:
            raise ConfigError("backend.delegation_expected_audience must match core.oidc_execution_audience")
        if backend["delegation_required_spiffe_san"] not in core["execution_allowed_act_subs"]:
            warnings.append("backend.delegation_required_spiffe_san is not listed in core.execution_allowed_act_subs")

    # Check shared DB name uniqueness inside any shared PostgreSQL instance
    db_owners: dict[tuple[str, str], str] = {}
    for svc_name, svc_cfg in (("security", {**security, "database": "keycloak"}), ("core", core), ("backend", backend)):
        if not svc_cfg["enabled"] or not svc_cfg["postgres_instance"]:
            continue
        key = (svc_cfg["postgres_instance"], svc_cfg["database"])
        if key in db_owners:
            raise ConfigError(
                f"services {db_owners[key]!r} and {svc_name!r} cannot share database {key[1]!r} on instance {key[0]!r}"
            )
        db_owners[key] = svc_name

    # Check loopback/published host port uniqueness across all managed listeners
    used_ports: dict[int, str] = {}
    def _claim(port: int, owner: str) -> None:
        if port in used_ports:
            raise ConfigError(f"port collision: {port} claimed by both {used_ports[port]} and {owner}")
        used_ports[port] = owner

    if ingress["enabled"]:
        _claim(ingress["http_port" if ingress["tls_mode"] == "http" else "https_port"], "ingress")
    for name, inst in pg_instances.items():
        if inst["mode"] == "managed":
            _claim(inst["port"], f"postgres.{name}")
    for name, inst in nats_instances.items():
        if inst["mode"] == "managed":
            _claim(inst["port"], f"nats.{name}")
    if security["enabled"] and security["mode"] == "delegated":
        _claim(security["keycloak_port"], "security.keycloak")
        _claim(security["openbao_port"], "security.openbao")
    if core["enabled"]:
        _claim(core["port"], "core")
    if backend["enabled"]:
        _claim(backend["port"], "backend")
    if frontend["enabled"] and frontend["listen_mode"] == "https":
        _claim(frontend["listen_port"], "frontend")

    # Optional release preset lockfile: only loaded when explicitly specified via
    # --lock-file or platform.lock_file. By default booeluo.yaml + built-in defaults
    # are completely self-sufficient with no lockfile required.
    lock: ImageLock | None = None
    if lock_override is not None or str(platform["lock_file"]).strip():
        lock_rel = lock_override or Path(str(platform["lock_file"]).strip())
        lock_path = lock_rel if lock_rel.is_absolute() else (repo_root / lock_rel)
        lock = load_lockfile(lock_path, allow_pending=allow_pending_digests)
        if platform["channel"] == "stable" and platform["release"] != lock.release:
            warnings.append(f"platform.release is {platform['release']} but {lock_path.name} pins {lock.release}")

    try:
        refs: dict[str, Path] = {}
        for key in ("data_dir", "secrets_dir", "runtime_dir", "rendered_dir"):
            refs[key] = expand(str(paths_raw[key]), label=f"paths.{key}", refs=refs, base=repo_root)
        for key in ("data_dir", "secrets_dir", "runtime_dir"):
            reject_inside_repo(refs[key], repo_root, f"paths.{key}")
        pki_dir = expand(pki["dir"], label="pki.dir", refs=refs) if pki["dir"] else refs["data_dir"] / "pki"
        reject_inside_repo(pki_dir, repo_root, "pki.dir")
        clamav_dir = (
            expand(core["clamav_signatures_dir"], label="services.core.clamav_signatures_dir", refs=refs)
            if core["clamav_signatures_dir"] else refs["data_dir"] / "clamav/db"
        )
    except PathError as exc:
        raise ConfigError(str(exc)) from None
    if refs["secrets_dir"] == refs["runtime_dir"] or refs["runtime_dir"] in refs["secrets_dir"].parents:
        raise ConfigError("paths.secrets_dir must not be inside paths.runtime_dir: it has to survive a reboot")

    normalized = {
        "schema_version": 1,
        "platform": platform,
        "pki": pki,
        "ingress": ingress,
        "edge": {"cloudflared": cloudflared},
        "mesh": mesh,
        "infrastructure": {
            "postgres": {"defaults": pg_defaults, "instances": pg_instances},
            "nats": {"defaults": nats_defaults, "instances": nats_instances},
        },
        "services": {
            "security": security,
            "core": core,
            "backend": backend,
            "frontend": frontend,
        },
    }

    return LoadedConfig(
        source_path=config_path,
        repo_root=repo_root,
        raw=normalized,
        lock=lock,
        paths=ResolvedPaths(
            **refs,
            pki_dir=pki_dir,
            clamav_signatures_dir=clamav_dir,
        ),
        warnings=warnings, ports=used_ports,
    )
