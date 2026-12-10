# Conditional analysis preprocessing (v2)

This opt-in change affects AI input artifacts, not Moebooru ingestion or original
storage. Gallery thumbnail generation and upload-security previews are unchanged.
The existing JPEG v1 recipes remain immutable and available to historical jobs.

## Recipe

| Input | Maximum long edge | Soft byte target | Hard byte cap | JPEG quality floor | Minimum retry long edge* |
| --- | ---: | ---: | ---: | ---: | ---: |
| Whole image | 1536 px | 400 KiB | 1 MiB | 75 | 768 px |
| Region | 1024 px | 200 KiB | 512 KiB | 85 | 512 px |

* Never upscale a smaller image. Region crops retain the existing padding policy.

The isolated imagebox validates and decodes the stored input as before. A whole
JPEG or PNG that meets dimensions and the soft byte target may reuse its exact
bytes only if the strict metadata/format safety checks also pass. Otherwise,
try a clean lossless PNG before trying lossy JPEG for opaque images. Crops start
from the oriented stored original and are encoded as lossless PNG first; do not
crop from the whole analysis derivative. Preserve alpha rather than flatten it
for compression. If needed, retry bounded quality and resolution reductions.
Keep the best admissible result when the soft target is unattainable; fail if
no candidate fits the hard cap. The recorded digest, media type, and dimensions
are those of the actual output. Existing transfer policy and provider-specific
limits still apply. These targets are proposed defaults, not measured quality
or performance guarantees. Changing the recipe requires a new identity.

## Activation (registry version 2)

First test in an isolated environment and drain existing jobs. Keep the current
registry and vector spaces backed up. This fragment illustrates only the keys to
change in the existing provider YAML; retain all other required fields. Do not
replace the complete configuration with this fragment.

```yaml
version: 2
analysis_preprocessing: conditional-v2
profiles:
  vision:
    id: vision-conditional-v2
  content_rating:
    id: rating-conditional-v2
  embedding:
    id: embedding-conditional-v2
    space: visual-conditional-v2
  regions:
    id: regions-conditional-v2
  compare:
    id: compare-conditional-v2
```

Use unique unused IDs for each configured image-consuming profile, and a new
whole-image embedding space; omit blocks for disabled capabilities. Region and
enriched representation profile/space identities are derived from the new
preprocessing identity. Do not overwrite an existing profile or reuse a legacy
vector space. Rebuild all affected roles and provision profiles through the
existing migrate workflow before admitting new jobs. Use the same registry
configuration for API, provisioner, and AI workers. Confirm the selected
providers support JPEG and PNG and their individual input limits before enabling
this recipe. No external transfer is enabled by this setting.

Existing accepted jobs keep their persisted plan and recipe; workers configured
only with the new provider IDs may not be able to serve older jobs. Drain them
or retain compatible legacy workers/configuration. Do not assume that a refresh
plan generates missing artifacts: existing images may require a separate
reprocessing/backfill workflow that includes the attributes and crop steps.
This patch does not implement bulk backfill, automatic migration of existing
vectors, or production rollout. Do not delete old artifacts or originals.

## Validation

Run the focused tests for imaging, imagebox, derivatives, analysisprep,
attributes, regions, aiwire and the affected worker commands, followed by the
repository's normal full test and integration suite. Confirm original hashes
are unchanged, inspect actual payload sizes and media types, and compare
recognition and retrieval quality before enabling production traffic. Test
legacy jobs and new jobs separately, including clean small inputs, EXIF and
other metadata, transparency, large crops, hard-cap errors, and mixed profiles.
