import { expect, test } from "@playwright/test";
import type { Command, CommandResult } from "../../src/shared/types";

test("appended research keeps each query in real browser captures, exports, and the collection view", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  async function command(value: Command) {
    const response = await page.request.post("/api/command", { data: value });
    expect(response.ok(), await response.text()).toBeTruthy();
    return ((await response.json()) as CommandResult).data;
  }
  const name = `Query provenance ${Date.now()}`;
  const firstQuery = "First reading: first two visible records";
  const appendedQuery = "Second reading: bilingual research";
  const { profile } = await command({
    type: "profile.create",
    input: { name, startUrl: "http://127.0.0.1:4320/lab", interaction: "instant" },
  });
  const { session } = await command({ type: "session.start", profileId: profile!.id });
  try {
    const { collection } = await command({
      type: "session.extract",
      sessionId: session!.id,
      input: { name, selector: "[data-record]", limit: 2, query: firstQuery, expectedCount: 2 },
    });
    expect(collection!.records).toHaveLength(2);
    for (let index = 0; index < 2; index++) {
      const appended = await command({
        type: "session.extract",
        sessionId: session!.id,
        input: {
          collectionId: collection!.id,
          selector: "[data-record]",
          query: appendedQuery,
          expectedCount: 5,
        },
      });
      expect(appended.collection!.records).toHaveLength(5);
      expect(appended.collection!.records.slice(0, 2)).toEqual(collection!.records);
      expect(appended.collection!.expectedCount).toBeNull();
    }
    for (const format of ["json", "csv", "markdown"] as const) {
      const { artifact } = await command({
        type: "collection.export",
        collectionId: collection!.id,
        format,
      });
      const response = await page.request.get(`/api/artifacts/${artifact!.id}/file`);
      expect(response.ok()).toBeTruthy();
      const contents = await response.text();
      if (format === "json") {
        const queries = JSON.parse(contents).records.map(
          (record: { query: string }) => record.query,
        );
        expect(queries).toEqual([...Array(2).fill(firstQuery), ...Array(3).fill(appendedQuery)]);
      } else if (format === "csv") {
        expect(contents.match(/"Second reading: bilingual research","true"/g)).toHaveLength(3);
      } else {
        expect(contents.match(/Query: Second reading: bilingual research/g)).toHaveLength(3);
      }
    }
    await page.reload();
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
    await page.getByRole("button", { name: "Collections", exact: true }).click();
    await page.getByLabel("Search collections", { exact: true }).fill(appendedQuery);
    await page.locator(".collection-select").filter({ hasText: name }).click();
    await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
    await expect(page.locator(".records-table tbody tr")).toHaveCount(5);
    await expect(
      page.locator(".records-table").getByText(`Query: ${firstQuery}`, { exact: true }),
    ).toHaveCount(2);
    await expect(
      page.locator(".records-table").getByText(`Query: ${appendedQuery}`, { exact: true }),
    ).toHaveCount(3);
  } finally {
    await command({ type: "session.stop", sessionId: session!.id });
  }
});
