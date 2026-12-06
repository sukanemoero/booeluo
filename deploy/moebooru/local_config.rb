# Moebooru native configuration for the booeluo deployment (P1 B2).
#
# Installed at /app/config/local_config.rb by deploy/moebooru/Containerfile
# and loaded by upstream config/init_config.rb after its defaults. This file
# is trusted, version-controlled administrator code: it holds no secret and
# is never writable through any API. Secrets are read from files (Compose
# secrets); the database connection is not configured here at all: the
# entrypoint runs Rails through `booru-config exec`, which passes
# MB_DATABASE_URL in the process environment only (docs/booru.md).
#
# Environment (all optional unless noted):
#   MB_PASSWORD_SALT_FILE     password salt (default /run/secrets/moebooru_password_salt,
#                             required). Changing it invalidates every password.
#   MB_SECRET_KEY_BASE_FILE   Rails secret_key_base (default
#                             /run/secrets/moebooru_secret_key_base, required)
#   MB_APP_NAME               site name and session cookie name (default booeluo)
#   MB_SERVER_HOST            host[:port] used in generated absolute URLs
#                             (default moebooru:3000, the internal endpoint)
#   MB_URL_BASE               absolute base URL (default http://<MB_SERVER_HOST>)
#   MB_ADMIN_CONTACT          contact address shown by the site (default
#                             admin@example.invalid; mail delivery is not configured)
#   MB_MEMCACHE_SERVERS       read by upstream init_config (unset: Rails default cache)

read_secret = lambda do |env, default|
  path = ENV.fetch(env, default)
  value = begin
    File.read(path).strip
  rescue SystemCallError => e
    raise "booeluo local_config: cannot read #{env} (#{path}): #{e.class}"
  end
  raise "booeluo local_config: #{env} (#{path}) is empty" if value.empty?
  value
end

CONFIG["app_name"] = ENV.fetch("MB_APP_NAME", "booeluo")
CONFIG["server_host"] = ENV.fetch("MB_SERVER_HOST", "moebooru:3000")
CONFIG["url_base"] = ENV.fetch("MB_URL_BASE", "http://#{CONFIG["server_host"]}")
CONFIG["admin_contact"] = ENV.fetch("MB_ADMIN_CONTACT", "admin@example.invalid")
CONFIG["email_from"] = CONFIG["admin_contact"]
CONFIG["local_image_service"] = ""
CONFIG["enable_trac"] = false

# Registration is disabled at the application boundary. The upstream setting
# only hides the signup links (it is read by views only); the controller
# actions are refused by config/initializers/zz_booeluo_signup_guard.rb.
# Accounts are created only by the one-shot setup task
# (deploy/moebooru/setup_accounts.rb).
CONFIG["enable_signups"] = false
# Email activation stays off: it would define the activation actions and
# needs mail delivery, which this deployment does not configure.
CONFIG["enable_account_email_activation"] = false

# Moebooru never fetches source URLs on behalf of this deployment's clients
# (the booeluo adapter always uploads the file); keep the documented default
# download bound explicit.
CONFIG["max_image_size"] = 1024 * 1024 * 256

CONFIG["password_salt"] = read_secret.call("MB_PASSWORD_SALT_FILE", "/run/secrets/moebooru_password_salt")
# init_config.rb copies this into ENV["SECRET_KEY_BASE"] (process only).
CONFIG["secret_key_base"] = read_secret.call("MB_SECRET_KEY_BASE_FILE", "/run/secrets/moebooru_secret_key_base")
