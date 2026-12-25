# Install

## Prerequisites

- Linux with rootless Podman 5 or later, `systemd --user` and cgroup v2. Tested with Podman 6.2.1.
- Python 3.12 or later, `openssl` 3.2 or later (or `keytool`), `gpg`, `make`, `curl`, `jq`.
- A checkout of `booeluo-security` next to this repository, or its path in `services.security.repo_dir`.
- A GPG key that can encrypt. It protects the OpenBao unseal shares. Its home directory and its passphrase file
  must be on tmpfs, so copy them there from your key store after every boot.

```bash
./scripts/host-bootstrap-check.sh
loginctl enable-linger     # keep services running after logout
```

## 1. Configure

```bash
cp booeluo.yaml.example booeluo.yaml
chmod 600 booeluo.yaml
```

Set these keys under `services.security`:

| Key | Value |
| --- | --- |
| `gpg_home` | GPG home on tmpfs, mode 0700, for example `/run/user/1000/booeluo-gpg` |
| `gpg_recipient` | Full fingerprint of the key |
| `gpg_passphrase_file` | File on tmpfs, mode 0600; omit it for a key without passphrase |

*Verify:* `make validate` and `make preflight` print `OK`.

## 2. Install

```bash
make install
```

It can be repeated at any time: existing secrets, certificates and data are kept.

*Verify:* the output ends with `"ready": true`. Then run the end-to-end checks:

```bash
./scripts/smoke-e2e.sh
```

## 3. Create the first user

Open `https://127.0.0.1:18443/admin` and sign in as `bootstrap-admin` with the password in
`~/.local/share/booeluo/secrets/keycloak-bootstrap-admin.password`. Create your own administrator, then delete
`bootstrap-admin`. Create platform users in the realm `booeluo`.

## 4. Choose how browsers connect

The default serves plain HTTP on `127.0.0.1:8080`, meant for an HTTPS proxy in front. Login cookies are `Secure`, so
browsers may drop them on plain HTTP. Choose one of the options below, ideally before the first `make install`
([why](operations.md#change-the-public-address)), then apply it:

```bash
make render && make install-quadlets && make up
```

**Local HTTPS.** Import `~/.local/share/booeluo/pki/ca.crt` into the browser.

```yaml
ingress:
  tls_mode: internal_ca
  public_origin: https://127.0.0.1:8443
```

**Own domain with Let's Encrypt (Cloudflare DNS-01).** Put `CF_API_TOKEN=<token limited to the zone>` into `.env`, mode
0600, and run `make build-caddy`. It prints the value for `caddy_image_override`.

```yaml
ingress:
  tls_mode: cf_dns
  bind_host: 192.0.2.10
  public_origin: https://booeluo.example.com:8443
  oidc_proxy: true
  caddy_image_override: localhost/booeluo-caddy@sha256:<printed digest>
```

**Cloudflare Tunnel.** Put `TUNNEL_TOKEN=<token>` into `.env`, mode 0600, and pin cloudflared 2025.4.0 or later. In the Cloudflare dashboard, route the public
hostname to `http://booeluo-ingress:8080`. Start from
[booeluo.cloudflare.yaml.example](../templates/examples/booeluo.cloudflare.yaml.example).

**No Caddy.** The Frontend serves HTTPS itself on `https://127.0.0.1:18446`.

```yaml
ingress:
  mode: disabled
services:
  frontend:
    listen_mode: https
```

Set `oidc_proxy: true` whenever browsers are not on this host: Keycloak's own port listens on loopback only.

Other layouts: [one shared database](../templates/examples/booeluo.shared-pg.yaml.example),
[external databases, NATS and Security](../templates/examples/booeluo.external-infra.yaml.example).

## Common errors

| Message | Fix |
| --- | --- |
| `gpg_passphrase_file does not exist` | tmpfs was cleared by a reboot. Provide the file again. |
| `the configured GPG key cannot encrypt` | Add an encryption subkey: `gpg --quick-add-key <fingerprint> rsa3072 encr` |
| `is missing ... but volume ... already exists` | Restore the file from backup, see [Operations](operations.md#recover-a-lost-file). |
| `unknown key platform.data_dir` or similar | The key belongs to the v0.1.0 layout. The message names the new one. |
| `no CA in ... already trusts one` | `pki/` was lost while OpenBao kept its data. Restore it from backup. |
| `podman pull failed` | Check the network, or `podman login ghcr.io` if the packages are private. |
| Every start takes 90 seconds | The host never reaches `network-online.target`, and the Security units wait for it. Enable your network manager's wait-online service. |
| Login returns to the start page | The browser dropped the cookie. Use one of the HTTPS options above. |
