# Connect a profile to a fixed exit IP

Aperture can save a provider connection and require a specific exit IP before a browser starts. Use this for a profile that needs a stable address, such as access to an internal portal with an IP allowlist.

**The provider assigns the IP. Aperture checks it.** The gateway is the host and port that receive the connection. The exit IP is the address seen by the destination. They can differ. A pool, country, sticky session or single successful check cannot establish a permanent assignment.

## Provider compatibility

Reviewed against the official documentation on 27 December 2026. The table covers how to bring an existing assignment into Aperture. We tested the client paths using local fixtures. We did not connect to paid accounts or verify individual plans.

| Provider | What the provider offers | What to use in Aperture |
| --- | --- | --- |
| Webshare | The [list API](https://apidocs.webshare.io/proxy-list/list) returns paginated inventory in direct or backbone mode. [Direct connections](https://help.webshare.io/en/articles/8375305-understanding-proxy-connection-types-direct-rotating-and-backbone) use the assigned address. | For a valid direct entry, map the address and port to the saved endpoint. Keep credentials private. Verify the assigned exit separately. A backbone hostname alone is insufficient. |
| Oxylabs | The [dedicated datacenter list](https://developers.oxylabs.io/products/proxies/dedicated-datacenter-proxies/self-service/proxy-list) separates the gateway, port and assigned IP. [Enterprise lists](https://developers.oxylabs.io/products/proxies/dedicated-datacenter-proxies/enterprise/proxy-lists) also support retrieval by API. | Save the entry point and the port for the selected assignment. Set the expected IP from the assigned IP column. Keep the port with its assignment when reviewing a changed list. |
| Bright Data | [Native proxy access](https://docs.brightdata.com/api-reference/authentication) and the account API use different credentials. [ISP configuration](https://docs.brightdata.com/products/isp/configure-your-proxy) describes allocated addresses and failover. | Use an allocated endpoint configured for the required exit. Confirm the plan’s failover behavior. A zone with several addresses does not establish one fixed exit. |
| Decodo | The [dedicated ISP guide](https://help.decodo.com/docs/dedicated-isp-proxy-quick-start) describes a gateway that can select different IPs. The [public API](https://help.decodo.com/api-reference/public-api-key-authentication) excludes ISP and datacenter product groups. | Obtain the specific fixed assignment from the provider. A general pool gateway is unsuitable for an exact requirement. Do not assume API inventory is available for these products. |
| IPRoyal | The [ISP order dashboard](https://docs.iproyal.com/proxies/isp/dashboard/order-configuration) offers a formatted proxy list and access settings. The [orders API](https://docs.iproyal.com/proxies/isp/api/orders) has its own access token. | Import the issued connection separately from the order token. Verify the address associated with the active order before binding. |
| Proxy-Seller | The [inventory export API](https://docs.proxy-seller.com/api-v2/actions-with-proxies-2/export-ips-in-txt-csv-custom) supports text, CSV and custom formats. | Use a supported proxy line or map the fields to a saved connection. Keep download URLs private. A provider CSV is different from Aperture’s profile CSV. |

Aperture supports HTTP, HTTPS and SOCKS5 upstreams. Pick the protocol specified for the connection to the provider. An HTTPS website alone does not imply an HTTPS upstream. Provider account management, access lists, renewals, billing and inventory synchronization stay with the provider. Aperture does not need a vendor management token. It has no built-in vendor account connector.

## Bind an existing profile

1. Obtain the assigned exit address and its connection from your approved inventory. In **Proxies**, add the connection or paste the supported lines. Use **Check proxy** and compare the reported address with the assignment.
2. In **Browser**, edit the stopped profile. Open **Proxy connection**, enable the proxy and select the saved connection. If you have more than 500 connections, choose **Load all saved proxies** to reach older entries. Turn on **Require a fixed exit IP** and enter one IPv4 or IPv6 address under **Expected exit IP**.
3. Save. The **Proxies** page shows the expected address beside that profile. Profiles sharing the same connection can have different requirements. The requirement does not reserve an address exclusively.
4. Start the profile. A fresh check must succeed and match before browser launch. If a check fails, the editor shows the error. The profile details show the required address, and Proxies shows the most recent observation. If you also require a country, enable strict country verification and have a person accept the observed country on the current proxy revision. Both conditions use the same request.

When the provider changes an address, stop and review the replacement. To remove only the address check, turn off **Require a fixed exit IP**. Removing the proxy while the requirement is set is rejected. Reopening stops the old session before checking the replacement, so a failed reopen leaves the browser stopped.

## Read a profile’s launch history

**Browser → Details → Website accounts** can show the required exit IP and **Last verified at launch**. The latter comes from a retained, successful launch with a proxy check for this specific profile and the current revision of its saved connection. Renaming the connection keeps that history. Changing the endpoint or credentials hides checks from the older revision. It is absent for an unchecked route or when matching history is unavailable. Opening this panel makes no outside request. A separate **Check proxy** action checks the shared connection and cannot rewrite a profile’s launch history.

![The account panel distinguishes the required exit IP from a dated launch check using synthetic data.](assets/account-connection.jpg)

Every account label on the profile shares its connection settings. A fixed requirement still needs a fresh match on launch. The optional strict country check can reject the wrong country. It cannot choose a new address in the same city or allocate one from a provider. A new pool assignment requires a deliberate connection change. The panel never converts an observed address into a fixed requirement.

## Operate with an agent

For the desktop equivalent, open **Windows** and use a [reviewed voice or text assignment](voice-workflows.md#assign-a-saved-connection). The review shows the saved connection and required address before the profile changes.

Give routine agents `run` access and reserve `admin` for trusted provisioning. Use `proxy.update` with `input.expectedRevision` set to the saved proxy revision when changing a connection or credentials. An administrator can deliberately replace or remove an IP requirement on a stopped profile. The server refuses that change for `read` and `run` credentials. Strict country approval and disabling strict mode still require a person.

Use an approved saved connection whenever possible. The [agent skill](../.agents/skills/aperture-browser/references/full-feature-recipes.md) includes working commands. The [command reference](reference/commands.md#profileinput) defines the exact fields.

| Intent | MCP | HTTP or CLI command | Scope |
| --- | --- | --- | --- |
| List saved connections | `aperture_proxy` with `operation=list` | `proxy.list` | read |
| Get a new observation | `aperture_proxy` with `operation=check` | `proxy.check` | run |
| Assign a proxy and require an address | `aperture_proxy` with `operation=bind` | `profile.update` | admin |
| Create a profile with both fields | `aperture_create_profile` | `profile.create` | admin |
| Start a saved profile | `aperture_start` | `session.start` | run |
| Remove only the address check | `aperture_proxy` with `operation=unpin` | `profile.update` with `expectedProxyIp` set to `null` | admin |

On a new connection, supply a private JSON command through `aperture cli command -` or an authenticated loopback HTTP client. Include a unique top-level `requestId` for `proxy.create` and `proxy.paste`. Keep the same ID only for an identical retry. A trusted provisioning process can read an authorized export and supply the structured `proxy.create` input fields `name`, `host`, `port`, `scheme`, and any required `username` and `password`. Never place a credential-bearing command in shell arguments, model messages, tool transcripts or logs. Endpoint names, tags, addresses, route observations and profile settings are visible to authorized workspace readers. Keep secrets out of those fields.

For a list, `proxy.paste` takes 1–1,000 lines in one request within the command size limit. Inspect each item in `pasteOutcomes`. The default duplicate check uses the canonical endpoint and username. A duplicate can have an old password. Use an explicit authorized update for credential changes. Page through `proxy.list` with `nextCursor` until empty. Identify a saved proxy by ID. Never infer which address a provider assigned from list order.

When another client can edit the profile, use `proxyGuard` to include the original assignment and expected IP, the selected connection and its revision, and optionally its reviewed check. The editor does this automatically. If the connection changes while entering credentials, review the updated destination and enter credentials again. A changed assignment returns `proxy_changed`. Stop and reread the profile instead of retrying the same edit.

A successful command envelope alone does not establish a working route. Require a current `proxy.lastCheck` with no error, a matching revision and the expected `exitIp`. Check `session.route` after launch. Stop on a mismatch. Never automatically change the expected value to make a failure pass.

## What the check covers

The trusted controller makes one request through the assigned upstream to the configured echo service. It validates the returned address, rechecks the configuration and records a timestamped route. It never uses a saved success to authorize the next launch. Profiles without an exit requirement keep their existing launch policy. Cookie and archive maintenance use the separate maintenance path.

An upstream can route different destinations differently or change IP during a session. A later manual check measures another request. It does not stop an existing browser. For a service that must only accept one source address, enforce its allowlist at the destination or network boundary as well.

See [proxy errors](TROUBLESHOOTING.md) and [the relay design](adr/0006-native-proxy-credential-relay.md).


### Review a delayed assignment

For a saved profile, `aperture_proxy` accepts `expectedProfile` with `bind` and `unpin`. The `aperture_start` and `aperture_run` start operations accept the same object. Use the reviewed `id`, `updatedAt` and both current `proxyId` and `proxyRevision` if assigned. Keep the proposed replacement ID and revision in `proxyGuard`. A changed connection must be checked again. Use [Windows](voice-workflows.md#assign-a-saved-connection) for human-reviewed voice or typed assignment.
