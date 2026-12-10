import { expect, test } from "@playwright/test";
import { api } from "./api";

test("retention settings update, preview prune, and confirmed one-off prune from Settings", async ({
  page,
}) => {
  const workspace = api(page.request);
  const res = await workspace.command({
    type: "retention.update",
    input: { enabled: false, operationsDays: 90, runsDays: 180, artifactsDays: 90 },
  });
  expect(res.retention?.enabled).toBe(false);

  await page.goto("/");
  await page.getByRole("button", { name: "Settings" }).click();
  const region = page.getByRole("region", { name: "Workspace retention" });
  await expect(region).toBeVisible();

  await region.getByLabel("Operations (days)").fill("30");
  await region.getByRole("button", { name: "Save retention" }).click();
  await expect(region.getByText("Retention settings saved.")).toBeVisible();

  await region.getByRole("button", { name: "Preview prune" }).click();
  const preview = region.getByRole("region", { name: "Retention preview" });
  await expect(preview).toBeVisible();
  await expect(preview.getByText(/Operations:/)).toBeVisible();

  await region.getByRole("button", { name: "Prune now" }).click();
  await expect(region.getByRole("status")).toContainText(/Deleted \d+ operations/);

  await workspace.command({
    type: "retention.update",
    input: { enabled: false, operationsDays: 90, runsDays: 180, artifactsDays: 90 },
  });
});
