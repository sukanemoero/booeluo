# ADR 0001: Local CPU ONNX region detector (deferred)

Status: accepted (not implemented), S4 regions team, 2026-12.

## Context

The region workflow (`internal/core/regions`, `internal/modules/regions`)
takes any detector behind the versioned `region-detect.v1` contract. Two
detectors ship: `synthetic-fixed.v1` (fixed rectangles, always labeled
synthetic, never reported as a detection) and a VLM detector over the vision
provider (constrained JSON boxes, owner transfer approval required). A local
CPU detector would detect faces/persons without sending image bytes out.

We evaluated dghs-imgutils (deepghs) in a throwaway uv environment under
`/tmp` with synthetic images only (no real images, no GPU):

| Item | Finding |
|---|---|
| `dghs-imgutils` 0.19.0 | MIT; full install 606 MB / 59 packages (opencv-contrib, scipy, pandas, scikit-learn) |
| Lean stack (onnxruntime + numpy + pillow) | 158 MB |
| `deepghs/anime_face_detection` | face_detect v1.4 `s` 44.6 MB, `n` 12.1 MB; card license MIT |
| `deepghs/anime_person_detection` | person_detect v1.1 `m` 103.5 MB, `n` 12.1 MB; card license MIT |
| Training stack | Ultralytics 8.0.20 YOLOv8 (AGPL-3.0; Ultralytics asserts its license reaches trained models) |
| CPU latency, 2 threads, 1024x768 | face `s` warm ~127 ms (cold 0.19 s); face `n` ~48 ms; person `m` ~317 ms; person `n` ~48 ms |
| Quality smoke | cartoon face found by face `n` (0.78 / 0.75); person `n` found nothing on the synthetic images |
| Runtime | imgutils pins onnxruntime threads to the CPU count (must be overridden) |

## Decision

Do not implement the local detector now. The package footprint is about
four times the budget for an optional sidecar, and the model weights carry a
license question (MIT model cards over an AGPL training framework that claims
derived models) that needs the owner's legal call, not an engineering one.

## Consequences

- Production region detection is the VLM detector, only for assets with an
  active `external_model` transfer approval; the synthetic detector remains
  for transport tests.
- If revisited: an optional, off-by-default uv service using only the lean
  stack (no imgutils), loopback only, thread count configured, weights
  downloaded by the operator at pinned Hugging Face revisions (face
  `784dc4c0…`, person `e39c744c…`) and never redistributed; it implements
  `regions.Detector` with `Kind: local`, `Remote: false`, score kind
  `model_confidence_uncalibrated`.
- Alternatives seen and not taken: hysts yolov3 / faster-rcnn anime face
  (MIT, PyTorch, large), AnimeHeads-ONNX (license lineage unverified),
  lbpcascade_animeface (classic cascade, weak).
