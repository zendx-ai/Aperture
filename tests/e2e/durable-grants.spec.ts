import { test, expect } from "@playwright/test";
import { api } from "./api";
import type { CommandResult } from "../../src/shared/types";

type GrantResult = CommandResult & {
  data: CommandResult["data"] & {
    lease?: { sessionId: string; owner: string; generation: number; token: string };
  };
};

test("Return to agent delivers the banner note through recover and replay", async ({
  page,
  request,
  playwright,
  baseURL,
}) => {
  const human = api(request);
  const agent = await playwright.request.newContext({
    baseURL,
    storageState: { cookies: [], origins: [] },
  });
  const tokenResponse = await request.post("/api/connection/tokens", {
    data: { name: "Durable grants test", scope: "run" },
  });
  expect(tokenResponse.ok()).toBeTruthy();
  const token = await tokenResponse.json();
  const headers = { Authorization: `Bearer ${token.token}`, "X-Aperture-Client": "durable-test" };
  const profile = (
    await human.command({ type: "profile.create", input: { name: `Durable grants ${Date.now()}` } })
  ).profile;
  if (!profile) throw new Error("Profile creation failed");
  let sessionId = "";
  try {
    const started = await agent.post("/api/command", {
      headers,
      data: { type: "session.start", profileId: profile.id, display: "headless" },
    });
    expect(started.ok()).toBeTruthy();
    const initial: GrantResult = await started.json();
    expect(initial.data.session).toBeDefined();
    if (!initial.data.session || !initial.data.lease)
      throw new Error("Start did not return a grant");
    sessionId = initial.data.session.id;
    const attention = await agent.post("/api/command", {
      headers,
      data: {
        type: "session.attention",
        sessionId,
        reason: "Complete the human step",
        lease: initial.data.lease,
      },
    });
    expect(attention.ok()).toBeTruthy();
    await page.goto("/");
    await page.locator(".profile-select").filter({ hasText: profile.name }).click();
    await page.getByRole("button", { name: "Return to agent", exact: true }).waitFor();
    await page.getByLabel("Agent recovery note").fill("Signed in to the practice account");
    await page.getByRole("button", { name: "Return to agent", exact: true }).click();
    await expect(page.getByRole("button", { name: "Return to agent", exact: true })).toHaveCount(0);
    const recover = { type: "session.recover", sessionId, requestId: "banner-recover" };
    const reply = await agent.post("/api/command", { headers, data: recover });
    expect(reply.ok()).toBeTruthy();
    const result: GrantResult = await reply.json();
    expect(result.data.resumeNotes?.[0]?.note).toBe("Signed in to the practice account");
    const replay = await agent.post("/api/command", { headers, data: recover });
    expect(replay.ok()).toBeTruthy();
    const repeated: GrantResult = await replay.json();
    expect(repeated.data.lease).toEqual(result.data.lease);
    expect(repeated.data.resumeNotes).toEqual(result.data.resumeNotes);
  } finally {
    if (sessionId) await human.command({ type: "session.stop", sessionId });
    await human.command({ type: "profile.delete", profileId: profile.id });
    await request.post(`/api/connection/tokens/${token.metadata.id}/revoke`);
    await agent.dispose();
  }
});
