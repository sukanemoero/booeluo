# Vision completion limits: auto

This change is independent of conditional image preprocessing. It affects only
`profiles.vision`, not detection, comparison, content rating, embedding or
rerank. Originals, transfer approvals, structured-output validation, routing,
budget gates and finite timeouts remain in place.

## Configure a reviewed capability snapshot

The version-2 registry accepts `max_tokens: auto`. Omit `max_tokens` (or leave
it at zero) to select the same automatic limit when `provider_max_tokens` is
present. `provider_max_tokens` is a pinned completion capability for this
exact model and approved routes, not a spend budget. Optionally supply the
minimum `provider_context_tokens` across those routes. Both are operator-owned
capability metadata, not trusted live provider decisions.

For OpenRouter, obtain a candidate without an inference call:

```sh
bash deploy/resolve-vision-max-tokens.sh google/gemma-4-31b-it deepinfra/turbo
```

The helper reads the official public endpoints catalog and takes the minimum
of the advertised limits for the supplied allowed provider slugs. It fails on
missing limits or absent routes. Use all of the entries from `routing.only`;
a bare slug includes its variants. It does not verify current ZDR status,
structured output behavior, prices, account eligibility or runtime latency.
Recheck those independently. If public metadata is unavailable, obtain the
bounds from the provider through an approved operator procedure. For custom
BYOP endpoints, supply the reviewed limits directly. No model or image is sent.

Illustrative merge into the existing vision profile (review the numbers):

```yaml
profiles:
  vision:
    id: or-gemma4-31b-v3-auto-conditional-v2
    analysis_version: v3
    max_tokens: auto
    provider_max_tokens: 16384
    provider_context_tokens: 262144
```

Do not replace the rest of the registry: preserve the existing model,
connection, routing, prices, embedding spaces and approvals. The preceding
example uses the same vision model, routing and preprocessing as the
conditional-v2 Gemma test. Change the profile ID whenever the effective limit
or any other result-affecting setting changes.

## Resolution and compatibility

Auto resolves to the minimum of the advertised completion bound, the
65,536-token application-wide operational ceiling for Vision, and (if
supplied) context length minus the existing conservative worst-case prompt
and image token estimate. The estimate is not an exact tokenizer; the
provider may still refuse a request. An explicit positive `max_tokens`
remains supported and must fit the applicable limit. V3 explicit integers
above 8192 are allowed up to the operational ceiling (and the declared
provider/context caps, if present). Operators should review endpoint limits
before selecting an explicit integer. V1/V2 without capability metadata keep
their previous validated bounds. Legacy omitted or zero values without a
capability snapshot keep 768/4096/8192 respectively; explicit `auto` without a
positive provider bound is refused rather than guessed. The literal `auto`
is supported in the version-2 registry, not the unversioned legacy format.

The resolved integer is used consistently in HTTP requests, cost estimates,
profile fingerprints, and the non-secret `make ai-check` profile summary.
There is no implicit network discovery during startup, validation, migration
or worker execution. This keeps accepted plans deterministic across roles and
restarts. Refresh the capability snapshot deliberately when changing models
or providers; if the effective integer changes, use a new immutable profile
ID. Never overwrite a registered profile or reinterpret an accepted job.

## Timeouts and rollout

Higher generation limits can take longer. Review the existing `request_timeout`
on the selected connection and `vision.worker.handler_timeout` in the active
application YAML. For example, for the 16K Gemma evaluation, start with a 5m
connection timeout and 6m Vision handler timeout (within the existing 10m
bounds). These are examples, not guarantees. Keep the handler deadline above
the HTTP timeout with allowance for storage, reservation and settlement. A
shared connection also serves other capabilities, whose own worker deadlines
continue to apply. No automatic retry with an unbounded or increased token
limit is introduced; `finish_reason=length` still fails strict output
validation. The existing USD cap remains authoritative.

After testing the code, let old profile-bound work settle, back up local
configuration, merge the reviewed snapshot under a fresh profile ID, and run
`make ai-check && make ai-up`. Check the reported effective `max_tokens`, and
use a new authorized, non-private test fixture. A job Retry keeps its old
profile. V5 refresh does not rerun Vision, so do not assume it repairs old
truncated Vision output. Preserve all existing images and vectors.

```sh
go test ./internal/infrastructure/providers/...
go test ./internal/modules/aiwire/...
go test ./cmd/migrate/...
go test ./...
```
