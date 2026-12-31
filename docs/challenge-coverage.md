# Challenge solver coverage (Capzy task matrix)

This is the dated working matrix for the common challenge families listed by Capzy's Python SDK (`https://github.com/capzy-ai/capzy-pip`). It records Aperture's local/browser capabilities, not a claim that every site variant is solved. See [ADR 0014](adr/0014-built-in-challenge-solver.md), [ADR 0017](adr/0017-byok-llm-image-challenges.md) and [ADR 0018](adr/0018-spatial-drag-and-hold-capabilities.md).

| Capzy family | Aperture capability | Current qualification |
| --- | --- | --- |
| Cloudflare Turnstile / Challenge | Declarative Turnstile frame and interstitial profiles; generic click/passive wait | Loopback click and interstitial fixtures pass; real-site direct traffic remains network-dependent, no pass-rate claim |
| reCAPTCHA v2 / Enterprise widget | Declarative profile, same-process frame discovery, per-owner visible-frame ranking, active-frame BYOK image agent | Live demo solved via deepseek-flash (image grid); token verified; hidden 0x0/preloaded duplicate Enterprise frames are ignored in favor of the visible challenge frame |
| reCAPTCHA v3 / Enterprise / invisible score tasks | No standalone token-generation integration | Not implemented; local browser can wait for normal page score behavior only |
| hCaptcha | Declarative profile, active-frame crop, BYOK visual agent | Live abstract-shape demo solved (attempts 8, token length 2562); variant accuracy is model-dependent |
| GeeTest v4 slide | Declarative inline selectors plus pure-Go edge-template slider matching | Live adaptive demo solved with one trusted template-matched drag |
| GeeTest v3 / other interactive variants | Generic click/slider/BYOK capabilities; profile metadata present | Not live-qualified for non-slide variants |
| Tencent Captcha (TCaptcha) | Declarative `tencent` profile for `captcha.gtimg.com`/TCaptcha drag frames; cropped BYOK drag | Live mafengwo.cn POI page solved with one trusted drag; page content loaded |
| Friendly Captcha | Declarative `friendlycaptcha` profile for `frcapi.com` widget; response-token evidence | Live public test page solved automatically (state completed; token observed) |
| MTCaptcha | Declarative `mtcaptcha` profile, no-drag text image, scrolled BYOK crop and typing | Live public page solved (attempts 2; verified hidden token 522 bytes) |
| ALTCHA | Declarative inline `altcha-widget` selector, compact threshold, scrolled clip fix and verified-state marker | Live playground solved (attempts 3; verified token 516 bytes) |
| AWS WAF Challenge / CAPTCHA | Declarative `awswaf` frame/passive script-resource profile; cookie token evidence; generic click/slider/BYOK | Passive script-metadata fixture passes; no live AWS WAF CAPTCHA pass |
| DataDome slider / interstitial | Declarative profile, generic click/drag, pure-Go visual-gap detector, hard-block page detection | Live real slider solved (attempts 1); interstitial fixture passes; hard-block pages report `unresolved` at attempts 0 instead of dragging decorative images |
| HUMAN / PerimeterX | Declarative profile and trusted press-and-hold gesture with bounded tremor and guaranteed release | Generic hold fixture passes; no live HUMAN service pass |
| Arkose / FunCaptcha | Declarative frame profile plus generic click/slider/BYOK capabilities | Not live-qualified |
| CaptchaFox, Lemin, Capy, Yidun, Yandex SmartCaptcha, Binance, Alibaba | Generic capability engine available; provider-specific profiles not yet all added | Not implemented/qualified |
| TikTok, Shopee, Shein, Temu site-specific puzzles | Generic drag/click/BYOK building blocks only | Site-specific solvers not implemented |
| Imperva, Akamai Bot Manager/BMP, Kasada | No protocol/browser-specific profiles | Not implemented |
| ImageToText, MathCaptcha, Coordinates, Rotate API tasks | BYOK can inspect images in a browser context, but standalone answer/token API workflow is not implemented | Not implemented as Capzy task types |

Bounds: audio-only/hard-block challenges and semantic image variants remain model- or provider-dependent. `Session.challenge` records only evidence-backed outcomes; dispatch alone is never success.


## Night-priced additional declarative profiles · 2026-12-29

| Provider/family | Declarative detection added | Qualification |
| --- | --- | --- |
| Yandex SmartCaptcha | `yandex.ru` / `yandexcloud.net` checkbox/advanced frames, inline `.smart-captcha`, `smart-token`, preferred click + activation fallback | Live public demo detected; checkbox clicks did not complete activation consistently and no token was obtained; unqualified |
| Lemin | `leminnow.com` frame/path metadata and inline Lemin cropped-captcha containers | Profile only; no live pass |
| Capy | `capy.me` puzzle frames/inline containers and `capy-puzzle-answer` token evidence | Profile only; no live pass |
| NetEase Yidun | `dun.163.com` / `yidun.com` / `126.net` frame metadata and Yidun inline containers | Profile only; no live pass; click-text challenges need OCR/vision and were not qualified |
| CaptchaFox | `captchafox.com` frame metadata and `.captchafox` inline container | Profile only; no live pass |
| Alibaba Cloud CAPTCHA | `aliyun.com` / `alicdn.com` nocaptcha/scaptcha frame metadata and `#nocaptcha` inline containers | Profile only; no live pass |
| Imperva | Interstitial title markers for Incapsula request-unsuccessful pages | Passive metadata only; no live pass |
| GeeTest v3 | Extended `geetest.com` frame paths with `/get.php` | Profile only; only v4 Slide has live evidence |

These additions reuse the same frame/inline discovery, click/drag/hold, BYOK and token-evidence engine; none is claimed solved without real evidence.


## FuckCaptcha field-guide cross-check · 2026-12-29

The public [FuckCaptcha field guide](https://github.com/vsmutok/FuckCaptcha) currently lists 39 CAPTCHA documents (40+ named families). Aperture already covers Cloudflare, reCAPTCHA, hCaptcha, GeeTest, Arkose, AWS WAF, DataDome, HUMAN, Tencent, Friendly, MTCaptcha, ALTCHA, Yandex, Lemin, Capy, Yidun, CaptchaFox, Alibaba and Imperva. Additional declarative metadata now added from that guide's identification signals:

| FuckCaptcha family | Added detection signals | Qualification |
| --- | --- | --- |
| ARCaptcha | `.arcaptcha` container, `arcaptcha.co` frame metadata, `arcaptcha-token` | Live demo `demo.arcaptcha.co` detected and BYOK clicked its checkbox repeatedly; no completion/token observed, so unqualified |
| atbCAPTCHA | `aisecurius.com` frames and atb inline containers | Profile only; no live pass |
| CutCaptcha | `cutcaptcha.com` frame metadata, `cap_token` evidence | Profile only; no live pass |
| Procaptcha (Prosopo) | `prosopo.io` scripts/frames, `.procaptcha`, `procaptcha-response` | Profile only; no live pass |
| Shumei | `fengkongcloud.cn` frames and `.smCaptcha`/`.sm-slider` containers | Profile only; no live pass |
| VAPTCHA | `vaptcha.com` frames, inline containers and `vaptcha_token` evidence | Profile only; no live pass |
| VK Captcha | `id.vk.com`/`id.vk.ru` `/not_robot_captcha` frames and preferred checkbox click | Profile only; no live pass; PoW/fingerprint/`success_token`/`remixstlid` not implemented |
| Cap | `<cap-widget>` inline selector, success markers and `cap-token` | Profile only; no live pass |
| Amazon legacy CAPTCHA | Interstitial title markers and form image selector | Passive profile only; no live pass; distinct from AWS WAF |
| BotDetect | `CaptchaImageHandler.ashx` / botdetect image selector | Profile only; self-hosted text image needs generic text-input support |
| Audio CAPTCHA | No audio challenge solver or STT in Aperture | Not implemented; text/visual BYOK is not an audio decoder |
| Flicker CAPTCHA | Temporal frame averaging described by the guide | Not implemented; needs canvas/frame accumulation and OCR |
| Generic/normal text CAPTCHA | Generic BYOK text reading can help in browser contexts | No universal profile or standalone OCR task |
| Fake CAPTCHA / ClickFix | Not a real challenge | Not a solver target; instructing terminal paste is not verification |

The metadata additions reuse the existing frame/inline scanner, trusted pointer and BYOK pipelines; none of the newly added profiles is claimed live-qualified except where a pass is recorded in VALIDATION.
