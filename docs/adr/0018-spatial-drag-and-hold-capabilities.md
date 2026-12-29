# ADR 0018: Spatial drag, template matching and press-and-hold capabilities

Status: accepted
Date: 2026-12-29

## Context

The initial slider detector found a vertical contrast gap in a simple visual panel. That is sufficient for DataDome-style gaps but not for common jigsaw-piece sliders such as GeeTest v4, where the target is the only matching cut-out in a photographic background. Press-and-hold controls (HUMAN/PerimeterX) also require a sustained trusted pointer press rather than a click, and image-only challenges benefit from sending the model only the active challenge at native detail.

Open-source solvers were consulted for architecture, not copied:

- [QIN2DIM/hcaptcha-challenger](https://github.com/QIN2DIM/hcaptcha-challenger) separates binary image, area-select, drag and multi-select challenge families, uses coordinate grids/spatial reasoning prompts and specialised drag skill descriptions.
- [quangg-anh/slide-captcha-slover](https://github.com/quangg-anh/slide-captcha-slover) and the GeeTest v4 notes for [wafer-py](https://pypi.org/project/wafer-py/) describe decoding the background and piece images, computing edge maps, locating the cut-out with normalized template correlation and translating the match into slider travel.
- [wafer-py's PerimeterX notes](https://pypi.org/project/wafer-py/) and related press-and-hold solvers describe a 6–10 second trusted hold with human-like pointer motion and a guaranteed release.

## Decision

- **Active-frame crop:** BYOK screenshots are clipped to the largest visible matching verification frame (or the visible declarative inline selector), not the full desktop viewport. Coordinates stay normalized 0..1000 relative to the attached image and map back through the crop rectangle. This preserves tile and shape detail for hCaptcha/reCAPTCHA/GeeTest while the same pointer dispatch remains viewport-CSS based.
- **Generic edge-template slider:** Declarative profile metadata may identify a background image, movable piece image, handle and track. The engine fetches the authored images through the page's own network context (so session proxy/cookies apply), builds Sobel-like gradient maps, masks transparent piece pixels, computes zero-mean normalized cross-correlation along the piece's rendered vertical lane (falling back to full search when confidence is low), scales the peak to CSS pixels and dispatches the existing trusted drag trajectory. A confidence floor of 0.25 and a bounded readiness retry prevent wild drags. This is implemented in pure Go with no OpenCV dependency.
- **Inline challenge surfaces:** A profile may declare visible inline widget selectors. A visible inline match is ranked as a challenge candidate, cropped by its rendered bounds and solved by template/vision capabilities even when no iframe URL matches. GeeTest v4 uses this path.
- **Trusted hold:** The shared pointer engine gains `moveAndHold`: human-like approach, real CDP mousePressed, 6.5–8s variable duration for generic DOM hold controls, bounded hand tremor while down, and release on every error/cancellation path. BYOK may return `{"action":"hold","x":...,"y":...,"durationMs":...}` (clamped to 1.5–15s). Generic DOM probing identifies visible Press & Hold / 按住 controls and routes them to hold rather than click.
- **Expanded metadata and attribution:** HUMAN/PerimeterX (`px-cdn.net`, `px-cloud.net`, `#px-captcha`) profile metadata is added for inline/frame discovery. GeeTest success includes its `geetest_lock_success` lock marker. Success still requires DOM/token/cookie evidence, never dispatch alone.

## Consequences

- GeeTest v4's live adaptive demo was solved by the pure-Go edge-template slider: one trusted drag of the computed distance was observed with the success state. A synthetic texture unit test independently checks cut-out localization.
- Press-and-hold is verified with a loopback trusted-pointer fixture; no live HUMAN/PerimeterX target was available for qualification, and its telemetry/WASM checks remain outside this repository's guarantees.
- BYOK image-grid/reCAPTCHA and cropping paths remain opt-in and attributed; after active-frame cropping and a 24-step budget, live hCaptcha abstract-shape challenges were solved by deepseek-flash. Tencent Captcha (TCaptcha) drag-element frames (`captcha.gtimg.com/static/template/drag_ele...`) are a declarative profile using the same cropped BYOK drag action; a live mafengwo.cn page was solved with one trusted drag. The visible “混元AI生成” watermark is only the background image attribution, not the challenge provider.
