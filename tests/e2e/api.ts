import { expect, type APIRequestContext, type TestInfo } from "@playwright/test";
import type { Command, CommandResult, WorkspaceState } from "../../src/shared/types";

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
