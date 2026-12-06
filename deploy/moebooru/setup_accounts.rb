# booeluo one-shot Moebooru account setup (P1 B2).
#
# Run by the entrypoint (`moebooru-entrypoint accounts`, part of `setup`) as
#   booru-config exec -- bundle exec rails runner /opt/booeluo-moebooru/setup_accounts.rb
# i.e. with the runtime database role (moebooru_app): account rows are plain
# DML. Accounts are never created over HTTP; registration stays disabled.
#
# Creates, when absent:
#   - the initial administrator (level Admin): name MB_ADMIN_NAME, password
#     from MB_ADMIN_PASSWORD_FILE (default /run/secrets/moebooru_admin_password)
#   - the booeluo service account (level MB_SERVICE_LEVEL, default 30
#     Privileged: its uploads are active and it is not subject to the Member
#     daily upload limit; 33 Contributor is accepted; Admin/Mod/Janitor are
#     refused): name MB_SERVICE_NAME (else booru.auth.username of the booeluo
#     configuration MB_BOOELUO_CONFIG), API key from MB_SERVICE_API_KEY_FILE
#     (default /run/secrets/moebooru_service_api_key). It gets a random
#     password nobody knows; it authenticates with username + api_key only.
#
# Repeatable: an existing account is never reset, re-keyed, renamed or
# elevated. Differences are reported (never fixed):
#   - service account API key or level differs  -> exit 3 (Processing could
#     not use it as configured; fix deliberately, see docs/booru.md)
#   - administrator level/password differs      -> warning only (an
#     administrator may legitimately change their password in the UI)
# No secret is printed.
require "json"
require "yaml"
require "securerandom"

module BooeluoAccountSetup
  LOCK_KEY = "booeluo-moebooru-account-setup".freeze
  NAME_RE = /\A[^\p{Space};,]{2,20}\z/
  ALLOWED_SERVICE_LEVELS = [ CONFIG["user_levels"]["Privileged"], CONFIG["user_levels"]["Contributor"] ].freeze
  ADMIN_LEVEL = CONFIG["user_levels"]["Admin"]

  class Failure < StandardError; end

  module_function

  def secret(env, default)
    path = ENV.fetch(env, default)
    v = File.read(path).strip
    raise Failure, "#{env} (#{path}) is empty" if v.empty?
    v
  rescue SystemCallError => e
    raise Failure, "cannot read #{env} (#{path}): #{e.class}"
  end

  def name(env, value)
    raise Failure, "#{env} is required" if value.to_s.empty?
    raise Failure, "#{env} #{value.inspect} is not a valid Moebooru user name (2-20 characters, no whitespace, commas or semicolons)" unless value.match?(NAME_RE)
    value
  end

  def service_name
    return ENV["MB_SERVICE_NAME"] unless ENV["MB_SERVICE_NAME"].to_s.empty?
    path = ENV["MB_BOOELUO_CONFIG"].to_s
    return nil if path.empty?
    YAML.safe_load_file(path, aliases: false).to_h.dig("booru", "auth", "username")
  rescue SystemCallError, Psych::Exception => e
    raise Failure, "cannot read booru.auth.username from #{path}: #{e.class}"
  end

  def run
    admin_name = name("MB_ADMIN_NAME", ENV["MB_ADMIN_NAME"])
    svc_name = name("MB_SERVICE_NAME (or booru.auth.username)", service_name)
    raise Failure, "administrator and service account must differ" if admin_name.casecmp?(svc_name)
    svc_level = Integer(ENV.fetch("MB_SERVICE_LEVEL", ALLOWED_SERVICE_LEVELS.first.to_s), 10)
    unless ALLOWED_SERVICE_LEVELS.include?(svc_level)
      raise Failure, "MB_SERVICE_LEVEL #{svc_level} is not allowed (#{ALLOWED_SERVICE_LEVELS.join(" or ")})"
    end
    admin_pw = secret("MB_ADMIN_PASSWORD_FILE", "/run/secrets/moebooru_admin_password")
    raise Failure, "administrator password must have at least 5 characters" if admin_pw.length < 5
    api_key = secret("MB_SERVICE_API_KEY_FILE", "/run/secrets/moebooru_service_api_key")
    raise Failure, "service API key must be 20-255 URL-safe characters" unless api_key.match?(/\A[A-Za-z0-9_-]{20,255}\z/)

    report = { "admin" => {}, "service" => {} }
    errors = []
    warnings = []
    BooeluoSignupGuard.allow_account_creation do
    User.transaction do
      User.connection.execute("SELECT pg_advisory_xact_lock(hashtext('#{LOCK_KEY}'))")

      # Administrator first: upstream makes the very first account an Admin.
      admin = User.find_by_name(admin_name)
      if admin.nil?
        User.create!(name: admin_name, password: admin_pw, password_confirmation: admin_pw)
        admin = User.find_by_name(admin_name)
        admin.update_columns(level: ADMIN_LEVEL) if admin.level != ADMIN_LEVEL # new account only
        report["admin"]["created"] = true
      else
        report["admin"]["created"] = false
        warnings << "administrator #{admin_name} has level #{admin.level}, expected #{ADMIN_LEVEL} (not changed)" if admin.level != ADMIN_LEVEL
        warnings << "administrator #{admin_name} password differs from MB_ADMIN_PASSWORD_FILE (not changed)" unless User.authenticate(admin_name, admin_pw)
      end
      report["admin"].merge!("id" => admin.id, "name" => admin.name, "level" => admin.reload.level)

      svc = User.find_by_name(svc_name)
      if svc.nil?
        other = User.where(api_key: api_key).pick(:name)
        raise Failure, "the service API key is already used by account #{other}" if other
        pw = SecureRandom.urlsafe_base64(32)
        User.create!(name: svc_name, password: pw, password_confirmation: pw)
        svc = User.find_by_name(svc_name) # reload: clears the virtual password
        svc.level = svc_level
        svc.api_key = api_key
        svc.save!
        report["service"]["created"] = true
      else
        report["service"]["created"] = false
        errors << "service account #{svc_name} API key differs from MB_SERVICE_API_KEY_FILE (not changed)" if svc.api_key != api_key
        errors << "service account #{svc_name} has level #{svc.level}, expected #{svc_level} (not changed)" if svc.level != svc_level
      end
      svc.reload
      report["service"].merge!("id" => svc.id, "name" => svc.name, "level" => svc.level, "api_key_matches" => svc.api_key == api_key)
    end
    end
    report["users_total"] = User.count
    report["warnings"] = warnings
    report["errors"] = errors
    $stdout.puts(JSON.generate(report))
    warnings.each { |w| warn "setup_accounts: warning: #{w}" }
    errors.each { |e| warn "setup_accounts: error: #{e}" }
    errors.empty? ? 0 : 3
  rescue Failure, ActiveRecord::RecordInvalid, ArgumentError => e
    warn "setup_accounts: #{e.class}: #{e.message}"
    2
  end
end

exit BooeluoAccountSetup.run
