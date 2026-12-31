# What an Aperture profile separates

A saved profile keeps its own website data. A new profile or a duplicate starts with fresh website state. Returning to an existing profile lets a site recognize its saved session. Two profiles can still share the same computer, network and website account.

Three questions matter when reading a privacy report.

- **Is the data separate?** A second profile should not inherit the first profile’s sign-in cookies or site storage. Checkpoints and portable archives deliberately transfer some state.
- **Can a site observe common characteristics?** Yes. The browser, rendering system, network and device can expose characteristics shared by several profiles.
- **Will a site associate two visits or classify an action as automated?** That depends on information and decisions held by the site. Aperture cannot measure that from the local workspace.

## Saved website account labels

A [website account label](guide.md#website-accounts) is a private note about which profile to use. You supply the platform and a username or email. Aperture never needs a password or a sign-in token for this feature. A stale or mistaken label is possible. Check the active account on the site before acting.

The directory uses the local workspace key and binds each encrypted list to its profile ID. Protect the entire workspace directory and its backups. General state and ordinary event notifications omit the saved labels. The trusted desktop and administrators can read a profile’s labels. A read-scoped agent can check an exact platform and identifier and learn which profiles match. Use that access only for trusted agents.

The optional launch address is separate session evidence. It comes only from a successful launch that already checked the assigned proxy. Opening a label never probes your network. A changed connection revision invalidates the earlier value for the panel.

## Reading What sites see

Opening the report leaves the profile, window settings and session controller unchanged. If an observation is unavailable, the report can show a gap. It never reapplies a configuration to the running browser.

Select a profile and open **Details → What sites see**. An inactive profile shows configuration. With a running browser, the inspector combines policy, observations and any reported gaps. These represent different kinds of evidence.

| Indicator | What it establishes | What remains unknown |
| --- | --- | --- |
| Configured | A setting or launch policy was selected. This includes Canvas mode, geolocation policy and WebRTC policy. | What every request, frame or third party observed. |
| Observed | Aperture obtained a value from a particular browser or page context at a specific time. | What other contexts exposed, or what a server retained. |
| Complete coverage | The tracked settings have no recorded gaps for the contexts covered by this check. | Whether all browser characteristics were examined. |
| Aligned | The limited consistency checks in the inspector found no contradiction. | Whether two profiles are distinguishable or linkable, or whether a service accepts them. |
| Checked route | An echo request used a particular exit address at the time shown. | Where a later connection travelled or what a different service saw. |
| Extension inventory | The local profile contains the listed software metadata. | Whether a site can observe any particular extension. |
| Stealth check result | The isolated-world probe observed, missed or contradicted a specific local surface at the time shown. | Whether a website evaluates that surface, how it combines signals, or whether the session is accepted. |

The [identity report implementation](../internal/browser/identity.go) labels values by source. The [display and identity contract](reference/commands.md#display-identity-and-geometry) describes the limits of context coverage and window measurements.

## Reading the stealth surface audit

A live report also carries `stealthAudit`: ordered local checks with `pass`, `warn`, `fail` or `info`, each naming the observed value and what it means. The audit extends the existing isolated-world identity probe. It reads surfaces a page script can query: the WebDriver flag, headless User-Agent tokens, live client-hint agreement, the Chromium runtime object, PDF plugins, Notification and Permissions agreement, hardware concurrency and memory, touch points, pointer and hover media, screen and window geometry, WebGL renderer, repeated Canvas readback, secure-context media devices, navigator language, resolved time zone and identity context coverage ([ADR 0013](adr/0013-stealth-audit-and-human-rhythm.md)).

`fail` marks a local contradiction or an exposed automation tell in the probed context. `warn` marks a host-dependent signal or limit that deserves review, such as a frame-less window, software rendering on a native engine, missing plugins or a context coverage gap. `info` names surfaces that do not apply in the current context or remain host-authentic: audio graph output, installed fonts, GPU computation timing, and the Linux worker's Xvfb/SwiftShader environment. A summary counts only the checks in that observation. There is no score, no persistence, no third-party service and no reverse engineering of a website's detector. Passing checks do not show that a website accepts the session or that two profiles cannot be linked. Re-run the panel after changing display mode, proxy, locale or engine policy.


## Engine boundaries

| Engine | What the profile controls | What can remain observable |
| --- | --- | --- |
| Standard native Chromium | Separate site state, locale, timezone, viewport, permissions and supported hardware settings. | The installed engine, operating system, host graphics and fonts. Canvas uses the engine default. |
| `persona-chromium` | One coherent identity per profile, set inside the engine from its persona and seed. | The host network, account behavior and any trait the selected persona leaves on the host. Unless you choose otherwise, graphics stay those of the host GPU. |
| Experimental Linux worker | A separate Linux browser environment using its fixed preset. | Linux and software graphics characteristics. Broad Canvas variation is disabled because it broke rendering in the pinned build. This engine has a separate sandbox and qualification risk. |

The optional same-class setting on native engines limits selected reported values to the host class and varies headless display configuration. It does not provide another physical computer. The [native rendering evidence](rendering-validation.md) covers particular builds and fixtures. See the [worker notice](../docker/ENGINE-NOTICE.md) for its separate limitations.

## What remains observable or linkable

| Area | Residual exposure |
| --- | --- |
| Browser and device | The engine family, version, supported features, OS behavior, architecture and underlying computation remain related to the real installation. Pinning a build for continuity does not keep it current. |
| Graphics, display and fonts | Text layout, font availability, graphics capabilities, window state, display behavior and rendering performance can overlap across profiles. WebGPU and other host combinations are outside the published native rendering qualification. |
| Audio, media and peripherals | The application does not provide a complete separate audio system, codec environment, camera, microphone, touch device or sensor inventory. Browser permission rules still apply. |
| Language, location and time | Profile settings affect supported browser values. They cannot establish physical presence or agreement with a network operator’s location records. |
| Network | The real route, its provider, connection behavior, latency and network history remain outside a profile’s control. A configured policy or single route check is limited evidence. |
| Website state | Cookies, stored records, cache and session history can identify a returning profile. Restoring a checkpoint or importing an archive may restore those identifiers. |
| Authentication and account activity | A website can recognize the same login in separate profiles and retain prior sessions, account relationships and transaction records. Some credentials are bound to hardware or the operating system. |
| Input and use | Pacing options affect the movement and timing of supported actions. A site still observes what happened and when. No local input test establishes human identity or human equivalence. |
| Automation and external control | A browser under programmatic control is still automated. Attaching an external framework also moves actions outside Aperture’s ordinary command review and receipt guarantees. |

Whether a characteristic is available depends on the browser, permissions and website. A common characteristic by itself does not prove visits belong to one person. The W3C [browser fingerprinting guidance](https://www.w3.org/TR/fingerprinting-guidance/) explains the difference between observable characteristics, event correlation and stored identifiers.

## Local trust and recovery

The app runs target pages separately from the trusted interface. Agent credentials carry scopes, and a lease identifies who currently controls a session. Approval protects declared proposals. Low-level actions and unrestricted external clients can still affect websites. The browser cannot reverse a completed remote action.

The private workspace contains sensitive data. The entire directory is not encrypted by Aperture. Protect access to the operating-system account, local files, profile copies and exports. A redacted diagnostics preview is a separate artifact with a narrower set of fields.

A successful local test is evidence for the particular boundary it exercises. No detection percentage, guarantee of anonymity or account-safety claim follows. See [support and qualification](SUPPORT.md), [the command reference](reference/commands.md) and [validation history](VALIDATION.md).


## BYOK visual challenge solver

The built-in click, slider and passive challenge solver is local and sends no verification data to an LLM. An optional **BYOK LLM fallback** for image-grid and visual verification is disabled unless `APERTURE_CHALLENGE_LLM_API_KEY` or `APERTURE_CHALLENGE_LLM_KEY_FILE` is set.

When enabled, Aperture may send a JPEG screenshot cropped to the active verification frame or widget, bounded page/frame text, the challenge kind and recent action labels to the configured OpenAI-compatible multimodal endpoint. The provider's own retention, billing and privacy terms apply. The API key is read from the private environment/file (for the installed macOS app, the default private location is `~/Library/Application Support/aperture-browser/workspace/challenge-llm.key`), is not written into workspace state or artifacts, and is redacted from bounded errors and logs. `Session.challenge` exposes only `provider: "byok-llm"` and the non-secret `model` name. Disabling the environment/file configuration restores fully local challenge handling.
