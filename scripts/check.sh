#!/usr/bin/env bash
# Everything CI runs. Needs only Python, OpenSSL and Git.
set -euo pipefail
cd "$(dirname "$0")/.."
export PYTHONDONTWRITEBYTECODE=1

echo "==> syntax"
python3 - <<'PY'
import ast, pathlib
for base in ("bin", "lib", "scripts", "tests"):
    for path in sorted(pathlib.Path(base).rglob("*")):
        if path.is_file() and (path.suffix == ".py" or path.parent.name == "bin"):
            ast.parse(path.read_text(encoding="utf-8"), str(path))
PY
for script in scripts/*.sh; do bash -n "$script"; done

echo "==> unit tests"
python3 -m unittest discover -s tests

echo "==> render and audit every example"
out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT
for example in booeluo.yaml.example templates/examples/*.example; do
  config="$example"
  if grep -q 'image_digest: ""' "$example" && grep -A1 'cloudflared:' "$example" | grep -q 'enabled: true'; then
    # This example deliberately ships without a digest and must be refused as it is.
    if python3 bin/booeluo-ctl -c "$example" render --output "$out/refused" 2>/dev/null; then
      echo "ERROR: $example rendered without a pinned image" >&2; exit 1
    fi
    config="$out/$(basename "$example")"
    sed "s|image_digest: \"\"|image_digest: example.com/cloudflared@sha256:$(printf '0%.0s' {1..64})|" "$example" >"$config"
  fi
  python3 bin/booeluo-ctl -c "$config" render --output "$out/$(basename "$example").d" 2>/dev/null
  python3 scripts/verify-quadlets.py "$out/$(basename "$example").d"
done

echo "==> documentation links"
python3 scripts/verify-docs-links.py

echo "==> forbidden content"
fail=0
if git ls-files | grep -E '(^|/)(booeluo\.yaml|renovate\.json|rendered/.*|secrets/.*|unseal/.*|shares\.json.*|\.env(\.[^/]+)?)$|\.(key|pem|crt|der|p12|pfx|gpg)$' | grep -v '\.example$'; then
  echo "ERROR: these files must not be tracked" >&2; fail=1
fi
# The [x] brackets keep this script from matching itself.
if git grep -nE '/hom[e]/[a-z]+/|BEGIN ([A-Z]+ )*PRIVAT[E] KEY-|gh[p]_[A-Za-z0-9]{20}|github_pa[t]_[A-Za-z0-9_]{20}'; then
  echo "ERROR: personal path or credential in a tracked file" >&2; fail=1
fi
if git grep -nE -e '--privilege[d]|Network=hos[t]|(podman|docker)\.soc[k]|AutoUpdate=registr[y]' -- templates scripts Makefile booeluo.yaml.example; then
  echo "ERROR: forbidden container option" >&2; fail=1
fi
[[ "$fail" -eq 0 ]]
echo "OK: all checks passed"
