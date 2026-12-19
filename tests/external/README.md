# External-control qualification

The release audit runs this suite against the exact candidate. The two attachment tests open explicit **headless** Sessions through an isolated Aperture service. Those clients attach without calling their browser launchers. The third test launches a separate Playwright browser for the trusted application UI.

Pins: Playwright 1.63.0 from `package-lock.json`, Puppeteer Core 25.13.0. Installed with `npm install --save-dev --save-exact puppeteer-core@25.13.0 --ignore-scripts`.

For standalone package verification, set `APERTURE_RELEASE_APP` to the absolute path of the executable inside the app bundle. The [setup fixture](packaged.setup.ts) starts it on loopback with a fresh private workspace and passes temporary credentials only to the tests. It requires clean shutdown before removing the workspace. Run under the logged-in macOS account, leaving `HOME` unchanged. Never supply an ordinary browsing workspace.

To exercise a separately started test service, leave `APERTURE_RELEASE_APP` unset and provide these variables from that isolated service.

- `APERTURE_EXTERNAL_TEST_URL`: an isolated service's loopback URL.
- `APERTURE_TOKEN_FILE`: that service's admin token file.
- `APERTURE_EXTERNAL_UI_SECRET`: that service's bootstrap secret.

Install the locked dependencies with `npm ci`. Install the separate UI browser once with `npx playwright install chromium`. The Aperture service also needs regular Google Chrome for its profile sessions.

Run the suite:

```sh
npx playwright test --config tests/external/playwright.config.ts
```

Each client separately connects to `/lab`, verifies a new page's locale/timezone, authenticates through a controlled local proxy, opens a popup and cross-origin iframe, handles its own prompt, verifies download-policy and identity-override refusals, disconnects, and confirms credential rotation/revocation and human takeover close the connection. Each test creates its own external credential; it never rotates the administrator credential. Cleanup stops the session, deletes its profile, revokes its token and closes the local proxy.

A third test drives the Browser desk in Playwright's default headless UI browser. It checks the connected external panel, the preserved attention reason and the takeover toast that requires inspection. It creates a separate explicitly headless Aperture session and cleans it up. This UI test passed in the retained parent run described below.

Playwright uses `connectOverCDP(httpUrl, {noDefaults: true, timeout: 15000})`. Puppeteer uses `connect({browserURL: httpUrl, defaultViewport: null, protocolTimeout: 15000})`. Extra browser contexts are refused. Each client adds and clicks a synthetic Blob download link on `/lab`, waits for a completed `session.downloads` artifact, fetches its exact contents and asserts that its own download-event count stays zero. The Blob fixture needs no additional lab endpoint. Client download policy changes remain refused. The retained parent run failed both attachment cases before completing their download checks, so download behavior remains unqualified.

Compile without running browsers:

```sh
npx tsc --ignoreConfig --noEmit --moduleResolution bundler --module esnext --target ES2023 --esModuleInterop --skipLibCheck tests/external/*.ts
```

## Retained qualification result

The October [validation record](../../docs/VALIDATION.md#retained-expansion-qualification) records **two failed attachment cases and one passed Browser desk case**, with exit status 1. Playwright failed when it requested a page CDP session outside the permitted browser context. Puppeteer failed when it requested a browser target. The log does not pin a full source snapshot, so the UI pass does not qualify the current tree.

The local October 11 browser repair record explicitly excludes an external-suite rerun. A passing rerun of both clients is still required. Service-worker identity, other engines/display modes and proxy interception remain unqualified until their relevant gates run. See [the API contract](../../docs/API.md#external-control).
