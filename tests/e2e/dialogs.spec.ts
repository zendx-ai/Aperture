import { expect, test } from "@playwright/test";
import { createServer } from "node:http";
import { api } from "./api";

test("the Browser desk prefills a human headless prompt and accepts an explicit empty answer", async ({
  page,
}) => {
  const fixture = createServer((_request, response) => {
    response.setHeader("Content-Type", "text/html");
    response.end(`<!doctype html><title>Dialog practice</title>
      <script>const answer=prompt('Review this response','Suggested answer');
      document.addEventListener('DOMContentLoaded',()=>document.querySelector('#answer').textContent='Answered '+answer)</script>
      <p id="answer"></p>`);
  });
  await new Promise<void>((resolve) => fixture.listen(0, "127.0.0.1", resolve));
  const address = fixture.address();
  if (!address || typeof address === "string") throw new Error("Dialog fixture did not start");
  const workspace = api(page.request);
  let profileId = "";
  let sessionId = "";
  try {
    await page.goto("/");
    const created = await workspace.command({
      type: "profile.create",
      input: { name: `Dialog review ${Date.now()}`, startUrl: `http://127.0.0.1:${address.port}` },
    });
    if (!created.profile) throw new Error("Profile creation failed");
    profileId = created.profile.id;
    const started = await workspace.command({
      type: "session.start",
      profileId,
      display: "headless",
      dialogs: "attention",
    });
    if (!started.session) throw new Error("Startup did not return its session");
    sessionId = started.session.id;
    expect(started.session.control).toBe("human");
    await page.locator(".profile-select").filter({ hasText: created.profile.name }).click();
    const panel = page.getByRole("region", { name: "Browser dialog" });
    await expect(panel).toBeVisible();
    await expect(panel.getByText("Review this response", { exact: true })).toBeVisible();
    await expect(panel.getByLabel("Prompt response")).toHaveValue("Suggested answer");
    await panel.getByLabel("Prompt response").fill("");
    await panel.getByRole("button", { name: "Accept", exact: true }).click();
    await expect(panel).toHaveCount(0);
    const state = await workspace.state();
    const answered = state.sessions.find((session) => session.id === sessionId);
    expect(answered?.control).toBe("human");
    expect(answered?.dialog).toBeUndefined();
    const observation = await workspace.command({ type: "session.observe", sessionId });
    expect(observation.observation?.text).toContain("Answered");
    expect(observation.observation?.text).not.toContain("Suggested answer");
    expect(observation.observation?.text).not.toContain("null");
  } finally {
    if (sessionId) await workspace.command({ type: "session.stop", sessionId });
    if (profileId) await workspace.command({ type: "profile.delete", profileId });
    await new Promise<void>((resolve, reject) =>
      fixture.close((error) => (error ? reject(error) : resolve())),
    );
  }
});
