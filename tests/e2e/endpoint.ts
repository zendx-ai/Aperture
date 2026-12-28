// Keep the controller, its launch check and practice fixtures on one isolated service.
const port = process.env.APERTURE_E2E_PORT ?? "4320";
if (!/^[1-9]\d{0,4}$/.test(port) || Number(port) > 65535) {
  throw new Error("APERTURE_E2E_PORT must be a TCP port from 1 to 65535");
}
export const testOrigin = "http://127.0.0.1:" + port;
export const alternateOrigin = "http://localhost:" + port;
