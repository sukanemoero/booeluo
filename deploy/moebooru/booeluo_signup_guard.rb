# booeluo signup guard (P1 B2). Installed as
# config/initializers/zz_booeluo_signup_guard.rb by deploy/moebooru/Containerfile.
#
# Registration is disabled at the application boundary. Upstream
# CONFIG["enable_signups"] only hides the signup links in the views; the
# controller still creates accounts. On the pinned revision
# (fc5b4e2810d799075cfc28b350d6a819ea8f3100) the only actions that reach
# User.create/User.new for a new account are UserController#create
# (POST user/create, any format) and UserController#signup (GET/POST
# user/signup, the registration form). Other user routes change existing
# accounts only (invites, activate_user/resend_confirmation are not defined
# with email activation off; admin/reset_password is admin-only).
#
# The guard is prepended so it runs before every other callback (CSRF
# verification, set_current_user, ...): a refused request never reaches the
# action, whatever the format, session or CSRF token. It is not a URL
# filter and does not change authentication. Accounts are created only by
# the one-shot setup task (deploy/moebooru/setup_accounts.rb).
module BooeluoSignupGuard
  GUARDED_ACTIONS = %i[create signup].freeze

  # Defense in depth below the controllers: no User row is ever inserted
  # unless the one-shot setup task opened an account-setup block (a
  # thread-local flag set only by deploy/moebooru/setup_accounts.rb). Any
  # other path that would create an account (present or future upstream
  # code, a console mistake) fails with an error instead.
  def self.allow_account_creation
    previous = Thread.current[:booeluo_account_setup]
    Thread.current[:booeluo_account_setup] = true
    yield
  ensure
    Thread.current[:booeluo_account_setup] = previous
  end

  def self.account_creation_allowed?
    Thread.current[:booeluo_account_setup] == true
  end

  def self.install!
    return if UserController.instance_variable_get(:@booeluo_signup_guard)

    UserController.prepend_before_action :booeluo_refuse_signup, only: GUARDED_ACTIONS
    UserController.class_eval do
      private

      def booeluo_refuse_signup
        Rails.logger.warn("booeluo signup guard: refused #{controller_name}##{action_name}")
        reason = "account registration is disabled"
        case request.format.symbol
        when :json then render json: { success: false, reason: reason }, status: :forbidden
        when :xml then render xml: { success: false, reason: reason }.to_xml(root: "response"), status: :forbidden
        else render plain: "Account registration is disabled.\n", status: :forbidden
        end
      end
    end
    User.before_create do
      unless BooeluoSignupGuard.account_creation_allowed?
        Rails.logger.warn("booeluo signup guard: refused User creation outside the setup task")
        errors.add(:base, "account registration is disabled")
        throw :abort
      end
    end
    UserController.instance_variable_set(:@booeluo_signup_guard, true)
  end
end

Rails.application.config.to_prepare { BooeluoSignupGuard.install! }
