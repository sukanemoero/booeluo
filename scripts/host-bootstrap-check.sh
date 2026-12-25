#!/usr/bin/env bash
# Read-only host compatibility check for Booeluo Rootless Podman deployment.
set -euo pipefail

echo "=== Host Info ==="
uname -srm
echo "uid=$(id -u) user=$(id -un) XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-<unset>} XDG_DATA_HOME=${XDG_DATA_HOME:-<unset>}"
[[ "$(id -u)" -ne 0 ]] || { echo "FAIL: must run as non-root user"; exit 1; }

echo "=== CLI Versions ==="
for c in podman systemctl python3 openssl jq gh gpg curl; do
  if command -v "$c" >/dev/null 2>&1; then
    printf "  %-10s %s\n" "$c" "$("$c" --version 2>&1 | head -n 1)"
  else
    printf "  %-10s MISSING\n" "$c"
  fi
done

echo "=== Podman Rootless Check ==="
podman info --format 'rootless={{.Host.Security.Rootless}} cgroup={{.Host.CgroupsVersion}} selinux={{.Host.Security.SELinuxEnabled}}'

echo "=== subuid / subgid ==="
grep -E "^($(id -un)|$(id -u)):" /etc/subuid /etc/subgid || echo "WARN: subuid/subgid entry missing"

echo "=== systemd lingering ==="
loginctl show-user "$(id -un)" -p Linger 2>/dev/null || echo "WARN: unable to inspect loginctl Linger"
