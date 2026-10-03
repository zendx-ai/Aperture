# Browser execution

The public entry is `createBrowserRuntime` from `browser-runtime.ts`. The workspace
coordinator owns authorization, leases, command deduplication and operation receipts;
this module owns the real browser, references, resources and cleanup.

Native mode prefers the downloaded Patchright Chromium, then available installed
Chrome/Chromium executables. Each profile receives its own persistent directory.
The fingerprint mode uses `aperture/fingerprint:150.0.7871.186`, a pinned Linux x64
binary in a local Docker worker. Run `npm run setup:fingerprint` to build it.
The worker maps CDP to a randomly assigned **127.0.0.1-only** host port, matches the
host UID/GID for private profile mounts, drops container capabilities and uses a
read-only root filesystem. It uses a virtual display even when the caller requests
headless operation. See `docker/ENGINE-NOTICE.md` for its material sandbox and
fingerprint limitations. Canvas spoofing is deliberately disabled; software graphics
and locale/timezone settings are consistent with the measured experimental preset.

For the worker, browser destinations and proxy endpoints named localhost/127.0.0.1
are normalized to host.docker.internal so the local practice server can be used.
The resulting address is returned in observations. Docker Desktop supplies this route;
Linux Docker hosts must make the target service reachable at their host gateway.
External destinations are unchanged.

HTTP/HTTPS proxies may use separate username/password fields. Worker authentication
is supplied through CDP only for a proxy authentication challenge, not an origin's
HTTP authentication challenge. Credentials are not placed in container environment
variables or command arguments. SOCKS5 without authentication is supported; authenticated
SOCKS5 fails explicitly. Explicit proxies disable Chromium's implicit loopback bypass.
Unavailable proxies do not fall back to a direct browser connection.

References identify one page/document and are invalidated on navigation or closure.
Up to 600 references are retained within a document so a new observation does not
immediately invalidate a prepared action. Immediate input is direct. Natural input uses
variable-speed curved movement, US-QWERTY-aware key holds/gaps and browser keyboard events,
with grapheme-preserving insertion for Unicode. It retains cancellation, owned-input
cleanup and target/focus checks; it does not emulate a native IME or establish a human
identity. Selector-based actions resolve an element handle before acting. Fill on a
select chooses an option by value. See [the behavior and limits](../../docs/NATURAL_INPUT.md).

Observations and extraction use rendered, nonhidden DOM content, including content
below the viewport that is already present in the document. They do not claim every
record in an infinite list, hidden frame, shadow tree, or remote dataset is captured.
Observations omit password/autofill-secret control values. Screenshots and recordings
can still contain any visible sensitive content and are requested explicitly.

Uploads accept only an owned upload UUID, resolve symlinks within the upload directory,
read the matching name/MIME metadata, and pass bounded file bytes to the browser.
The limit is 20 MiB. Arbitrary host paths are not accepted.

Screenshots are PNG. Optional WebM recording uses local ffmpeg with periodic JPEG
capture at a target of five frames/second. Busy captures and encoder backpressure drop
frames; the recording is bounded to ten minutes and an approximately 100 MiB encoder
file limit. It follows the selected page, contains no audio, and is evidence of this run.
Recorder failure does not close the browser. Stopping a session returns any pending
completed recording artifacts.

Network bytes are measured CDP encoded response bytes. Native memory is a browser-process
RSS sum, which can count shared pages more than once; Docker memory includes the container's
browser/display helpers. Unsupported samples are null. Neither metric is whole-app memory.

Startup cleanup only targets an exact session's labelled Docker container. Native cleanup
on macOS/Linux uses a private PID sidecar and verifies both process start time and the exact
profile argument before signalling. Normal shutdown uses browser close first. Raw CDP
connections and manually started external processes remain outside coordinator ownership.

Run native tests with `npx vitest run tests/runtime.test.ts`. After building the image,
run `APERTURE_TEST_FINGERPRINT=1 npx vitest run tests/runtime-fingerprint.test.ts` for the
real worker's persistence, seed, locale, proxy and scoped-cleanup checks. Fixtures are local;
passing them is not a detector test or a validated external-platform integration.
