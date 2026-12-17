import { expect, test } from "@playwright/test";

test("create a proxy, assign it to two profiles, see usage count and delete blockers", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });

  await page.getByRole("button", { name: "Proxies", exact: true }).click();
  await page.getByTestId("add-proxy-button").click();

  const proxyName = `Shared EU ${Date.now()}`;
  await page.getByLabel("Proxy name", { exact: true }).fill(proxyName);
  await page
    .getByLabel("Proxy line", { exact: true })
    .fill("http://secret-user:secret-pass@shared-eu.test:8080");
  await page.getByRole("button", { name: "Create proxy", exact: true }).click();

  const list = page.getByTestId("proxy-list");
  await expect(list).toContainText(proxyName);
  await expect(list).toContainText("http://shared-eu.test:8080");
  await expect(list).toContainText("Used by 0 profiles");
  expect(await list.textContent()).not.toContain("secret-user");
  expect(await list.textContent()).not.toContain("secret-pass");

  await page.getByRole("button", { name: "Browser", exact: true }).click();
  const profileOne = `Proxy User One ${Date.now()}`;
  const profileTwo = `Proxy User Two ${Date.now()}`;
  for (const name of [profileOne, profileTwo]) {
    await page.getByRole("button", { name: "New profile", exact: true }).click();
    await page.getByLabel("Profile name", { exact: true }).fill(name);
    const proxyDetails = page
      .getByRole("dialog")
      .locator("details")
      .filter({ has: page.locator("summary").filter({ hasText: "Proxy connection" }) });
    await proxyDetails.locator("summary").click();
    await proxyDetails.getByLabel("Use a proxy for this profile", { exact: true }).check();
    await proxyDetails
      .getByRole("combobox", { name: "Saved proxy", exact: true })
      .selectOption({ label: `${proxyName} · http://shared-eu.test:8080 · Auth` });
    await page.getByRole("button", { name: "Create profile", exact: true }).last().click();
    await expect(page.getByRole("dialog")).not.toBeVisible();
  }

  await page.getByRole("button", { name: "Proxies", exact: true }).click();
  const card = page.locator(".proxy-card").filter({ hasText: proxyName });
  await expect(card).toContainText("Used by 2 profiles");

  await card.getByRole("button", { name: "Delete", exact: true }).click();
  await card.getByRole("button", { name: "Confirm delete", exact: true }).click();
  const blockerAlert = card.getByRole("alert");
  await expect(blockerAlert).toBeVisible();
  await expect(blockerAlert).toContainText(profileOne);
  await expect(blockerAlert).toContainText(profileTwo);

  await card.getByRole("button", { name: "Cancel", exact: true }).click();
  await page.getByTestId("paste-proxies-button").click();
  await page
    .getByLabel(/Proxy lines/)
    .fill(
      "http://u1:paste-secret@paste-one.test:8080\nu1:other@paste-one.test:8080\nhttp://paste-two.test:8081",
    );
  await page.getByRole("button", { name: "Import 3 line(s)", exact: true }).click();
  const outcomes = page.getByTestId("paste-outcomes");
  await expect(outcomes).toContainText("2 created · 1 duplicate · 0 invalid");
  expect(await outcomes.textContent()).not.toContain("paste-secret");
});
