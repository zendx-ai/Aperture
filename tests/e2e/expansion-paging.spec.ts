import { expect, test } from "@playwright/test";
import type {
  CollectionSummary,
  CollectionRecord,
  Operation,
  WorkspaceState,
} from "../../src/shared/types";

test("Collections and Activity load 1,000 rows through opaque HTTP cursors and keep live additions", async ({
  page,
}) => {
  await page.route("**/api/events", (route) => route.abort());
  const records: CollectionRecord[] = Array.from({ length: 1000 }, (_, index) => ({
    id: `record-${index}`,
    text: `Research row ${index}`,
    href: null,
    sourceUrl: "https://example.com/research",
    capturedAt: "2026-10-10T00:00:00Z",
    query: "Research",
  }));
  records[0].text = `${"x".repeat(239)}😀́${"y".repeat(60)}`;
  const operations: Operation[] = Array.from({ length: 1000 }, (_, index) => ({
    id: `operation-${index}`,
    sessionId: null,
    profileId: null,
    actor: "human",
    type: "session.act",
    summary: `Activity row ${index}`,
    status: "succeeded",
    detail: null,
    createdAt: new Date(Date.UTC(2026, 9, 10, 0, 0, 1000 - index)).toISOString(),
    completedAt: null,
  }));
  operations[150].status = "uncertain";
  const collection: CollectionSummary = {
    id: "paged-research",
    name: "Paged research",
    profileId: "profile",
    query: "Research",
    recordCount: 1000,
    completeness: "partial",
    terminationReason: "Visible matches only",
    expectedCount: null,
    createdAt: "2026-10-10T00:00:00Z",
    updatedAt: "2026-10-10T00:00:00Z",
  };
  const recordCursors = new Map<string, number>();
  const operationCursors = new Map<string, string>();
  let slowRefresh = false;
  let refreshRevision = 0;
  let fixtureState: WorkspaceState;
  await page.route("**/api/state", async (route) => {
    const response = await route.fetch();
    if (slowRefresh)
      collection.updatedAt = new Date(Date.UTC(2026, 9, 10, 0, 2, refreshRevision++)).toISOString();
    fixtureState = {
      ...(await response.json()),
      collections: [collection],
      operations: [
        ...operations.slice(0, 50),
        ...operations.filter((item) => ["running", "waiting", "uncertain"].includes(item.status)),
      ],
      operationCount: operations.length,
      operationsOmitted: operations.length - 50,
      proposals: [],
    };
    await route.fulfill({ response, json: fixtureState });
  });
  // This UI test supplies resource pages at the public HTTP boundary. Store cursor
  // stability is covered by ticket 04's Workspace.Execute tests.
  await page.route("**/api/command", async (route) => {
    const command = route.request().postDataJSON();
    if (command.type === "collection.records") {
      expect(command.omitState).toBe(true);
      if (slowRefresh) await new Promise((resolve) => setTimeout(resolve, 1600));
      const start = command.input?.cursor ? recordCursors.get(command.input?.cursor) : 0;
      if (start === undefined) throw new Error("Unknown collection cursor.");
      const limit = command.input?.limit ?? 100;
      const nextCursor = start + limit < records.length ? `record-page-${start + limit}` : "";
      if (nextCursor) recordCursors.set(nextCursor, start + limit);
      return route.fulfill({
        json: {
          data: {
            collectionRecords: {
              items: records.slice(start, start + limit),
              nextCursor,
              total: records.length,
            },
          },
          state: fixtureState,
        },
      });
    }
    if (command.type === "operation.list") {
      expect(command.omitState).toBe(true);
      const lastId = command.input?.cursor
        ? operationCursors.get(command.input?.cursor)
        : undefined;
      const start = lastId ? operations.findIndex((item) => item.id === lastId) + 1 : 0;
      const limit = command.input?.limit ?? 100;
      const items = operations.slice(start, start + limit);
      const last = items.at(-1);
      const nextCursor = start + limit < operations.length && last ? `older-than-${last.id}` : "";
      if (nextCursor && last) operationCursors.set(nextCursor, last.id);
      return route.fulfill({
        json: { data: { operations: { items, nextCursor } }, state: fixtureState },
      });
    }
    return route.continue();
  });
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "Collections", exact: true }).click();
  await expect(page.locator(".record-expanded summary").first()).toContainText("😀́");
  for (let count = 100; count <= 1000; count += 100) {
    await expect(page.locator(".records-table tbody tr")).toHaveCount(count);
    if (count < 1000) await page.getByRole("button", { name: "Load more", exact: true }).click();
  }
  await expect(page.getByRole("button", { name: "Load more", exact: true })).toHaveCount(0);
  slowRefresh = true;
  records[10].text = "Updated loaded research";
  records.push({ ...records[0], id: "live-record", text: "New live research" });
  collection.recordCount = records.length;
  collection.updatedAt = "2026-10-10T00:01:00Z";
  await expect(page.getByText("1000 of 1001 shown", { exact: true })).toBeVisible();
  // Refreshes take longer than the fallback poll interval. Repeated summary
  // revisions must queue another refresh instead of aborting every in-flight page.
  await expect(page.getByText("Updated loaded research", { exact: true })).toBeVisible({
    timeout: 12_000,
  });
  // Continuous background updates must not disable explicit pagination.
  const loadMore = page.getByRole("button", { name: "Load more", exact: true });
  await expect(loadMore).toBeEnabled();
  await loadMore.click();
  await expect(page.locator(".records-table tbody tr")).toHaveCount(1001, { timeout: 15_000 });
  slowRefresh = false;
  await expect(page.getByText("New live research", { exact: true })).toBeVisible();

  records.splice(10, 1);
  collection.recordCount = records.length;
  collection.updatedAt = "2026-10-11T00:00:00Z";
  await expect(page.locator(".records-table tbody tr")).toHaveCount(1000);
  await expect(page.getByText("Updated loaded research", { exact: true })).toHaveCount(0);

  await page.getByRole("button", { name: "Activity", exact: true }).click();
  for (let count = 100; count <= 1000; count += 100) {
    await expect(page.locator(".timeline-item")).toHaveCount(count === 100 ? 101 : count);
    if (count === 200) {
      // Replace a loaded row without changing the total. A merge-only
      // refresh can incorrectly keep the deleted item on a partial page.
      const removed = operations[10];
      operations[10] = { ...removed, id: "replacement", summary: "Replacement activity" };
      await expect(page.getByText("Activity row 10", { exact: true })).toHaveCount(0);
      await expect(page.getByText("Replacement activity", { exact: true })).toBeVisible();
      operations[10] = removed;
      await expect(page.getByText("Activity row 10", { exact: true })).toBeVisible();
    }
    if (count < 1000) await page.getByRole("button", { name: "Load more", exact: true }).click();
  }
  operations[150].status = "succeeded";
  operations[150].detail = "Reconciled from saved evidence";
  await expect(
    page.locator(".timeline-item").filter({ hasText: "Activity row 150" }).locator(".badge"),
  ).toHaveText("succeeded");
  operations.unshift({
    ...operations[0],
    id: "live-operation",
    summary: "New live activity",
    createdAt: "2026-10-10T01:00:00Z",
  });
  await expect(page.locator(".timeline-item")).toHaveCount(1001);
  await expect(page.locator(".timeline-item").first()).toContainText("New live activity");
  // Ticket 15: "Needs attention" links to the Attention inbox instead of filtering in place.
  await page.getByRole("button", { name: "Needs attention", exact: true }).click();
  await expect(page.getByTitle("Attention", { exact: true })).toHaveAttribute(
    "aria-current",
    "page",
  );
  await expect(page.getByText("Activity row 150", { exact: true })).toHaveCount(0);
});
