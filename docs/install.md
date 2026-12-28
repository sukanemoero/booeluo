# Install

## Prerequisites

- Linux with rootless Podman 5 or later, `systemd --user` and cgroup v2. Tested with Podman 6.2.1.
- Python 3.12 or later, `openssl` 3.2 or later (or `keytool`), `gpg`, `git`, `make`, `curl`, `jq`.

`./scripts/host-bootstrap-check.sh` shows what the host has.

## 1. Install

```bash
make install
```

| Step | Done for you |
| --- | --- |
| Configuration | `booeluo.yaml` for this host with local HTTPS, only if the file does not exist |
| Security | `booeluo-security` at the locked version in `~/.local/share/booeluo/security/source` |
| Keys | passwords, certificates and the GPG key for the OpenBao unseal shares |
| Services | images, databases, migrations, start, health checks, start at boot |

It stops before the first change and lists every conflict: used ports, foreign containers or units, or data whose keys are
missing. `make preflight` runs only this check. Repeating `make install` keeps all secrets, certificates and data.

*Verify:* the output says `READY`. Then run `./scripts/smoke-e2e.sh https://127.0.0.1:8443`.

**Back up the folders it prints.** Without them the data cannot be opened again.

### Development version

```bash
git clone --branch dev https://github.com/sukanemoero/booeluo.git
cd booeluo
make install CHANNEL=dev
```

With `CHANNEL=dev` (or on a fresh `dev` branch clone), the generated `booeluo.yaml` sets `platform.channel: dev` and
`platform.release: dev`. Service images default to the `:dev` GHCR tags published by each service repository with
`imagePullPolicy: Always`, while infrastructure defaults use built-in pinned references with
`imagePullPolicy: IfNotPresent` (every component can also be overridden directly in `booeluo.yaml`).
During `install`, `pull`, and `sync`, Booeluo resolves every tag to an immutable digest,
verifies OCI provenance labels and cross-role commit consistency, and persists the exact resolved deployment in
`<data_dir>/deployment-state.json`. Nothing is built on this host, and no lockfile, cross-repository dispatch token,
or GitHub CLI (`gh`) is required.

`CHANNEL` only applies when creating a brand-new `booeluo.yaml`; it never overrides an existing configuration file.

### Declarative image overrides and pull policies

Every service, Backend role, Core ingestion/ClamAV, Security component, and infrastructure instance accepts optional
`image` and `imagePullPolicy` fields (`Always`, `IfNotPresent`, `Never`):

```yaml
services:
  core:
    image: ghcr.io/sukanemoero/booeluo-core:dev
    imagePullPolicy: Always
  frontend:
    image: ghcr.io/sukanemoero/booeluo-frontend-frontend:dev
    imagePullPolicy: Always
  backend:
    imagePullPolicy: Always
    images:
      api: ghcr.io/sukanemoero/booeluo-backend/processing-api:dev
      migrate: ghcr.io/sukanemoero/booeluo-backend/processing-migrate:dev
```

- `Always`: always pulls from the registry during `install` / `pull` / `sync`; fails closed if the pull fails.
- `IfNotPresent`: pulls only when absent locally (default for immutable `@sha256:` or `sha256:` references).
- `Never`: uses locally built OCI images only without contacting any registry; pins the immutable local image ID.

`make up`, `make restart`, and automatic `systemd --user` restarts always run with `Pull=never` and reuse the
already-deployed immutable image without silently upgrading. Note that OCI labels (`org.opencontainers.image.source` /
`.revision`) verify build metadata consistency; they do not by themselves prove cryptographic authenticity.

## 2. Create the first user

Import the printed CA file into the browser. During installation, Booeluo provisions the initial application-realm administrator (`admin`) in Keycloak (marked as bootstrap-managed) and links it to a native Core admin account. Read its generated temporary password from `secrets/initial-admin.password` (mode `0600`; never printed to logs):

```bash
cat "$DATA_DIR/secrets/initial-admin.password"
```

Open the printed Frontend origin in your browser, sign in as `admin` with the temporary password, and complete the required password change immediately. Remove the temporary password file once password and MFA are configured. If bootstrap stops partway through, `make install` fails explicitly; re-run `make install` or `make up` after fixing the cause to reconcile missing role mappings without resetting passwords or adopting an unrelated same-name user.

For low-level realm administration only, you can open the printed *Users* address as `bootstrap-admin` (it is not an application user account). Create additional platform users in the realm `booeluo`.

## 3. Change something

Edit `booeluo.yaml`, then:

```bash
make sync DRY=1    # show the changes
make sync
```

## Production: your own GPG key

By default the GPG key is in `~/.local/share/booeluo/gpg`, on the same disk as the unseal shares it encrypts. Whoever
copies the whole disk can open OpenBao. To avoid that, set these keys under `services.security` before the first
installation, and keep home and passphrase on tmpfs. You then have to supply them after every boot, so start at boot is off.

| Key | Value |
| --- | --- |
| `gpg_home` | GPG home on tmpfs, mode 0700, for example `/run/user/1000/booeluo-gpg` |
| `gpg_recipient` | Full fingerprint of a key that can encrypt |
| `gpg_passphrase_file` | File on tmpfs, mode 0600; omit it for a key without passphrase |

## Integrated application plane defaults

Fresh integrated installs enable Core direct upload scanning (`services.core.direct_ingestion: true`) and allow
`worker-vision` to start idle without a static `providers:` overlay file. Client synchronization uses the scoped
`booeluo-realm-sync` service account when `<secrets_dir>/keycloak-realm-sync-client.secret` is present, and AI
providers (Connections, Models, Profiles, credentials, TLS, and ACLs) are managed dynamically from the **AI Providers**
workspace in the Frontend sidebar without requiring `services.frontend.web_admin_writes`.

### Native Core image analysis on dev

New dev configurations include the four Backend workers required by targeted Profile Apply:
`worker-embedding`, `worker-vision`, `worker-ingestion` (verified-source consumer), and
`worker-attributes` (job-bound original reads and snapshot fusion).
When using the native Core library without a legacy Booru overlay, keep
`services.backend.uploads_enabled` and `services.backend.booru_enabled` false.
The Backend ingestion worker then operates in verify-only mode; Core continues to own and scan originals.

Existing configuration files are not rewritten by install or update. For an existing dev deployment,
explicitly add the four roles to `services.backend.workers` before resolving and applying a compatible
set of dev images. Keep the old stable preset unchanged; it predates native Profile execution.
An explicit worker list remains authoritative. Native-only mode does not implement legacy uploads or
region crops. Provider execution also requires the operator-owned cumulative budget account
`core-conn-<connection resource ID>`, an active profile, and explicit owner transfer consent.

## Choose how browsers connect

The file that `make install` creates uses local HTTPS. `booeluo.yaml.example` itself uses plain HTTP on
`127.0.0.1:8080`, meant for an HTTPS proxy in front: browsers may drop the `Secure` login cookies on plain HTTP. Choose one
of these and run `make sync`; it also updates the addresses in Keycloak.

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
| `port ... is used by another program` | Stop that program or change the port in `booeluo.yaml`. |
| `its GPG key is not in ...` | Restore `gpg/` from backup, see [Operations](operations.md#the-gpg-key). |
| `gpg_passphrase_file does not exist` | tmpfs was cleared by a reboot. Provide the file again. |
| `the configured GPG key cannot encrypt` | Add an encryption subkey: `gpg --quick-add-key <fingerprint> rsa3072 encr` |
| `is missing ... but volume ... already exists` | Restore the file from backup, see [Operations](operations.md#recover-a-lost-file). |
| `unknown key platform.data_dir` or similar | The key belongs to the v0.1.0 layout. The message names the new one. |
| `no CA in ... already trusts one` | `pki/` was lost while OpenBao kept its data. Restore it from backup. |
| `podman pull failed` | Check the network, or `podman login ghcr.io` if the packages are private. |
| Every start takes 90 seconds | The host never reaches `network-online.target`, and the Security units wait for it. Enable your network manager's wait-online service. |
| Login returns to the start page | The browser dropped the cookie. Use one of the HTTPS options above. |
