"""Centralized declarative image resolver, OCI provenance checker, and atomic deployment state.

Note on trust model:
- Mutable registry tags (e.g. `:dev`) are resolved to immutable `@sha256:<digest>`
  references before any container unit is rendered or started.
- Purely local OCI images (e.g. `imagePullPolicy: Never`) are resolved to their
  immutable local OCI image ID (`sha256:<64hex>`).
- OCI provenance labels (`org.opencontainers.image.source`, `.revision`) verify
  build metadata consistency and detect accidental drift/mismatch. They do NOT by
  themselves prove cryptographic authenticity (use registry signing/verification
  for cryptographic attestation).
"""

from __future__ import annotations

import json
import os
import subprocess
import tempfile
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import TYPE_CHECKING, Any, Callable

from .constants import (
    ALLOWED_SOURCE_REPOS,
    BACKEND_CORE_ROLES,
    COMMIT_SHA1_RE,
    COMMIT_SHA256_RE,
    DEFAULT_INFRA_IMAGES,
    DEV_SERVICE_IMAGES,
    DIGEST_RE,
    IMAGE_REF_RE,
    LOCAL_IMAGE_ID_RE,
    PULL_POLICIES,
    SERVICE_EXPECTED_REPOS,
    STABLE_SERVICE_IMAGES,
)

if TYPE_CHECKING:
    from .schema import LoadedConfig

Runner = Callable[..., subprocess.CompletedProcess]


class ImageResolutionError(RuntimeError):
    """Raised when image pulling, inspection, provenance, or consistency checks fail."""


@dataclass(frozen=True)
class ImageSpec:
    key: str
    requested: str
    pull_policy: str
    is_booeluo: bool
    expected_repo: str | None = None
    lock_kind: str | None = None  # "service" | "infra" | None
    lock_key: str | None = None


@dataclass(frozen=True)
class ResolvedImage:
    key: str
    requested: str
    pull_policy: str
    resolved_reference: str
    digest: str | None
    image_id: str
    source_repository: str | None
    source_commit: str | None
    source_version: str | None
    source_created: str | None
    provenance_verified: bool

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)

    @classmethod
    def from_dict(cls, data: dict[str, Any]) -> "ResolvedImage":
        return cls(
            key=str(data["key"]),
            requested=str(data["requested"]),
            pull_policy=str(data["pull_policy"]),
            resolved_reference=str(data["resolved_reference"]),
            digest=data.get("digest"),
            image_id=str(data["image_id"]),
            source_repository=data.get("source_repository"),
            source_commit=data.get("source_commit"),
            source_version=data.get("source_version"),
            source_created=data.get("source_created"),
            provenance_verified=bool(data.get("provenance_verified", False)),
        )


def _default_run(cmd: list[str], *, check: bool = False) -> subprocess.CompletedProcess:
    return subprocess.run(cmd, check=check, text=True, capture_output=True)


def is_immutable_ref(ref: str) -> bool:
    """True if ref is pinned by `@sha256:<64hex>` or is a local `sha256:<64hex>` image ID."""
    if LOCAL_IMAGE_ID_RE.match(ref):
        return True
    if "@sha256:" in ref:
        digest = ref.rsplit("@", 1)[1]
        return bool(DIGEST_RE.match(digest))
    return False


def effective_pull_policy(
    requested: str,
    *explicit_policies: str,
) -> str:
    """Kubernetes-inspired pull policy precedence: component > service > platform > auto."""
    for p in explicit_policies:
        if p:
            if p not in PULL_POLICIES:
                raise ImageResolutionError(f"unsupported imagePullPolicy: {p!r}")
            return p
    return "IfNotPresent" if is_immutable_ref(requested) else "Always"


def normalize_source_repo(raw: str | None) -> str | None:
    if not raw:
        return None
    s = raw.strip().rstrip("/")
    for prefix in ("https://github.com/", "http://github.com/", "git+https://github.com/"):
        if s.startswith(prefix):
            s = s[len(prefix):]
    if s.endswith(".git"):
        s = s[:-4]
    return s or None


def normalize_image_id(raw: str) -> str:
    s = raw.strip().lower()
    if s.startswith("sha256:"):
        return s
    if len(s) == 64 and all(c in "0123456789abcdef" for c in s):
        return f"sha256:{s}"
    return s


def _strip_tag_or_digest(ref: str) -> str:
    if "@sha256:" in ref:
        return ref.split("@", 1)[0]
    last_slash = ref.rfind("/")
    last_colon = ref.rfind(":")
    if last_colon > last_slash:
        return ref[:last_colon]
    return ref


def _atomic_write_json(path: Path, payload: dict[str, Any]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    raw = (json.dumps(payload, indent=2, sort_keys=True) + "\n").encode("utf-8")
    fd, tmp_name = tempfile.mkstemp(prefix=f".{path.name}.", dir=str(path.parent))
    try:
        os.fchmod(fd, 0o600)
        with os.fdopen(fd, "wb") as handle:
            handle.write(raw)
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(tmp_name, path)
    except BaseException:
        try:
            os.unlink(tmp_name)
        except OSError:
            pass
        raise


def resolved_state_path(cfg: "LoadedConfig") -> Path:
    return cfg.paths.data_dir / "resolved-images.json"


def deployment_state_path(cfg: "LoadedConfig") -> Path:
    return cfg.paths.data_dir / "deployment-state.json"


def save_resolved_state(cfg: "LoadedConfig", resolved: dict[str, ResolvedImage]) -> Path:
    path = resolved_state_path(cfg)
    payload = {
        "schema_version": 1,
        "platform": cfg.platform["name"],
        "channel": cfg.platform["channel"],
        "release": cfg.platform["release"],
        "images": {k: v.to_dict() for k, v in sorted(resolved.items())},
    }
    _atomic_write_json(path, payload)
    return path


def load_resolved_state(cfg: "LoadedConfig") -> dict[str, ResolvedImage]:
    path = resolved_state_path(cfg)
    if not path.is_file():
        return {}
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
        raw_images = data.get("images", {})
        if not isinstance(raw_images, dict):
            return {}
        return {k: ResolvedImage.from_dict(v) for k, v in raw_images.items() if isinstance(v, dict)}
    except (OSError, ValueError, KeyError):
        return {}


def save_deployment_state(
    cfg: "LoadedConfig",
    resolved: dict[str, ResolvedImage],
    *,
    postgres_versions: dict[str, str],
    origin: str,
) -> Path:
    path = deployment_state_path(cfg)
    payload = {
        "schema_version": 2,
        "platform": cfg.platform["name"],
        "channel": cfg.platform["channel"],
        "release": cfg.platform["release"],
        "origin": origin,
        "postgres": postgres_versions,
        "images": {k: v.resolved_reference for k, v in sorted(resolved.items())},
        "resolved_images": {k: v.to_dict() for k, v in sorted(resolved.items())},
    }
    _atomic_write_json(path, payload)
    return path


def load_deployed_state(cfg: "LoadedConfig") -> dict[str, Any]:
    """Read deployment-state.json, falling back read-only to legacy state.json."""
    path = deployment_state_path(cfg)
    if path.is_file():
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
            if isinstance(data, dict):
                return data
        except (OSError, ValueError):
            return {}
    legacy = cfg.paths.data_dir / "state.json"
    if legacy.is_file():
        try:
            data = json.loads(legacy.read_text(encoding="utf-8"))
            if isinstance(data, dict):
                return data
        except (OSError, ValueError):
            return {}
    return {}


def load_deployed_resolved_images(cfg: "LoadedConfig") -> dict[str, ResolvedImage]:
    state = load_deployed_state(cfg)
    raw = state.get("resolved_images")
    if isinstance(raw, dict):
        out: dict[str, ResolvedImage] = {}
        for k, v in raw.items():
            if isinstance(v, dict):
                try:
                    out[k] = ResolvedImage.from_dict(v)
                except (KeyError, ValueError):
                    continue
        return out
    return {}


def _is_official_booeluo_ref(ref: str) -> bool:
    return ref.startswith("ghcr.io/sukanemoero/")


def build_image_specs(cfg: "LoadedConfig") -> dict[str, ImageSpec]:
    """Compute declarative ImageSpec for every enabled component of the platform."""
    channel = cfg.platform["channel"]
    plat_policy = cfg.platform.get("imagePullPolicy", "")
    lock = cfg.lock
    svc = cfg.services
    specs: dict[str, ImageSpec] = {}

    def default_service_ref(key: str) -> str:
        if channel == "dev":
            return DEV_SERVICE_IMAGES[key]
        if lock is not None:
            return lock.service_ref(key)
        return STABLE_SERVICE_IMAGES[key]["reference"]

    def add_booeluo(key: str, override_img: str, *policies: str) -> None:
        requested = override_img.strip() if override_img else default_service_ref(key)
        if not IMAGE_REF_RE.match(requested):
            raise ImageResolutionError(f"invalid image reference for {key}: {requested!r}")
        policy = effective_pull_policy(requested, *policies, plat_policy)
        specs[key] = ImageSpec(
            key=key,
            requested=requested,
            pull_policy=policy,
            is_booeluo=True,
            expected_repo=SERVICE_EXPECTED_REPOS.get(key),
            lock_kind="service",
            lock_key=key,
        )

    def add_infra(key: str, lock_key: str, override_img: str, *policies: str) -> None:
        if override_img:
            requested = override_img.strip()
        elif lock is not None:
            requested = lock.infra_ref(lock_key)
        else:
            requested = DEFAULT_INFRA_IMAGES[lock_key]
        if not IMAGE_REF_RE.match(requested):
            raise ImageResolutionError(f"invalid image reference for {key}: {requested!r}")
        policy = effective_pull_policy(requested, *policies, plat_policy)
        specs[key] = ImageSpec(
            key=key,
            requested=requested,
            pull_policy=policy,
            is_booeluo=False,
            expected_repo=None,
            lock_kind="infra",
            lock_key=lock_key,
        )

    # Managed Postgres instances actually used by enabled services
    for name in cfg.managed_pg():
        inst = cfg.pg_instances[name]
        # Import lazily to avoid cycle with render_infra
        from .render_infra import pg_clients
        if pg_clients(cfg, name):
            add_infra(f"postgres-{name}", inst["image_ref"], inst.get("image", ""), inst.get("imagePullPolicy", ""))

    # Managed NATS instances
    for name, inst in cfg.managed_nats().items():
        add_infra(f"nats-{name}", inst["image_ref"], inst.get("image", ""), inst.get("imagePullPolicy", ""))

    # Delegated Security
    if cfg.delegated_security:
        sec = svc["security"]
        sec_policy = sec.get("imagePullPolicy", "")
        kc = sec.get("keycloak", {})
        add_booeluo("security-keycloak", kc.get("image", ""), kc.get("imagePullPolicy", ""), sec_policy)
        ob = sec.get("openbao", {})
        add_infra("openbao", "openbao", ob.get("image", ""), ob.get("imagePullPolicy", ""), sec_policy)
        if not sec["postgres_instance"]:
            spg = sec.get("postgres", {})
            add_infra("security-postgres", "postgres-17", spg.get("image", ""), spg.get("imagePullPolicy", ""), sec_policy)

    # Core
    if svc["core"]["enabled"]:
        core = svc["core"]
        core_policy = core.get("imagePullPolicy", "")
        add_booeluo("core", core.get("image", ""), core_policy)
        if core["direct_ingestion"]:
            ing = core.get("ingestion", {})
            add_booeluo("core-ingestion", ing.get("image", ""), ing.get("imagePullPolicy", ""), core_policy)
            cl = core.get("clamav", {})
            add_infra("clamav", "clamav", cl.get("image", ""), cl.get("imagePullPolicy", ""), core_policy)

    # Backend (every enabled role + migrate)
    if svc["backend"]["enabled"]:
        be = svc["backend"]
        be_policy = be.get("imagePullPolicy", "")
        be_overrides = be.get("images", {})
        roles = [*BACKEND_CORE_ROLES, *be["workers"], "migrate"]
        for role in roles:
            key = f"backend-{role}"
            ov = be_overrides.get(role, {})
            if isinstance(ov, str):
                ov_img, ov_pol = ov, ""
            elif isinstance(ov, dict):
                ov_img, ov_pol = str(ov.get("image", "")), str(ov.get("imagePullPolicy", ""))
            else:
                ov_img, ov_pol = "", ""
            add_booeluo(key, ov_img, ov_pol, be_policy)

    # Frontend
    if svc["frontend"]["enabled"]:
        fe = svc["frontend"]
        add_booeluo("frontend", fe.get("image", ""), fe.get("imagePullPolicy", ""))

    # Ingress Caddy
    if cfg.ingress["enabled"]:
        ing = cfg.ingress
        caddy_override = ing.get("image", "") or ing.get("caddy_image_override", "")
        explicit_pol = ing.get("imagePullPolicy", "")
        if not explicit_pol and not ing.get("image") and ing.get("caddy_image_override"):
            # Backward compatibility: legacy caddy_image_override is typically a local build.
            explicit_pol = "IfNotPresent" if is_immutable_ref(caddy_override) else "Never"
        add_infra("caddy", "caddy", caddy_override, explicit_pol)

    # Edge Cloudflared
    if cfg.edge["cloudflared"]["enabled"]:
        cf = cfg.edge["cloudflared"]
        cf_img = cf.get("image", "") or cf.get("image_digest", "")
        if not cf_img:
            raise ImageResolutionError("edge.cloudflared.image (or image_digest) is required when enabled")
        specs["cloudflared"] = ImageSpec(
            key="cloudflared",
            requested=cf_img,
            pull_policy=effective_pull_policy(cf_img, cf.get("imagePullPolicy", ""), plat_policy),
            is_booeluo=False,
        )

    # Mesh Kuma
    if cfg.mesh["enabled"]:
        mesh = cfg.mesh
        kuma_img = mesh.get("image", "") or mesh.get("kuma_image_digest", "")
        if not kuma_img:
            raise ImageResolutionError("mesh.image (or kuma_image_digest) is required when enabled")
        specs["kuma-dp"] = ImageSpec(
            key="kuma-dp",
            requested=kuma_img,
            pull_policy=effective_pull_policy(kuma_img, mesh.get("imagePullPolicy", ""), plat_policy),
            is_booeluo=False,
        )

    return specs


def _verify_commit_format(repo: str | None, commit: str | None) -> bool:
    if not commit:
        return False
    if repo in ALLOWED_SOURCE_REPOS:
        pat = COMMIT_SHA256_RE if ALLOWED_SOURCE_REPOS[repo] == 64 else COMMIT_SHA1_RE
        return bool(pat.match(commit))
    return bool(COMMIT_SHA1_RE.match(commit) or COMMIT_SHA256_RE.match(commit))


def _resolve_one(
    spec: ImageSpec,
    cfg: "LoadedConfig",
    *,
    run: Runner,
    index: int,
    total: int,
) -> ResolvedImage:
    ref = spec.requested
    policy = spec.pull_policy
    exists = run(["podman", "image", "exists", ref], check=False).returncode == 0

    if policy == "Always":
        print(f"[{index}/{total}] podman pull {ref} (Always)", flush=True)
        proc = run(["podman", "pull", "--quiet", ref], check=False)
        if proc.returncode != 0:
            detail = (proc.stderr or proc.stdout or "").strip()
            raise ImageResolutionError(f"failed to pull {spec.key} ({ref}): {detail or 'podman pull failed'}")
    elif policy == "IfNotPresent":
        if exists:
            print(f"[{index}/{total}] present {ref} (IfNotPresent)", flush=True)
        else:
            print(f"[{index}/{total}] podman pull {ref} (IfNotPresent)", flush=True)
            proc = run(["podman", "pull", "--quiet", ref], check=False)
            if proc.returncode != 0:
                detail = (proc.stderr or proc.stdout or "").strip()
                raise ImageResolutionError(f"failed to pull {spec.key} ({ref}): {detail or 'podman pull failed'}")
    elif policy == "Never":
        if not exists:
            raise ImageResolutionError(
                f"image {spec.key} ({ref}) is not present locally and imagePullPolicy is Never"
            )
        print(f"[{index}/{total}] local {ref} (Never)", flush=True)
    else:
        raise ImageResolutionError(f"unsupported imagePullPolicy {policy!r} for {spec.key}")

    insp = run(["podman", "image", "inspect", ref], check=False)
    if insp.returncode != 0:
        detail = (insp.stderr or insp.stdout or "").strip()
        raise ImageResolutionError(f"failed to inspect {spec.key} ({ref}): {detail or 'podman image inspect failed'}")
    try:
        items = json.loads(insp.stdout)
        if not isinstance(items, list) or not items or not isinstance(items[0], dict):
            raise ValueError("expected JSON array with one image object")
        meta = items[0]
    except ValueError as exc:
        raise ImageResolutionError(f"invalid podman inspect JSON for {spec.key} ({ref}): {exc}") from None

    image_id = normalize_image_id(str(meta.get("Id", "")))
    if not LOCAL_IMAGE_ID_RE.match(image_id):
        raise ImageResolutionError(f"invalid local OCI image ID for {spec.key} ({ref}): {image_id!r}")

    repo_digests = [str(d) for d in (meta.get("RepoDigests") or []) if isinstance(d, str)]
    raw_digest = str(meta.get("Digest", "")).strip() or None
    if raw_digest and not DIGEST_RE.match(raw_digest):
        raw_digest = None

    req_repo = _strip_tag_or_digest(ref)
    resolved_reference: str
    digest: str | None = raw_digest

    if "@sha256:" in ref:
        pinned_digest = ref.rsplit("@", 1)[1]
        if not DIGEST_RE.match(pinned_digest):
            raise ImageResolutionError(f"invalid pinned digest in {spec.key}: {ref!r}")
        if repo_digests and not any(rd.endswith(f"@{pinned_digest}") for rd in repo_digests):
            if digest and digest != pinned_digest:
                raise ImageResolutionError(
                    f"digest mismatch for {spec.key}: requested {pinned_digest}, inspected {digest}"
                )
        resolved_reference = ref
        digest = pinned_digest
    elif LOCAL_IMAGE_ID_RE.match(ref):
        resolved_reference = image_id
    else:
        matched_rd = next((rd for rd in repo_digests if rd.startswith(f"{req_repo}@sha256:")), None)
        if not matched_rd:
            matched_rd = next((rd for rd in repo_digests if "@sha256:" in rd), None)
        if matched_rd:
            cand_digest = matched_rd.rsplit("@", 1)[1]
            if DIGEST_RE.match(cand_digest):
                resolved_reference = f"{req_repo}@{cand_digest}"
                digest = cand_digest
            else:
                resolved_reference = image_id
        elif digest:
            resolved_reference = f"{req_repo}@{digest}"
        else:
            # Purely local OCI image with no registry RepoDigest -> pin by immutable image ID.
            resolved_reference = image_id

    cfg_block = meta.get("Config") if isinstance(meta.get("Config"), dict) else {}
    labels = cfg_block.get("Labels") if isinstance(cfg_block.get("Labels"), dict) else {}
    if not labels and isinstance(meta.get("Labels"), dict):
        labels = meta["Labels"]

    src_repo = normalize_source_repo(labels.get("org.opencontainers.image.source"))
    src_commit = (labels.get("org.opencontainers.image.revision") or "").strip() or None
    src_version = (labels.get("org.opencontainers.image.version") or "").strip() or None
    src_created = (labels.get("org.opencontainers.image.created") or "").strip() or None
    provenance_verified = False

    if spec.is_booeluo:
        if src_repo and src_commit:
            if _is_official_booeluo_ref(ref) and spec.expected_repo and src_repo != spec.expected_repo:
                raise ImageResolutionError(
                    f"OCI provenance mismatch for {spec.key}: expected source {spec.expected_repo!r}, got {src_repo!r}"
                )
            if not _verify_commit_format(src_repo, src_commit):
                raise ImageResolutionError(
                    f"OCI provenance invalid revision for {spec.key}: {src_commit!r} (repo {src_repo!r})"
                )
            provenance_verified = True
        else:
            # Backward compatibility: allow missing labels ONLY when resolved digest matches verified preset.
            lock_entry = (
                cfg.lock.services.get(spec.lock_key or "")
                if cfg.lock is not None
                else STABLE_SERVICE_IMAGES.get(spec.lock_key or "")
            )
            if (
                lock_entry
                and lock_entry.get("status", "verified") == "verified"
                and digest
                and lock_entry.get("digest") == digest
            ):
                src_repo = src_repo or lock_entry.get("repository")
                src_commit = src_commit or lock_entry.get("commit")
                src_version = src_version or lock_entry.get("tag")
                provenance_verified = True
            else:
                raise ImageResolutionError(
                    f"missing OCI provenance labels on Booeluo image {spec.key} ({ref}): "
                    "required org.opencontainers.image.source and org.opencontainers.image.revision"
                )

    return ResolvedImage(
        key=spec.key,
        requested=ref,
        pull_policy=policy,
        resolved_reference=resolved_reference,
        digest=digest,
        image_id=image_id,
        source_repository=src_repo,
        source_commit=src_commit,
        source_version=src_version,
        source_created=src_created,
        provenance_verified=provenance_verified,
    )


def verify_consistency(resolved: dict[str, ResolvedImage]) -> None:
    """Enforce cross-role commit consistency before replacing any running service."""
    backend_commits: dict[str, str] = {}
    for key, img in sorted(resolved.items()):
        if key.startswith("backend-") and img.source_commit:
            backend_commits[key] = img.source_commit
    if len(set(backend_commits.values())) > 1:
        detail = ", ".join(f"{k}={v[:12]}" for k, v in sorted(backend_commits.items()))
        raise ImageResolutionError(
            f"Backend roles do not share a consistent source commit: {detail}"
        )

    if "core" in resolved and "core-ingestion" in resolved:
        c1 = resolved["core"].source_commit
        c2 = resolved["core-ingestion"].source_commit
        if c1 and c2 and c1 != c2:
            raise ImageResolutionError(
                f"Core and core-ingestion commits do not match: core={c1[:12]}, core-ingestion={c2[:12]}"
            )


def resolve_images(
    cfg: "LoadedConfig",
    *,
    run: Runner = _default_run,
    persist: bool = True,
) -> dict[str, ResolvedImage]:
    """Resolve, inspect, verify provenance, and check consistency for all enabled images.

    Fail-closed and all-or-nothing: resolved-images.json is written atomically only after
    every image passes resolution, provenance, and consistency checks.
    """
    specs = build_image_specs(cfg)
    total = len(specs)
    resolved: dict[str, ResolvedImage] = {}
    for index, (key, spec) in enumerate(specs.items(), start=1):
        resolved[key] = _resolve_one(spec, cfg, run=run, index=index, total=total)
    verify_consistency(resolved)
    if persist:
        save_resolved_state(cfg, resolved)
    cfg.resolved_images = dict(resolved)
    return resolved


def compare_requested_vs_deployed(cfg: "LoadedConfig") -> dict[str, dict[str, Any]]:
    """Read-only comparison between requested booeluo.yaml images and deployed state."""
    specs = build_image_specs(cfg)
    state = load_deployed_state(cfg)
    deployed_resolved = load_deployed_resolved_images(cfg)
    legacy_images = state.get("images") if isinstance(state.get("images"), dict) else {}
    cached_resolved = cfg.resolved_images or load_resolved_state(cfg)

    report: dict[str, dict[str, Any]] = {}
    for key, spec in specs.items():
        dep = deployed_resolved.get(key)
        res = cached_resolved.get(key)
        dep_ref = dep.resolved_reference if dep else legacy_images.get(key)
        dep_req = dep.requested if dep else None
        dep_commit = dep.source_commit if dep else None
        res_ref = res.resolved_reference if res else (spec.requested if is_immutable_ref(spec.requested) else None)
        if dep_ref is None:
            st = "not_deployed"
        elif dep_req is not None and dep_req != spec.requested:
            st = "changed"
        elif dep_req is None and dep_ref != spec.requested and not is_immutable_ref(spec.requested):
            st = "changed"
        elif res_ref is not None and res_ref != dep_ref:
            st = "pending_apply"
        elif spec.pull_policy == "Always":
            st = "mutable_always_pull"
        else:
            st = "current"
        report[key] = {
            "requested": spec.requested,
            "pull_policy": spec.pull_policy,
            "resolved": res_ref,
            "deployed_reference": dep_ref,
            "deployed_requested": dep_req,
            "deployed_commit": dep_commit,
            "status": st,
        }
    return report
