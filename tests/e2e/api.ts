import {
  expect,
  type APIRequestContext,
  type Locator,
  type Page,
  type TestInfo,
} from "@playwright/test";
import type { Command, CommandResult, WorkspaceState } from "../../src/shared/types";

// A pending launch can still show the stopped profile or a loading panel.
// Wait for the service to establish the requested state before checking it.
export async function clickSessionControl(
  page: Page,
  control: Locator,
  type: "session.quick" | "session.start" | "session.stop",
) {
  const [response] = await Promise.all([
    page.waitForResponse(
      (reply) =>
        reply.url().endsWith("/api/command") && reply.request().postDataJSON()?.type === type,
    ),
    control.click(),
  ]);
  expect(response.status(), type).toBe(200);
  const { data } = (await response.json()) as CommandResult;
  expect(data.session?.status, type).toBe(type === "session.stop" ? "stopped" : "running");
}

export function api(request: APIRequestContext, endpoint = () => "", testInfo?: TestInfo) {
  const commandResponse = (
    value: Command,
    options: Omit<NonNullable<Parameters<APIRequestContext["post"]>[1]>, "data"> = {},
  ) => request.post(`${endpoint()}/api/command`, { ...options, data: value });
  return {
    commandResponse,
    async command(value: Command) {
      const response = await commandResponse(value);
      if (!response.ok() && testInfo && "sessionId" in value && value.sessionId) {
        try {
          const observation = await commandResponse(
            { type: "session.observe", sessionId: value.sessionId },
            { timeout: 5000 },
          );
          await testInfo.attach("target-observation", {
            body: await observation.body(),
            contentType: "application/json",
          });
          const preview = await request.get(
            `${endpoint()}/api/sessions/${value.sessionId}/preview.jpg`,
            {
              timeout: 5000,
            },
          );
          if (preview.ok()) {
            await testInfo.attach("target-page", {
              body: await preview.body(),
              contentType: "image/png",
            });
          }
        } catch {
          // Preserve the original command failure if diagnostic capture also fails.
        }
      }
      expect(response.ok(), await response.text()).toBeTruthy();
      return ((await response.json()) as CommandResult).data;
    },
    async state() {
      const response = await request.get(`${endpoint()}/api/state`);
      expect(response.ok(), await response.text()).toBeTruthy();
      return (await response.json()) as WorkspaceState;
    },
  };
}
