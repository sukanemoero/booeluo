# booeluo writeback guard (S5, optional deployment-local patch). Installed as
# config/initializers/zz_booeluo_writeback_guard.rb by
# deploy/moebooru/Containerfile.writeback-guard (a separate image tag; the
# default image does not contain it).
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
  VERSION = 1
  PARAM = "booeluo_expected_tags".freeze
  THREAD_KEY = :booeluo_expected_tags

  class PreconditionFailed < StandardError; end

  def self.capabilities
    {
      booeluo_writeback_guard: VERSION,
      post_row_lock: true,
      expected_tags_precondition: PARAM,
      precondition_status: 409
    }
  end

  def self.with_expected(value)
    previous = Thread.current[THREAD_KEY]
    Thread.current[THREAD_KEY] = value
    yield
  ensure
    Thread.current[THREAD_KEY] = previous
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
      super
    end
  end

  module ControllerHook
    def self.included(base)
      base.around_action :booeluo_expected_tags_scope, only: [ :update ]
      base.rescue_from BooeluoWritebackGuard::PreconditionFailed, with: :booeluo_precondition_failed
    end

    private

    def booeluo_expected_tags_scope(&block)
      if params.key?(BooeluoWritebackGuard::PARAM)
        BooeluoWritebackGuard.with_expected(params[BooeluoWritebackGuard::PARAM].to_s, &block)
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
  get "booeluo/writeback_capabilities(.:format)",
      to: lambda { |_env|
        [ 200, { "content-type" => "application/json; charset=utf-8", "cache-control" => "no-store" },
          [ BooeluoWritebackGuard.capabilities.to_json ] ]
      }
end

Rails.application.config.to_prepare { BooeluoWritebackGuard.install! }
