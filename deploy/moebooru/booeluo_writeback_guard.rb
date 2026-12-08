# booeluo writeback guard v2, installed in the pinned normal image.
#
# Problem (reports/writeback-spike.md, upstream
# fc5b4e2810d799075cfc28b350d6a819ea8f3100): Post#commit_tags (after_save)
# merges `old_tags`/`tags` against the cached_tags that Post.find loaded at
# the start of the request, without a lock, then rewrites posts_tags with
# DELETE + INSERT. Two overlapping writers (API or native UI) can silently
# erase each other's changes with HTTP 200, or collide with a 500
# (UniqueViolation on posts_tags).
#
# Fix: every tag commit first locks the post row (SELECT ... FOR UPDATE in
# the save transaction, which after_save callbacks run in) and re-reads
# cached_tags, so the three-way merge always uses the latest committed tags
# and the DELETE/INSERT of concurrent commits is serialised. Because every
# writer (post#update, update_batch, revert_tags, history undo, the native
# edit form) reaches commit_tags, the lock covers them all.
#
# Optional precondition: a post#update request carrying the top-level
# parameter `booeluo_expected_tags` (space separated) is applied only when
# the post's current tag set, read under the lock, equals that set (order
# and duplicates ignored, names normalised like Tag.scan_tags). Otherwise
# the transaction is rolled back and the response is HTTP 409 with
# {"success":false,"reason":"booeluo_precondition_failed"}. Requests without
# the parameter behave as upstream (plus the lock).
#
# Capability: GET /booeluo/writeback_capabilities.json answers a static
# description, so a client can detect the patch. Clients must still verify
# the precondition actively (a mismatching expected set must answer 409)
# before relying on it.
module BooeluoWritebackGuard
  VERSION = 2
  PARAM = "booeluo_expected_tags".freeze
  THREAD_KEY = :booeluo_expected_tags
  ADDITIVE_KEY = :booeluo_additive_writeback
  ADDITIVE_PATH = "/booeluo/writeback_tags.json".freeze
  PLAIN_TAG = /\A[a-z0-9_()!?'.][a-z0-9_()!?'.-]{0,99}\z/
  RESERVED = %w[hold unhold show hide flag q s e tagme].freeze

  class PreconditionFailed < StandardError; end
  class NonAdditive < StandardError; end

  def self.capabilities
    {
      booeluo_writeback_guard: VERSION,
      post_row_lock: true,
      expected_tags_precondition: PARAM,
      precondition_status: 409,
      additive_path: ADDITIVE_PATH
    }
  end

  def self.with_expected(value, additive: false)
    previous = Thread.current[THREAD_KEY]
    previous_additive = Thread.current[ADDITIVE_KEY]
    Thread.current[THREAD_KEY] = value
    Thread.current[ADDITIVE_KEY] = additive
    yield
  ensure
    Thread.current[THREAD_KEY] = previous
    Thread.current[ADDITIVE_KEY] = previous_additive
  end

  module PostLock
    def commit_tags
      return super if new_tags.nil? || id.nil?

      locked = self.class.connection.select_value(
        self.class.sanitize_sql_array([ "SELECT cached_tags FROM posts WHERE id = ? FOR UPDATE", id ])
      )
      # Re-read under the lock: the merge in super uses cached_tags.
      self[:cached_tags] = locked.to_s
      clear_attribute_changes([ :cached_tags ])

      expected = Thread.current[BooeluoWritebackGuard::THREAD_KEY]
      unless expected.nil?
        want = Tag.scan_tags(expected.to_s).uniq.sort
        have = locked.to_s.scan(/\S+/).uniq.sort
        raise BooeluoWritebackGuard::PreconditionFailed, "tags changed" if want != have
      end
      additive = Thread.current[BooeluoWritebackGuard::ADDITIVE_KEY]
      before = locked.to_s.split
      if additive
        # Reject alias substitutions instead of recording misleading origins.
        # Implications may add plain tags, but must not change existing tags.
        canonical = TagAlias.to_aliased(new_tags)
        implied = TagImplication.with_implied(canonical)
        unless canonical.sort == new_tags.uniq.sort && implied.all? { |tag| BooeluoWritebackGuard.plain_tag?(tag) }
          raise BooeluoWritebackGuard::NonAdditive, "canonical plain tags required"
        end
      end
      result = super
      if additive && !(before - self[:cached_tags].to_s.split).empty?
        # Raising inside the save transaction rolls back alias-induced removal.
        raise BooeluoWritebackGuard::NonAdditive, "existing tags must be preserved"
      end
      result
    end
  end

  module ControllerHook
    def self.included(base)
      base.prepend_before_action :booeluo_validate_additive, only: [ :update ]
      base.around_action :booeluo_expected_tags_scope, only: [ :update ]
      base.rescue_from BooeluoWritebackGuard::PreconditionFailed, with: :booeluo_precondition_failed
      base.rescue_from BooeluoWritebackGuard::NonAdditive, with: :booeluo_non_additive
    end

    private

    def booeluo_validate_additive
      return unless request.path_parameters[:booeluo_additive_writeback] == true
      allowed = %w[controller action format id username api_key authenticity_token post booeluo_expected_tags booeluo_additive_writeback]
      fields = params[:post]
      expected = params[BooeluoWritebackGuard::PARAM]
      valid = request.post? && (params.keys - allowed).empty? &&
        params[:id].to_s.match?(/\A[1-9][0-9]*\z/) &&
        params.key?(BooeluoWritebackGuard::PARAM) && expected.is_a?(String) && expected.bytesize <= 101000 && expected.split.length <= 1000 &&
        fields.is_a?(ActionController::Parameters) && (fields.keys - %w[tags old_tags]).empty? &&
        fields.key?(:old_tags) && fields[:old_tags] == "" && fields[:tags].is_a?(String) &&
        fields[:tags].bytesize <= 6464 && fields[:tags].split.length <= 64 &&
        fields[:tags].split.all? { |tag| BooeluoWritebackGuard.plain_tag?(tag) }
      unless valid
        render json: { success: false, reason: "booeluo_invalid_additive_request" }, status: :unprocessable_entity
      end
    end

    def booeluo_non_additive
      render json: { success: false, reason: "booeluo_non_additive_result" }, status: :unprocessable_entity
    end

    def booeluo_expected_tags_scope(&block)
      if params.key?(BooeluoWritebackGuard::PARAM)
        BooeluoWritebackGuard.with_expected(params[BooeluoWritebackGuard::PARAM].to_s, additive: request.path_parameters[:booeluo_additive_writeback] == true, &block)
      else
        BooeluoWritebackGuard.with_expected(nil, &block)
      end
    end

    def booeluo_precondition_failed
      body = { success: false, reason: "booeluo_precondition_failed" }
      case request.format.symbol
      when :xml then render xml: body.to_xml(root: "response"), status: :conflict
      when :json then render json: body, status: :conflict
      else render plain: "Tags changed since they were read.\n", status: :conflict
      end
    end
  end

  def self.plain_tag?(tag)
    tag.is_a?(String) && tag.match?(PLAIN_TAG) && !RESERVED.include?(tag)
  end

  def self.install!
    return if Post.instance_variable_get(:@booeluo_writeback_guard)

    Post.prepend(PostLock)
    PostController.include(ControllerHook)
    Post.instance_variable_set(:@booeluo_writeback_guard, true)
  end
end

# Static capability description (no authentication, no data): a plain Rack
# endpoint, so no controller (and no helper loading) is involved.
Rails.application.routes.prepend do
  post "booeluo/writeback_tags.json", to: "post#update", defaults: { format: "json", booeluo_additive_writeback: true }
  get "booeluo/writeback_capabilities(.:format)",
      to: lambda { |_env|
        [ 200, { "content-type" => "application/json; charset=utf-8", "cache-control" => "no-store" },
          [ BooeluoWritebackGuard.capabilities.to_json ] ]
      }
end

Rails.application.config.to_prepare { BooeluoWritebackGuard.install! }
