# Control what a page loads

Use **Page loading** when you need text and links without large downloads. Apply rules to a saved profile for recurring work, or start a Quick session for a single task. Normal loading is the default. Two profiles can apply different rules to the same URL.

## Choose a preset

**For a single collection**, open the arrow beside **Quick session** and choose **Save bandwidth**. The main Quick session button still starts with normal loading. Stop a temporary session to discard its data, or choose **Save as profile** to keep it.

![Quick session menu offering Save bandwidth and describing the resources it skips](assets/quick-saving.jpg)

**Minimal SSR** is available beside **Save bandwidth**. Use it for pages whose HTML already contains the text you need. It keeps the document and ordinary data requests, replaces images with placeholders, skips audio and video, filters common analytics requests and adds blocks for scripts, stylesheets and fonts. Scripts can be essential to show or verify content. Compare the result against normal loading first.

In the stopped profile editor, **Minimal SSR** appends three rules after the current list. Existing allow rules win. **Undo Minimal SSR** restores the previous defaults and removes unchanged preset rules during that edit. Changes you made to individual rules remain. Saving the profile makes the rules editable in the usual way. Normal loading and **Save bandwidth** retain their existing behavior.

**For recurring work**, save the rules on a profile. **Save bandwidth**, **Images** and **Skip video and audio** set defaults for all websites in that profile. To block a particular resource for one website, use **Request rules** and fill in the website field. Blocking an image can leave a broken image or change the layout. The placeholder option belongs to the profile-wide image setting.

1. In **Browser**, create a profile or edit a stopped one. Choose **Page loading**.
2. Select **Save bandwidth**. This returns an image placeholder and blocks video and audio requests. The individual controls let you keep images or block them entirely.
3. Optionally add rules, then test an address with **Preview request**. The preview uses a sample resource type and URL. It does not contact the site or save the profile.
4. Save the profile and start it. **Browser → Details** shows the configured settings, response traffic and any block, placeholder and error counts.
5. Compare the records you need against normal loading. A site can rely on a script, font or image event even when the content looks unimportant. Stop the profile and use **Reset page loading** to remove these settings.

![Page loading with Save bandwidth enabled and a promotional script blocked on a single website](assets/page-loading.jpg)

A placeholder keeps the original image element, its alternate text and sizing supplied by the page. It has a small, generic intrinsic size. The original dimensions are unknowable without the image or metadata. The browser keeps the video element, but no playable data is supplied. A blocked resource can trigger a site error handler. Sites using streaming manifests or JavaScript to request media can require a **Fetch and XHR** rule.

## Block a file on one website

**Page files** describes the active page load. **Session resources** covers the whole session, so its request count can be larger. A blocked request can also appear in the failure count. Use the individual file result to see whether a rule applied.

Suppose two sites use the same `https://assets.example.org/optional.js`. You can skip that script on `https://news.example.org` while keeping it on the other site.

**Using a Quick session?** Choose **Save as profile** before stopping to keep the session’s data or reuse its settings. Stopping a temporary browser discards its data.

1. Open the page in the saved profile. Under **Browser → Details**, select **Page files**. You can filter by URL, status or type. Select **Transfer** for the largest network responses or **Body** for the largest decoded files. **Refresh** updates the list without reloading the page. If the page changes, refresh before copying a rule. The search and any file type still available stay selected.
2. Right-click the file and choose **Copy block rule**, or use **Copy rule** in the row. Check the website and the path. If the clipboard is unavailable, copy the displayed JSON manually.
3. Stop the profile. Open **⋯ → Edit profile → Page loading → Paste file rule**. Paste the JSON and choose **Insert rule**. This puts the new rule first. Check the order of any existing exceptions.
4. In **Test a request**, use the file’s type and URL. For **Website loading the file**, try the intended website and then the second website. Confirm both decisions before saving.
5. Start the profile and revisit the page. Verify **Blocked**, **0 B** transferred and the content you need. To undo the change, remove just that rule on the stopped profile.

![The Page files dialog lists each request, type, outcome, transfer and decoded size with an action to copy a website rule](assets/page-files.jpg)

You can also add a rule by hand. Set **Only on this website** to the exact top-level origin, including the scheme and any non-default port. The origin covers that website’s pages and their embedded frames. A different subdomain, port or scheme is a different website. The **File URL or pattern** can name an unrelated asset host. Leave the website blank only when the rule should apply everywhere in this profile. A rule for one path covers **all its query variants**.

### Read the byte counts

Each row describes one observed HTTP or HTTPS request. Repeated requests for the same address can have different outcomes. Hover over a size to see its exact byte count.

| Value | Meaning |
| --- | --- |
| **Transfer** · `transferBytes` | Browser-reported encoded response bytes, including headers when counted. A local placeholder or a file blocked by Aperture uses zero bytes from the origin. |
| **Body** · `bodyBytes` | Decoded payload bytes from observed chunks. Compression can make this larger than the transfer. |
| `declaredBytes` | Optional Content-Length reported by the server. It can differ from both measurements. |
| **—** · `null` | Unknown, pending or incomplete evidence. Keep this distinct from a measured zero. |

The CLI returns `files.items` in descending transfer order, unknowns last. Check `files.pageId` and `files.revision` when comparing snapshots. Each entry has an ID, a query-free or redacted URL, method, resource type, outcome and available sizes. A block from an explicit policy includes its one-based `rule` number. Eligible GET assets also include a `blockRule`. Documents, submissions, hidden addresses and unsupported resources do not offer one. Outcomes include loaded, cached, service worker, redirected, failed, HTTP error, pending, unconfirmed, blocked and placeholder. **Unconfirmed** means Aperture could not verify a loading decision. The byte counts stay unknown. Refresh and check for loading errors before relying on the result.

`files.total` counts retained rows for this document. `matched`, `knownTransferBytes` and `unknownTransfers` cover the matching rows before the result limit. A positive `droppedBefore` warns that some session events are missing. If Aperture loses too many loading decisions at once, affected requests in progress may show **Unconfirmed**. Exclude them from estimates of bandwidth savings. `redaction: "degraded"` disables rule suggestions. Treat paths as potentially sensitive even when queries are omitted.

The snapshot uses bounded in-memory history, up to 500 entries per page subject to byte and session limits. Reloads and new documents start a new view. Cache hits, background workers and in-flight responses can have incomplete sizes. The list cannot determine the original size of a resource that was never downloaded or predict a proxy bill.

### Check server compression

In **Browser → Details → Page files**, expand **Whole page traffic**. The breakdown covers the whole recorded page even when you filter the rows below. The encoding column shows what each observed network response used. Check the documents and data separately. One server can compress a JSON response and send an uncompressed media file.

A proxied page asks Chromium to negotiate gzip, deflate, Brotli and Zstandard with the server. The browser chooses which formats it can advertise for that connection and decodes the result. Engines without this optional capability retain native negotiation. There is no separate probe request, header injection into a tunnel or retry for an uncompressed response. Direct sessions retain existing engine defaults.

- `br`, `gzip`, `deflate` and `zstd` identify the observed encoding. `identity` means the network response had no compression.
- An unrecognized or stacked encoding is `unknown`. A blocked, failed, cached or service-worker response can lack fresh network evidence. These appear in the unknown bucket.
- `byResource` uses Chromium request categories. `byContentKind` separates HTML, JSON, images, media, scripts, stylesheets, fonts, text and other content. `byContentEncoding` and `byHttpStatus` use the same transfer and body totals. An HTTP status alone does not identify a verification page or a retry.
- Transferred bytes can include response headers. Decoded bytes can be unknown. Subtracting one from the other does not establish proxy savings.

### Check whether a page has settled

```sh
aperture cli files SESSION_ID --wait-ms 3000 --limit 20
aperture cli capture-stats SESSION_ID
```

The optional wait takes 1–30000 ms. It checks the whole observed document, even when filtering or limiting the displayed rows. Two unchanged snapshots without pending requests give `wait.settled: true`. On timeout, a final verification can take up to another 200 ms. Inspect `wait.timedOut` or handle `wait_timeout` if verification failed. A new document or controller invalidates the observation. Future page activity is still possible.

- `totals.encoded` reports `knownBytes`, `knownCount`, `pendingCount`, `unknownFinishedCount` and `complete`. `totalEncodedBytes` exposes the same billing contract as `{known, lowerBound, pending, unknown, complete}`. A measured zero counts as known. With missing coverage, treat `known`/`lowerBound` as a lower bound on the browser measurement.
- `totals.decoded` reports `measuredBytes`, `measuredCount` and `unknownCount`. These sizes describe delivered bodies. Compression can make them larger than the encoded transfer.
- `byResource` uses the same totals. Both include matching rows before the display limit. `truncated` means more matched than were returned. A positive `droppedBefore` (watermark) or `droppedEvents` (exact dropped-event count) invalidates the completeness claim.
- `capture-stats` includes retained HTTP requests across tabs, with `byPage` and `byResource` groups. Neither command measures provider billing, tunnel overhead or hypothetical savings from resources that never loaded.

For a mostly server-rendered page, try **Save bandwidth** first and verify the text and links. For aggressive bandwidth reduction after warming cookies and challenges, apply the `minimal-ssr` preset (blocks scripts, stylesheets and fonts; placeholders images; blocks media; keeps documents, XHR and fetch). **Warm-up warning:** always clear anti-bot challenges under normal loading first before enabling `minimal-ssr`, because challenge scripts and verification images are intentionally blocked by this preset.

For slow residential proxies where images, fonts, stylesheets or media stall, opt in to **`direct-static`** (`pageLoading.directStatic`). **IP-correlation warning:** enabled asset hosts/CDNs observe the host IP instead of the proxy IP. Documents, `fetch`/`xhr`, WebSockets, cookies, and authorization headers remain on the assigned proxy. Direct fetches strip `Cookie`, `Authorization`, and `Proxy-Authorization`, send origin-only `Referer`, enforce a public-IP-only SSRF dialer, cap responses at 20 MiB, preserve safe CORS/`Content-Type` headers, and fall back to the proxy on `401`/`403`/`429`/5xx, network errors, timeouts, or oversize bodies. Explicit `allow` rules keep matched URLs (for example CAPTCHA images) on the proxy. `strictProxy: true` rejects `directStatic` with `strict_proxy_conflict`.

Saved profile changes take effect on the next launch (`profile.create` / `profile.update` with `admin` scope). Agents can also opt in per session with `run` scope without mutating the saved profile via `session.start` / `session.quick` (`aperture cli start PROFILE_ID --preset direct-static`, `aperture cli start PROFILE_ID --page-loading '{"directStatic":{"enabled":true}}'`, `aperture cli quick URL --preset direct-static`, or MCP `aperture_start`), and `session.pageLoading` (`aperture cli page-loading SESSION_ID --preset minimal-ssr|direct-static | --clear | -` or MCP `aperture_page_loading`) can update request interception live on a running session without restarting Chromium or losing cookies/route context. For eligible public content, [save response evidence](response-evidence.md) before stopping.

## Public read cache

Use this mode for an anonymous, same-origin resource that you have permission to reuse. A normal `session.fetch` keeps the existing session request behavior. Specify `cache: "public"` on each eligible GET to leave out cookies, authorization headers and the referrer. Requests with custom headers, bodies, credentials, query strings, fragments or redirects are rejected in this mode. The result is inert data. A cache read never loads an archived page into the browser.

With a controlled page open at the matching origin, use the following example with your own public fixture address and current session ID.

```sh
printf '%s\n' '{"url":"https://example.test/catalogue.json","cache":"public"}' | aperture cli fetch SESSION_ID -
aperture cli cache-stats
```

The corresponding MCP inputs are `aperture_fetch` with `{"sessionId":"SESSION_ID","input":{"url":"https://example.test/catalogue.json","cache":"public"}}` and `aperture_cache_stats` with `{}`.

The cache accepts complete UTF-8 HTML, JSON or plain text responses up to 1 MiB. It needs a successful response, positive network evidence and an explicit `Cache-Control: public, max-age=N` policy. It rejects private, no-store, ambiguous, cookie-setting, redirected, service-worker, partial and recognizable interstitial responses. Only `Vary: Accept-Encoding` or no Vary is eligible. An ineligible response may still be returned uncached. Choose public endpoints deliberately. HTTP metadata and content checks cannot establish that an arbitrary response is safe to share.

Entries live in that workspace's service memory. The limits are 128 entries and 8 MiB of retained payload and metadata. Keys separate the authenticated controller, engine, language, timezone, proxy revision, observed route, URL and read limit. Missing route evidence limits proxied reuse to one session. Matching concurrent reads can share a verified response. The browser rechecks document scope, loading rules and control. A missing permission never triggers an authenticated fallback. An ordinary in-page POST invalidates entries and pending cache writes on that origin, across read sizes. This also applies if the reply is interrupted because the server may already have applied the change. Changes made outside these commands can remain invisible until expiry.

Freshness respects Age and Date and is capped at one hour. Expired entries can use an ETag or Last-Modified validator. An eligible 304 reuses the body. An explicit `stale-if-error` window allows up to five minutes of fallback on verified 500, 502, 503 or 504 responses unless revalidation is mandatory. Other failures and missing evidence cannot serve a stale result.

Open **Settings → Public read cache → Refresh cache statistics**. Fresh hit rate is `hits / requests`. Counters distinguish `miss`, `hit`, `coalesced`, `revalidated`, `stale-if-error`, `bypass` and errors. Estimated savings on fresh, coalesced and revalidated reads use the previous encoded body length when known. Stale fallback gets no savings credit. It reports the failed attempt’s HTTP status and encoded length when available. The totals exclude provider overhead and do not measure an invoice. Restarting the workspace service discards entries and counters.

## Policy fields

| Field | Accepted values |
| --- | --- |
| `images` | `load` (default), `placeholder` or `block` |
| `blockAnalytics` | Boolean, off on ordinary profiles. Minimal SSR enables it. Applies to eligible GETs on `google-analytics.com`, `googletagmanager.com`, `analytics.google.com`, `stats.g.doubleclick.net`, `stats.wp.com` and their subdomains. Explicit rules take precedence. |
| `blockMedia` | Boolean. Affects browser-classified video and audio requests. |
| `directStatic` | Opt-in `{enabled, resources?, hosts?}`, off by default. `resources` allows up to 5 of `image`, `media`, `font`, `stylesheet`, `script` (defaults to the first four when omitted; `document`, `fetch`, `xhr`, `websocket`, `other` and `any` are rejected). `hosts` allows up to 32 exact hostnames or `*.domain` suffixes without scheme, port, path or credentials. Works on proxied sessions only; rejected when `strictProxy: true` (`strict_proxy_conflict`). Verify with `session.metrics.directStaticRequests`, `directStaticBytes`, `directStaticErrors` and `session.files` (`outcome: "direct"`, `directBytes`, `totals.directStaticCount`, `totals.directStaticBytes`). |
| `rules` | Up to 24 ordered objects with `action`, `resource`, `pattern` and optional `site` (one exact HTTP or HTTPS origin). |
| `hide` | Up to 16 simple CSS selectors, each up to 140 bytes. |
| `overrideOrigin` | One exact test origin such as `https://preview.example.org` or `http://127.0.0.1:8100`. Omit it for ordinary collection. |

Rules apply to HTTP and HTTPS GET requests made by managed pages and frames. The first matching rule wins, ahead of the image and media defaults. An **Allow** exception can therefore preserve an important image. Moving a rule changes its priority. Choose **Block** for a known optional asset. Main documents, form submissions and other non-GET requests are outside the blocking rules.

To skip a promotion, identify its optional resource on a page you are authorized to collect. Select **Block** and **Scripts**, enter a pattern such as `https://assets.example.org/promos/*`, then try the full script URL under **Test a request**. Keep a specific exception above a wider block. Use the arrow buttons to reorder a rule. Keyboard focus follows the rule.

Choose `image`, `media`, `script`, `stylesheet`, `font`, `fetch`, `other` or `any`. Other covers the browser’s Other category. Any file type matches the supported categories only. For a preview, supply the actual resource type and include `site` whenever the policy has a website-specific rule. Fetch and XHR share one category because Chromium may classify both as XHR at the point of interception. The API also accepts `xhr` for that category.

| Pattern | Matches |
| --- | --- |
| `https://assets.example.org/brand/*` | Any path below that exact HTTPS host and prefix |
| `https://*.example.org/promos/*` | Subdomains, excluding the bare domain |
| `https://*/widgets/banners.js` | That path on any HTTPS host |
| `*` | All addresses of the chosen resource type |

Use an absolute URL with a path, or a single `*`. A path wildcard matches zero or more characters, including slashes. Paths are case-sensitive. Default ports are normalized. The matcher ignores query strings and fragments. Patterns are limited to 320 bytes and eight path wildcards. Do not put credentials, signed URLs or private names into shared settings.

**Hide elements** applies a stylesheet to the page. Enter one class, ID or data attribute per line, optionally prefixed by a tag. Examples include `.promotion`, `#newsletter` and `aside[data-sponsored]`. This does not prevent downloads or remove the underlying DOM. The page can replace its styles, and shadow roots have their own style boundaries. Check the actual collection output.

These settings are a collection aid. Background workers, service-worker cache hits, embedded data and browser-internal traffic do not all pass through a page request. They are unsuitable as a network firewall. Authority, proxy settings, browser protections, origin checks and site permissions still apply. The trusted Aperture interface never uses a profile’s rules.

**Check the result.** Details shows the traffic observed in this session and counts for placeholders, blocked requests and loading errors. When all inspection slots are busy, the original response passes through and the edit and preview for that resource are cleared. Reload under lighter load and review the source again. A [Run comparison](tasks.md#interpret-results) requires matching page loading settings.

## Operate from the CLI

Keep the same authorized Aperture service, credential and client name. For a disposable session with `run` permission, run the following command with an approved site.

```sh
aperture cli quick https://example.org --save-bandwidth --allowed-origin https://example.org
```

For reusable settings, prepare a policy such as this one in `loading.json`.

```json
{
  "images": "placeholder",
  "blockMedia": true,
  "rules": [
    {"action": "allow", "resource": "image", "pattern": "https://assets.example.org/brand/*"},
    {"action": "block", "resource": "script", "pattern": "https://assets.example.org/promos/*"}
  ],
  "hide": [".promotion"]
}
```

Preview a request with `read` permission. With `admin` permission, set or reset the entire policy on a stopped profile. The example uses jq to combine the sample with the policy.

```sh
jq '{pageLoading: ., resource: "image", url: "https://assets.example.org/brand/logo"}' loading.json |
  aperture cli loading preview -
aperture cli loading set PROFILE_ID - < loading.json
aperture cli start PROFILE_ID --allowed-origin https://example.org
aperture cli rows SESSION_ID article --limit 25
aperture cli stop SESSION_ID
aperture cli loading reset PROFILE_ID
```

Use `pageLoading` in `profile.create.input` or `profile.update.input` and at the top level of `session.quick`. A partial profile update without the field preserves the policy. A null value clears it. For a delayed profile update, use [expectedProfile](reference/commands.md#guard-a-delayed-action-or-collection) with the reviewed profile and connection revision. A queued Run will reject an incompatible policy change. The public [command reference](reference/commands.md) covers scope and errors.

## Block one file with the CLI

Use `read` access to inspect a live page. The page defaults to the active tab. Use `--page PAGE_ID` to select a specific tab. The default limit is 100 and the maximum is 500. The example below assumes an optional script on a site you control. Substitute the actual IDs, website and file address. Keep the output in a private directory.

```sh
umask 077
work=$(mktemp -d)
aperture cli files SESSION_ID --page PAGE_ID --find optional.js --limit 500 > "$work/files.json"
jq '.files | {pageId, site, url, total, matched, knownTransferBytes, unknownTransfers, droppedBefore, items}' "$work/files.json"
```

After reviewing the list, select one exact rule. Stop if the site, file or resource does not match or the command reports ambiguity.

```sh
jq -e '[.files.items[].blockRule | select(.site == "https://news.example.org" and
  .pattern == "https://assets.example.org/optional.js" and .resource == "script")]
  | if length == 1 then .[0] else error("Choose one exact file") end' \
  "$work/files.json" > "$work/rule.json"
jq '{pageLoading:{rules:[.]},site,resource,url:.pattern}' "$work/rule.json" |
  aperture cli loading preview -
```

Confirm that the preview returns `block` and that a sample from the other website returns the expected decision. This previews the single rule in isolation. Stop the intended profile’s session with its controlling client, then add the rule with `admin` access.

```sh
aperture cli stop SESSION_ID
aperture cli loading block PROFILE_ID - < "$work/rule.json"
```

The command preserves other profile settings, inserts the exact rule first and guards against concurrent changes. It rejects wildcards and missing website constraints. If the profile changed, review it again. Start a new session to verify the resulting page, file outcome and collection. For a wider pattern or an exception, review the full profile policy before using `loading set`.

## Preview and enable

Use **Page overrides** for testing HTML and JavaScript that you own or have permission to test. The source comes from an explicitly participating test site. These edits change a response in this session. They never write back to the source server. The original response must arrive for verification, so this feature does not save its download.

1. Set **Test site for page overrides** in the stopped profile’s **Page loading** section. Use HTTPS, or HTTP on `127.0.0.1`, `localhost` or `[::1]`. Do not include a path. Save and start the profile.
2. Visit the test page. In **Browser → Details → Page overrides**, choose **Refresh**, select the resource and optionally **View original**.
3. Use **Find and replace** for every exact, case-sensitive match, or **Map local file** to choose a complete UTF-8 replacement. A mapped file is a snapshot. Changing the file on disk requires selecting and previewing it again.
4. Choose **Preview changes**. Read the target address and both versions as text. Check the match count. Only enable trusted changes. A preview alone has no effect on a page.
5. Choose **Enable override**, then reload the test page. Refresh the list to check the number of applied responses. Choose **Disable override** and reload to restore the original.

![Page overrides showing the original and replacement script text side by side before approval](assets/page-overrides.jpg)

The resource menu marks enabled and changed sources. **View active version** shows what Aperture will serve when the original still matches. Each new edit starts with the original. **Replace override** supersedes the previous edit. **Disable all** clears all edits and the pending preview in this session. Reload to see the result.

![Map local file showing the selected edition.js file and both versions before activation](assets/page-file.jpg)

Use **Choose file** again after saving a file to disk. Cancelling the file picker keeps your draft. Review both full texts. Find and replace highlights individual occurrences up to 512 matches. File previews highlight changed lines for aligned files of 2–512 lines. For other files, the highlighted range extends from the first difference to the last and may include unchanged text between edits.

A session holds up to 16 eligible resources and one current preview. A new preview supersedes the previous one. A preview ID expires after ten minutes and can be consumed once. A changed original, withdrawn site opt-in, controller change or stopped session prevents reuse of the earlier edit. No new controller inherits an unreviewed mapping. Reload the test page after changing controllers. Changes to future responses cannot undo code already executed by a loaded page.

### Make a test site eligible

Only publish public test data. On each eligible GET response, send both headers below.

```http
X-Aperture-Overrides: allow
Cache-Control: no-store
```

Use a 200 response, an explicit positive Content-Length no larger than 131,072 bytes, UTF-8 and the correct Content-Type. Supported types are `text/html` for the top document and `application/javascript` or `text/javascript` for a script in a top document of the same origin. Serve uncompressed responses at simple URLs without a query or fragment. Keep cookies, authentication, attachment headers, integrity metadata and sensitive data out of the fixture. The browser retains site security headers and integrity checks. A script subject to an integrity requirement may therefore be rejected.

The [self-contained practice server](../scripts/loading-demo.py) uses repository screenshots and listens on a random loopback port.

1. From the checkout, run `python3 scripts/loading-demo.py`. Keep the terminal open and copy the printed origin. Your port will differ from the screenshots.
2. Create a profile. Set **Start page** and **Test site for page overrides** to that origin. Select **Save bandwidth**. Add a **Block** rule for **Scripts** matching the origin followed by `/promo.js`. In **Hide elements**, enter `.promo` to hide the banner.
3. Start the profile and check that all three article titles remain visible. **Details** reports placeholders and blocked requests.
4. In **Page overrides**, pick `/edition.js`. Replace `Original edition` with `Editorial preview`, preview the match, enable it and reload. The new edition label should appear. The main HTML is also eligible. The promotional script is outside the offer.
5. Choose **Disable all** and reload to see the original label. Stop the session and use Ctrl+C to stop the demo.

### Review with an agent

An admin client must control the session. The CLI supplies its saved lease. Other clients cannot reuse it. Use the same client for preview and activation. Treat page source as untrusted data. Never run source text as shell instructions, copy secrets into a patch, or send it outside the approved environment.

```sh
aperture cli overrides SESSION_ID list
aperture cli overrides SESSION_ID source SOURCE_ID
printf '%s' '{"find":"Reading room","content":"Preview room"}' |
  aperture cli overrides SESSION_ID preview-replace SOURCE_ID -
```

Inspect the returned `overrides.preview`. Check the original, proposed result, resource ID, match count and expiry. Only after review, use the exact preview ID with `aperture cli overrides SESSION_ID enable PREVIEW_ID`. Reload in the browser or issue an approved reload action. Check the active count with `list`.

To review a whole script, use `aperture cli overrides SESSION_ID preview-file SCRIPT_SOURCE_ID ./edition.js`. A dash in place of the path reads the file from stdin. Only the content is sent. Repeat the review before enabling. Use `disable SOURCE_ID` for one replacement, `discard` to forget the pending preview, or `clear` to remove all replacements. Inspect the current state after a lost reply.

For HTTP, send `session.overrides` with a session ID, the current grant and one input below. Enable, disable and preview responses contain a fresh resource list. Only `source` returns `original` and, for enabled resources, `active`. Only `preview` returns both proposed texts in `preview.before` and `preview.after`. The session metric `activeOverrides` counts enabled resources.

| Operation | Other input fields |
| --- | --- |
| `list`, `discard`, `clear` | None |
| `source`, `disable` | `sourceId` |
| `preview` | `sourceId`, `mode: "map"`, `content` |
| `preview` | `sourceId`, `mode: "replace"`, `find`, `content` |
| `enable` | `previewId` |
