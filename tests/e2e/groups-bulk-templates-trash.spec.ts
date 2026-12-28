import { expect, test } from "@playwright/test";

test("groups, persistent profile filters, bulk actions, templates, and trash lifecycle", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });

  // 1. Create a profile group and verify filter persistence across reload.
  await page.getByRole("button", { name: "Manage groups", exact: true }).click();
  const groupName = `Ops ${Date.now()}`;
  await page.getByLabel("New group name", { exact: true }).fill(groupName);
  await page.getByRole("button", { name: "Add", exact: true }).click();
  await expect(
    page.getByRole("region", { name: "Profile groups" }).getByText(groupName),
  ).toBeVisible();
  await page.getByRole("button", { name: "Close groups", exact: true }).click();

  // Create a seed profile, assign group, and save it as a template.
  const seedName = `Seed Profile ${Date.now()}`;
  await page.getByRole("button", { name: "New profile", exact: true }).click();
  await page.getByLabel("Profile name", { exact: true }).fill(seedName);
  await page
    .getByRole("combobox", { name: "Group", exact: true })
    .selectOption({ label: groupName });
  await page.getByRole("button", { name: "Create profile", exact: true }).last().click();
  await expect(page.getByRole("dialog")).not.toBeVisible();

  await page.getByRole("button", { name: "Edit profile", exact: true }).click();
  await page.getByRole("button", { name: "Save as template", exact: true }).click();
  const templateName = `Ops Blueprint ${Date.now()}`;
  await page.getByLabel("Template name", { exact: true }).fill(templateName);
  await page.getByRole("button", { name: "Save template", exact: true }).click();
  await expect(page.getByText(`Saved template ${templateName}.`)).toBeVisible();
  await page.getByRole("button", { name: "Cancel", exact: true }).last().click();

  // Persist group filter & column toggle in localStorage across reload.
  await page
    .getByRole("combobox", { name: "Filter by group", exact: true })
    .selectOption({ label: groupName });
  await page.getByRole("button", { name: "Profile view columns", exact: true }).click();
  await page.reload();
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  await expect(
    page.getByRole("button", { name: "Profile view columns", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await page
    .getByRole("combobox", { name: "Filter by group", exact: true })
    .selectOption({ label: "All groups" });

  // 2. Instantiate 2 profiles from Templates.
  await page.getByRole("button", { name: "Templates", exact: true }).click();
  const tplCard = page.locator(".checkpoint-row").filter({ hasText: templateName });
  await expect(tplCard).toBeVisible();
  await tplCard.getByRole("button", { name: "Instantiate", exact: true }).click();
  await tplCard.getByLabel(`Instantiate count for ${templateName}`, { exact: true }).fill("2");
  await tplCard.getByRole("button", { name: "Create 2 profiles", exact: true }).click();
  await expect(page.getByText("Instantiated 2 profiles")).toBeVisible();

  // 3. Bulk tag + bulk move to Trash from Browser view.
  await page.getByRole("button", { name: "Browser", exact: true }).click();
  await page.getByLabel(`Select ${templateName} 1`, { exact: true }).check();
  await page.getByLabel(`Select ${templateName} 2`, { exact: true }).check();
  await page.getByRole("combobox", { name: "Bulk action", exact: true }).selectOption("addTags");
  await page.getByLabel("Bulk tags", { exact: true }).fill("e2e-batch");
  await page.getByRole("button", { name: "Apply (2)", exact: true }).click();
  await expect(page.locator(".profile-row").filter({ hasText: `${templateName} 1` })).toContainText(
    "e2e-batch",
    { timeout: 10_000 },
  );

  await page.getByRole("combobox", { name: "Bulk action", exact: true }).selectOption("trash");
  await page.getByRole("button", { name: "Move selected to Trash", exact: true }).click();
  await page.getByRole("button", { name: "Confirm Move to Trash", exact: true }).click();
  await expect(
    page.locator(".profile-select").filter({ hasText: `${templateName} 1` }),
  ).toHaveCount(0);

  // 4. Create checkpoint on seed profile, move to Trash, inspect purge blocker, delete checkpoint, then permanently purge.
  await page.getByRole("button", { name: "Checkpoints", exact: true }).click();
  await page
    .getByRole("combobox", { name: "Save a checkpoint of", exact: true })
    .selectOption({ label: seedName });
  await page.getByRole("button", { name: "Save checkpoint", exact: true }).click();
  await expect(page.locator(".checkpoint-row").filter({ hasText: seedName })).toBeVisible();

  await page.getByRole("button", { name: "Browser", exact: true }).click();
  await page.locator(".profile-select").filter({ hasText: seedName }).click();
  await page.getByRole("button", { name: "Move to Trash", exact: true }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Move to Trash", exact: true })
    .click();

  await page.getByRole("button", { name: /^Trash\b/ }).click();
  const seedTrashCard = page.locator(".checkpoint-row").filter({ hasText: seedName });
  await expect(seedTrashCard).toBeVisible();
  const requests: string[] = [];
  page.on("request", (request) => {
    if (request.url().endsWith("/api/command") && request.method() === "POST") {
      requests.push(request.postDataJSON()?.type);
    }
  });
  await seedTrashCard.getByRole("button", { name: "Delete permanently", exact: true }).click();
  await expect(seedTrashCard.getByRole("alert")).toContainText("checkpoint");
  expect(requests).toContain("profile.cleanupPlan");
  expect(requests).not.toContain("profile.purge");
  await expect(seedTrashCard.getByRole("button", { name: "Confirm permanent delete" })).toHaveCount(
    0,
  );

  // Jump to Checkpoints, delete blocking checkpoint, return to Trash and finish permanent purge.
  await seedTrashCard.getByRole("button", { name: "Open Checkpoints", exact: true }).click();
  const cpRow = page.locator(".checkpoint-row").filter({ hasText: seedName });
  await expect(cpRow).toContainText("In Trash");
  await cpRow.getByRole("button", { name: /^Delete checkpoint / }).click();
  await cpRow.getByRole("button", { name: "Confirm delete checkpoint", exact: true }).click();
  await expect(cpRow).toHaveCount(0);

  await page.getByRole("button", { name: /^Trash\b/ }).click();
  const seedTrashCardAgain = page.locator(".checkpoint-row").filter({ hasText: seedName });
  await seedTrashCardAgain.click({ button: "right" });
  await page.getByRole("menuitem", { name: "Delete permanently", exact: true }).click();
  await seedTrashCardAgain
    .getByRole("button", { name: "Confirm permanent delete", exact: true })
    .click();
  await expect(seedTrashCardAgain).toHaveCount(0);
  expect(requests.filter((type) => type === "profile.purge")).toHaveLength(1);
});
