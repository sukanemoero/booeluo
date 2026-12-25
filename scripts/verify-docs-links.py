#!/usr/bin/env python3
"""Check relative links and heading anchors in README.md and docs/."""
from __future__ import annotations

import re
import sys
from pathlib import Path

LINK_RE = re.compile(r"!?\[[^\]]*\]\(([^)]+)\)")


def anchors(md_path: Path) -> set[str]:
    headings = re.findall(r"^#+\s+(.+?)\s*$", md_path.read_text(encoding="utf-8"), re.MULTILINE)
    return {re.sub(r"[^\w\- ]", "", h.lower()).replace(" ", "-") for h in headings}


def check_file(md_path: Path, repo_root: Path) -> list[str]:
    errors: list[str] = []
    text = md_path.read_text(encoding="utf-8")
    in_fence = False
    for lineno, line in enumerate(text.splitlines(), 1):
        stripped = line.lstrip()
        if stripped.startswith("```") or stripped.startswith("~~~"):
            in_fence = not in_fence
            continue
        if in_fence:
            continue
        for match in LINK_RE.finditer(line):
            raw_target = match.group(1).strip().strip("<>")
            if not raw_target:
                continue
            if re.match(r"^[a-zA-Z][a-zA-Z0-9+.-]*:", raw_target):
                continue  # external URL / mailto
            target_path, _, anchor = raw_target.partition("#")
            resolved = (md_path.parent / target_path).resolve() if target_path else md_path.resolve()
            try:
                resolved.relative_to(repo_root.resolve())
            except ValueError:
                errors.append(f"{md_path}:{lineno}: link escapes repo root -> {raw_target}")
                continue
            if not resolved.exists():
                errors.append(f"{md_path}:{lineno}: broken relative link -> {raw_target}")
            elif anchor and resolved.suffix == ".md" and anchor not in anchors(resolved):
                errors.append(f"{md_path}:{lineno}: no such heading -> {raw_target}")
    return errors


def main() -> int:
    repo_root = Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else Path.cwd().resolve()
    md_files: list[Path] = []
    readme = repo_root / "README.md"
    if readme.is_file():
        md_files.append(readme)
    docs_dir = repo_root / "docs"
    if docs_dir.is_dir():
        md_files.extend(sorted(docs_dir.rglob("*.md")))

    all_errors: list[str] = []
    for f in md_files:
        all_errors.extend(check_file(f, repo_root))

    if all_errors:
        for err in all_errors:
            print(f"ERROR: {err}", file=sys.stderr)
        return 1
    print(f"OK: checked {len(md_files)} markdown file(s), 0 broken relative links.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
