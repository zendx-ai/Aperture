import { afterEach, describe, expect, it } from "vitest";
import { mkdtemp, readFile, rm, stat, writeFile } from "node:fs/promises";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { createHash } from "node:crypto";
import { pathToFileURL } from "node:url";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Workspace } from "../src/core/workspace.ts";
import { PROFILE_NAME_MAX_LENGTH } from "../src/shared/limits.ts";
import type {
  BrowserAction,
  BrowserRuntime,
  Observation,
  ResearchRecord,
  RuntimeLaunch,
  RuntimeSessionInfo,
} from "../src/shared/types.ts";

const human = { kind: "human", id: "local-user" } as const;
const agent = { kind: "agent", id: "research-agent" } as const;
class TestBrowser implements BrowserRuntime {
  launches: RuntimeLaunch[] = [];
  inputs: BrowserAction[] = [];
  records: ResearchRecord[] = [];
  confirmed = false;
  websiteState: string | null = null;
  loadedState: string | null = null;
  pageUrl = "https://example.test/research";
  revision = 1;
  draftValue = "Initial draft";
  engineGate: Promise<void> | null = null;
  closed = false;
  stopFailure = false;
  perform: ((signal?: AbortSignal) => Promise<void>) | null = null;
  async engines() {
    await this.engineGate;
    return [
      {
        id: "chromium" as const,
        name: "Chromium",
        available: true,
        version: "test",
        description: "Test adapter",
        capabilities: [],
      },
    ];
  }
  async launch(input: RuntimeLaunch) {
    this.launches.push(input);
    this.loadedState = await readFile(
      join(input.dataDir, "website-state"),
      "utf8",
    ).catch(() => null);
    if (this.websiteState)
      await writeFile(join(input.dataDir, "website-state"), this.websiteState);
    return this.info(input.sessionId);
  }
  async stop() {
    if (this.stopFailure) throw new Error("Browser cleanup has not completed");
    return [];
  }
  async info(_sessionId: string): Promise<RuntimeSessionInfo> {
    if (this.closed)
      throw Object.assign(new Error("Session closed"), {
        code: "SESSION_CLOSED",
      });
    return {
      version: "test",
      pages: [
        {
          id: "page-1",
          url: "https://example.test/research",
          title: "Research",
        },
      ],
      activePageId: "page-1",
      recording: false,
      metrics: {
        memoryMb: null,
        memorySource: "unavailable",
        responseBytes: 0,
        requests: 0,
        failedRequests: 0,
        actions: this.inputs.length,
      },
    };
  }
  async observe(sessionId: string): Promise<Observation> {
    return {
      sessionId,
      pageId: "page-1",
      revision: this.revision,
      url: this.pageUrl,
      title: "Research",
      capturedAt: "2026-10-02T10:00:00.000Z",
      text: "Research",
      elements: [
        {
          ref: "changing-reference",
          role: "textbox",
          tag: "textarea",
          name: "Draft",
          value: this.draftValue.slice(0, 1000),
        },
      ],
    };
  }
  async act(_sessionId: string, action: BrowserAction, signal?: AbortSignal) {
    this.inputs.push(structuredClone(action));
    await this.perform?.(signal);
  }
  async draftDigest() {
    return createHash("sha256").update(this.draftValue).digest("hex");
  }
  async extract() {
    return structuredClone(this.records);
  }
  async verify() {
    return {
      confirmed: this.confirmed,
      evidence: this.confirmed
        ? "Visible receipt 123"
        : "Receipt was not observed",
    };
  }
  async screenshot() {
    return Buffer.from("real adapter bytes");
  }
  async record() {
    return null;
  }
  async close() {}
}

const cleanups: Array<() => Promise<void>> = [];
afterEach(async () => {
  for (const cleanup of cleanups.splice(0).reverse()) await cleanup();
});
async function setup(now?: () => Date) {
  const dataDir = await mkdtemp(join(tmpdir(), "aperture-test-"));
  const runtime = new TestBrowser();
  const workspace = new Workspace({ dataDir, runtime, now });
  cleanups.push(() => rm(dataDir, { recursive: true, force: true }));
  cleanups.push(() => workspace.close());
  await workspace.initialize();
  return { workspace, runtime, dataDir };
}

describe("durable workspace", () => {
  it("reserves failed launch and lost-browser cleanup until shutdown is acknowledged", async () => {
    const { workspace, runtime } = await setup();
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Cleanup failures" } },
        human,
      )
    ).data.profile!;
    runtime.closed = true;
    runtime.stopFailure = true;
    try {
      await expect(
        workspace.execute(
          { type: "session.start", profileId: profile.id },
          human,
        ),
      ).rejects.toMatchObject({ statusCode: 502 });
      let state = await workspace.getState();
      expect(state.sessions[0]).toMatchObject({
        status: "crashed",
        cleanupPending: true,
        stoppedAt: null,
      });
      runtime.closed = false;
      await expect(
        workspace.execute(
          { type: "session.start", profileId: profile.id },
          human,
        ),
      ).rejects.toMatchObject({ code: "profile_busy" });
      runtime.stopFailure = false;
      await workspace.execute(
        { type: "session.stop", sessionId: state.sessions[0]!.id },
        human,
      );
      const started = (
        await workspace.execute(
          { type: "session.start", profileId: profile.id },
          human,
        )
      ).data.session!;
      runtime.closed = true;
      runtime.stopFailure = true;
      state = await workspace.getState();
      expect(
        state.sessions.find((session) => session.id === started.id),
      ).toMatchObject({
        status: "crashed",
        cleanupPending: true,
        stoppedAt: null,
      });
      runtime.closed = false;
      runtime.stopFailure = false;
      await workspace.execute(
        { type: "session.stop", sessionId: started.id },
        human,
      );
    } finally {
      runtime.closed = false;
      runtime.stopFailure = false;
    }
  });
  it("retains a failed cleanup reservation and quick data until the original controller retries successfully", async () => {
    const { workspace, runtime, dataDir } = await setup();
    runtime.websiteState = "unfinished browser state";
    await workspace.execute(
      { type: "settings.update", input: { maxSessions: 1 } },
      human,
    );
    const started = await workspace.execute({ type: "session.quick" }, agent),
      session = started.data.session!,
      lease = started.data.lease!;
    runtime.stopFailure = true;
    try {
      await expect(
        workspace.execute(
          { type: "session.stop", sessionId: session.id, lease },
          agent,
        ),
      ).rejects.toMatchObject({ code: "browser_stop_failed" });
      expect(
        (await workspace.getState()).sessions.find(
          (item) => item.id === session.id,
        ),
      ).toMatchObject({
        cleanupPending: true,
        stoppedAt: null,
        status: "crashed",
      });
      expect(
        await readFile(
          join(dataDir, "profiles", session.profileId, "website-state"),
          "utf8",
        ),
      ).toBe("unfinished browser state");
      await expect(
        workspace.execute(
          { type: "session.start", profileId: session.profileId },
          human,
        ),
      ).rejects.toMatchObject({ code: "profile_busy" });
      await expect(
        workspace.execute({ type: "session.quick" }, human),
      ).rejects.toMatchObject({ code: "capacity_exceeded" });
      await expect(
        workspace.execute(
          {
            type: "session.stop",
            sessionId: session.id,
            lease: { ...lease, token: "forged" },
          },
          agent,
        ),
      ).rejects.toMatchObject({ code: "stale_lease" });
      runtime.stopFailure = false;
      await workspace.execute(
        { type: "session.stop", sessionId: session.id, lease },
        agent,
      );
      expect(
        (await workspace.getState()).sessions.find(
          (item) => item.id === session.id,
        ),
      ).toMatchObject({ status: "stopped", cleanupPending: false });
      expect((await workspace.getState()).profiles).toHaveLength(0);
      await expect(
        stat(join(dataDir, "profiles", session.profileId)),
      ).rejects.toMatchObject({ code: "ENOENT" });
    } finally {
      runtime.stopFailure = false;
    }
  });
  it("keeps maximum-length copied and restored profile names editable", async () => {
    const { workspace } = await setup();
    const name = "n".repeat(PROFILE_NAME_MAX_LENGTH);
    const source = (
      await workspace.execute(
        { type: "profile.create", input: { name } },
        human,
      )
    ).data.profile!;
    const duplicate = (
      await workspace.execute(
        { type: "profile.duplicate", profileId: source.id },
        human,
      )
    ).data.profile!;
    expect(duplicate.name.length).toBeLessThanOrEqual(PROFILE_NAME_MAX_LENGTH);
    await workspace.execute(
      {
        type: "profile.update",
        profileId: duplicate.id,
        input: { name: duplicate.name, notes: "Edited copy" },
      },
      human,
    );
    const checkpoint = (
      await workspace.execute(
        { type: "checkpoint.create", profileId: source.id },
        human,
      )
    ).data.checkpoint!;
    const restored = (
      await workspace.execute(
        { type: "checkpoint.restore", checkpointId: checkpoint.id },
        human,
      )
    ).data.profile!;
    expect(restored.name.length).toBeLessThanOrEqual(PROFILE_NAME_MAX_LENGTH);
    await workspace.execute(
      {
        type: "profile.update",
        profileId: restored.id,
        input: { name: restored.name, notes: "Edited restore" },
      },
      human,
    );
    await expect(
      workspace.execute(
        { type: "profile.create", input: { name: name + "x" } },
        human,
      ),
    ).rejects.toMatchObject({ code: "validation_error" });
  });
  it("rejects changes beyond the public observation's truncated draft preview", async () => {
    const { workspace, runtime } = await setup();
    runtime.draftValue = "x".repeat(1400) + "reviewed suffix";
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Long draft" } },
        human,
      )
    ).data.profile!;
    const sessionId = (
      await workspace.execute(
        { type: "session.start", profileId: profile.id },
        human,
      )
    ).data.session!.id;
    const proposal = (
      await workspace.execute(
        {
          type: "proposal.create",
          sessionId,
          title: "Publish long draft",
          action: { type: "click", selector: "#publish" },
          verification: { selector: "#receipt" },
        },
        human,
      )
    ).data.proposal!;
    runtime.draftValue = "x".repeat(1400) + "unreviewed suffix";
    expect(
      (
        await workspace.execute(
          { type: "proposal.approve", proposalId: proposal.id },
          human,
        )
      ).data.proposal,
    ).toMatchObject({ status: "failed" });
    expect(runtime.inputs).toHaveLength(0);
  });
  it("retains a coherent profile across restart without exposing its proxy password", async () => {
    const { workspace, runtime, dataDir } = await setup();
    const created = await workspace.execute(
      {
        type: "profile.create",
        input: {
          name: "研究账号",
          proxy: {
            server: "http://proxy.test:8080",
            username: "private-user",
            password: "secret-value-789",
          },
        },
      },
      human,
    );
    const profile = created.data.profile!;
    expect(profile).toMatchObject({
      name: "研究账号",
      engine: "chromium",
      interaction: "natural",
      mode: "persistent",
      proxy: { server: "http://proxy.test:8080", hasPassword: true },
    });
    expect(JSON.stringify(created.state)).not.toContain("secret-value-789");
    await workspace.close();
    const reopened = new Workspace({ dataDir, runtime });
    cleanups.push(() => reopened.close());
    await reopened.initialize();
    expect((await reopened.getState()).profiles[0]).toEqual(profile);
    expect(
      (await readFile(join(dataDir, "workspace.sqlite"))).includes(
        Buffer.from("secret-value-789"),
      ),
    ).toBe(false);
    await reopened.execute(
      { type: "session.start", profileId: profile.id },
      human,
    );
    expect(runtime.launches[0]?.proxy?.password).toBe("secret-value-789");
  });

  it("reserves profiles atomically and duplicates only a stopped identity with a fresh seed", async () => {
    const { workspace, runtime } = await setup();
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Persistent" } },
        human,
      )
    ).data.profile!;
    const starts = await Promise.allSettled([
      workspace.execute(
        { type: "session.start", profileId: profile.id },
        human,
      ),
      workspace.execute(
        { type: "session.start", profileId: profile.id },
        human,
      ),
    ]);
    expect(
      starts.filter((result) => result.status === "fulfilled"),
    ).toHaveLength(1);
    expect(runtime.launches).toHaveLength(1);
    await expect(
      workspace.execute(
        {
          type: "profile.update",
          profileId: profile.id,
          input: { timezone: "Asia/Singapore" },
        },
        human,
      ),
    ).rejects.toMatchObject({ code: "profile_busy" });
    await expect(
      workspace.execute(
        { type: "profile.duplicate", profileId: profile.id },
        human,
      ),
    ).rejects.toMatchObject({ code: "profile_busy" });
    const session = (await workspace.getState()).sessions[0]!;
    await workspace.execute(
      { type: "session.stop", sessionId: session.id },
      human,
    );
    const duplicate = (
      await workspace.execute(
        { type: "profile.duplicate", profileId: profile.id },
        human,
      )
    ).data.profile!;
    expect(duplicate.id).not.toBe(profile.id);
    expect(duplicate.seed).not.toBe(profile.seed);
    await workspace.execute(
      {
        type: "profile.update",
        profileId: profile.id,
        input: { timezone: "Asia/Singapore" },
      },
      human,
    );
    expect(
      (await workspace.getState()).profiles.find((p) => p.id === profile.id)
        ?.timezone,
    ).toBe("Asia/Singapore");
  });

  it("revokes an agent before draining input and rejects queued and resumed stale grants", async () => {
    const { workspace, runtime } = await setup();
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Shared" } },
        human,
      )
    ).data.profile!;
    const started = await workspace.execute(
      { type: "session.start", profileId: profile.id },
      agent,
    );
    const sessionId = started.data.session!.id;
    const lease = started.data.lease!;
    expect(lease).toMatchObject({ sessionId, owner: agent.id });
    let entered!: () => void;
    const inputStarted = new Promise<void>((resolve) => {
      entered = resolve;
    });
    runtime.perform = async (signal) => {
      entered();
      await new Promise<void>((_resolve, reject) =>
        signal!.addEventListener("abort", () => reject(new Error("aborted")), {
          once: true,
        }),
      );
    };
    const first = workspace
      .execute(
        {
          type: "session.act",
          sessionId,
          lease,
          action: { type: "fill", selector: "#draft", text: "private text" },
        },
        agent,
      )
      .catch((error) => error);
    await inputStarted;
    const second = workspace
      .execute(
        {
          type: "session.act",
          sessionId,
          lease,
          action: { type: "click", selector: "#publish" },
        },
        agent,
      )
      .catch((error) => error);
    await workspace.execute({ type: "session.takeover", sessionId }, human);
    expect(await first).toMatchObject({ code: "action_interrupted" });
    expect(await second).toMatchObject({ code: "stale_lease" });
    expect(runtime.inputs).toHaveLength(1);
    await expect(
      workspace.execute(
        {
          type: "session.act",
          sessionId,
          lease,
          action: { type: "click", selector: "#publish" },
        },
        agent,
      ),
    ).rejects.toMatchObject({ code: "stale_lease" });
    await expect(
      workspace.execute({ type: "session.takeover", sessionId }, agent),
    ).rejects.toMatchObject({ code: "human_required" });
  });

  it("dispatches an approved immutable proposal once and preserves an unverified outcome until read-only reconciliation", async () => {
    const { workspace, runtime } = await setup();
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Publisher" } },
        human,
      )
    ).data.profile!;
    const start = await workspace.execute(
      { type: "session.start", profileId: profile.id },
      agent,
    );
    const sessionId = start.data.session!.id,
      lease = start.data.lease!;
    const action: BrowserAction = {
      type: "click",
      selector: "#publish",
      revision: 1,
    };
    const command = {
      type: "proposal.create" as const,
      sessionId,
      lease,
      requestId: "publish-123",
      title: "Publish reviewed draft",
      action,
      verification: { selector: "#receipt" },
    };
    const proposal = (await workspace.execute(command, agent)).data.proposal!;
    expect(runtime.inputs).toHaveLength(0);
    expect((await workspace.execute(command, agent)).data.proposal?.id).toBe(
      proposal.id,
    );
    await expect(
      workspace.execute({ ...command, title: "Changed target" }, agent),
    ).rejects.toMatchObject({ code: "request_conflict" });
    await expect(
      workspace.execute(
        { type: "proposal.approve", proposalId: proposal.id },
        agent,
      ),
    ).rejects.toMatchObject({ code: "human_required" });
    action.selector = "#different-button";
    await workspace.execute({ type: "session.takeover", sessionId }, human);
    await Promise.all([
      workspace.execute(
        { type: "proposal.approve", proposalId: proposal.id },
        human,
      ),
      workspace.execute(
        { type: "proposal.approve", proposalId: proposal.id },
        human,
      ),
    ]);
    expect(runtime.inputs).toEqual([
      { type: "click", selector: "#publish", revision: 1 },
    ]);
    expect((await workspace.getState()).proposals[0]?.status).toBe("uncertain");
    runtime.confirmed = true;
    expect(
      (
        await workspace.execute(
          { type: "proposal.verify", proposalId: proposal.id },
          human,
        )
      ).data.proposal?.status,
    ).toBe("confirmed");
    expect(runtime.inputs).toHaveLength(1);
  });

  it("keeps deduplicated, source-backed partial research and retrieves safe real exports after restart", async () => {
    const { workspace, runtime, dataDir } = await setup();
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Collector" } },
        human,
      )
    ).data.profile!;
    const sessionId = (
      await workspace.execute(
        { type: "session.start", profileId: profile.id },
        human,
      )
    ).data.session!.id;
    runtime.records = [
      {
        id: "one",
        text: "中文研究 🧭",
        href: "https://example.test/article",
        sourceUrl: "https://example.test/research",
        capturedAt: "2026-10-03T00:00:00.000Z",
      },
      {
        id: "two",
        text: '=HYPERLINK("https://evil.test")',
        href: null,
        sourceUrl: "https://example.test/research",
        capturedAt: "2026-10-03T00:00:00.000Z",
      },
    ];
    const collection = (
      await workspace.execute(
        {
          type: "session.extract",
          sessionId,
          input: { name: "Research", expectedCount: 2 },
        },
        human,
      )
    ).data.collection!;
    await workspace.execute(
      {
        type: "session.extract",
        sessionId,
        input: { collectionId: collection.id, expectedCount: 2 },
      },
      human,
    );
    expect((await workspace.getState()).collections[0]).toMatchObject({
      completeness: "partial",
      records: [
        { text: "中文研究 🧭", sourceUrl: "https://example.test/research" },
        { text: '=HYPERLINK("https://evil.test")' },
      ],
    });
    const exported = (
      await workspace.execute(
        {
          type: "collection.export",
          collectionId: collection.id,
          format: "csv",
        },
        human,
      )
    ).data.artifact!;
    expect(
      await readFile(workspace.artifactFile(exported.id).path, "utf8"),
    ).toContain("'=HYPERLINK");
    const screenshot = (
      await workspace.execute({ type: "session.screenshot", sessionId }, human)
    ).data.artifact!;
    expect(await readFile(workspace.artifactFile(screenshot.id).path)).toEqual(
      Buffer.from("real adapter bytes"),
    );
    await workspace.close();
    const reopened = new Workspace({ dataDir, runtime });
    cleanups.push(() => reopened.close());
    await reopened.initialize();
    expect((await reopened.getState()).collections[0]?.records).toHaveLength(2);
    expect(reopened.artifactFile(exported.id).mimeType).toContain("text/csv");
  });

  it("restores an integrity-checked stopped profile into a new identity container and preserves originals on corruption", async () => {
    const { workspace, runtime, dataDir } = await setup();
    runtime.websiteState = "saved-login-cookie";
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Checkpoint account" } },
        human,
      )
    ).data.profile!;
    const sessionId = (
      await workspace.execute(
        { type: "session.start", profileId: profile.id },
        human,
      )
    ).data.session!.id;
    await expect(
      workspace.execute(
        { type: "checkpoint.create", profileId: profile.id },
        human,
      ),
    ).rejects.toMatchObject({ code: "profile_busy" });
    await workspace.execute({ type: "session.stop", sessionId }, human);
    const checkpoint = (
      await workspace.execute(
        { type: "checkpoint.create", profileId: profile.id },
        human,
      )
    ).data.checkpoint!;
    runtime.websiteState = null;
    const restored = (
      await workspace.execute(
        {
          type: "checkpoint.restore",
          checkpointId: checkpoint.id,
          name: "Recovered",
        },
        human,
      )
    ).data.profile!;
    expect(restored.id).not.toBe(profile.id);
    expect(restored.seed).toBe(profile.seed);
    await workspace.execute(
      { type: "session.start", profileId: restored.id },
      human,
    );
    expect(runtime.loadedState).toBe("saved-login-cookie");
    await writeFile(
      join(dataDir, "checkpoints", checkpoint.id, "profile", "website-state"),
      "corrupted",
    );
    await expect(
      workspace.execute(
        { type: "checkpoint.restore", checkpointId: checkpoint.id },
        human,
      ),
    ).rejects.toMatchObject({ code: "checkpoint_corrupt" });
    expect((await workspace.getState()).profiles).toHaveLength(2);
    expect(
      await readFile(
        join(dataDir, "profiles", profile.id, "website-state"),
        "utf8",
      ),
    ).toBe("saved-login-cookie");
    expect((await workspace.getState()).checkpoints[0]?.id).toBe(checkpoint.id);
  });

  it("refuses a stale proposal destination and a confirmation that was already present before dispatch", async () => {
    const { workspace, runtime } = await setup();
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Review" } },
        human,
      )
    ).data.profile!;
    const sessionId = (
      await workspace.execute(
        { type: "session.start", profileId: profile.id },
        human,
      )
    ).data.session!.id;
    const prepare = () =>
      workspace.execute(
        {
          type: "proposal.create",
          sessionId,
          title: "Publish",
          action: { type: "click", selector: "#publish" },
          verification: { selector: "#confirmation" },
        },
        human,
      );
    const first = (await prepare()).data.proposal!;
    runtime.pageUrl = "https://other.test/account";
    expect(
      (
        await workspace.execute(
          { type: "proposal.approve", proposalId: first.id },
          human,
        )
      ).data.proposal,
    ).toMatchObject({ status: "failed" });
    expect(runtime.inputs).toHaveLength(0);
    const second = (await prepare()).data.proposal!;
    runtime.confirmed = true;
    expect(
      (
        await workspace.execute(
          { type: "proposal.approve", proposalId: second.id },
          human,
        )
      ).data.proposal,
    ).toMatchObject({ status: "failed" });
    expect(runtime.inputs).toHaveLength(0);
  });

  it("honors the fleet cap and disposes idle quick-session state while retaining saved profiles", async () => {
    let clock = new Date("2026-10-03T00:00:00Z");
    const { workspace, runtime, dataDir } = await setup(() => clock);
    runtime.websiteState = "temporary cookie";
    await workspace.execute(
      {
        type: "settings.update",
        input: { maxSessions: 1, idleTimeoutMinutes: 1 },
      },
      human,
    );
    const saved = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Keep me" } },
        human,
      )
    ).data.profile!;
    const quick = (await workspace.execute({ type: "session.quick" }, human))
      .data.session!;
    await expect(
      workspace.execute({ type: "session.quick" }, human),
    ).rejects.toMatchObject({ code: "capacity_exceeded" });
    expect((await workspace.getState()).profiles).toHaveLength(2);
    await workspace.execute(
      { type: "session.release", sessionId: quick.id },
      human,
    );
    clock = new Date("2026-10-03T00:02:00Z");
    expect(
      (await workspace.getState()).sessions.find((s) => s.id === quick.id)
        ?.status,
    ).toBe("stopped");
    expect((await workspace.getState()).profiles.map((p) => p.id)).toEqual([
      saved.id,
    ]);
    await expect(
      stat(join(dataDir, "profiles", quick.profileId)),
    ).rejects.toMatchObject({ code: "ENOENT" });
  });

  it("recovers a killed controller as crashed and uncertain without replaying a dispatched write", async () => {
    const dataDir = await mkdtemp(join(tmpdir(), "aperture-crash-"));
    cleanups.push(() => rm(dataDir, { recursive: true, force: true }));
    const moduleUrl = pathToFileURL(
      join(process.cwd(), "src/core/workspace.ts"),
    ).href;
    const script = `import {Workspace} from ${JSON.stringify(moduleUrl)};
      const info=()=>({version:'test',pages:[],activePageId:null,metrics:{memoryMb:null,memorySource:'unavailable',responseBytes:0,requests:0,failedRequests:0,actions:0},recording:false});
      const runtime={engines:async()=>[{id:'chromium',name:'test',available:true,version:'test',description:'test',capabilities:[]}],launch:async()=>info(),info:async()=>info(),stop:async()=>[],observe:async id=>({sessionId:id,pageId:'page',revision:1,url:'https://example.test/publish',title:'Draft',capturedAt:new Date().toISOString(),text:'',elements:[]}),draftDigest:async()=>"private-draft-digest",act:async()=>{console.log('DISPATCH_STARTED');await new Promise(()=>{});},verify:async()=>({confirmed:false,evidence:'unconfirmed'}),extract:async()=>[],screenshot:async()=>Buffer.alloc(0),record:async()=>null,close:async()=>{}};
      setInterval(()=>{},1000);
      const workspace=new Workspace({dataDir:process.env.APERTURE_CRASH_DIR,runtime});await workspace.initialize();
      const human={kind:'human',id:'local-user'},agent={kind:'agent',id:'research-agent'};
      await workspace.execute({type:'session.quick'},human);
      const profile=(await workspace.execute({type:'profile.create',input:{name:'Crash',allowUnattendedWrites:true}},human)).data.profile;
      const started=await workspace.execute({type:'session.start',profileId:profile.id},agent);
      await workspace.execute({type:'proposal.create',sessionId:started.data.session.id,lease:started.data.lease,requestId:'crash-write',title:'Publish',action:{type:'click',selector:'#publish'},verification:{selector:'#receipt'}},agent);`;
    const child = spawn(
      process.execPath,
      ["--import", "tsx", "--input-type=module", "-e", script],
      {
        env: { ...process.env, APERTURE_CRASH_DIR: dataDir },
        stdio: ["ignore", "pipe", "pipe"],
      },
    );
    try {
      await new Promise<void>((resolve, reject) => {
        const timer = setTimeout(
          () => reject(new Error("Crash fixture did not reach dispatch")),
          8000,
        );
        let output = "";
        child.stdout.on("data", (chunk) => {
          output += chunk.toString();
          if (output.includes("DISPATCH_STARTED")) {
            clearTimeout(timer);
            resolve();
          }
        });
        child.once("error", (error) => {
          clearTimeout(timer);
          reject(error);
        });
        child.once("exit", (code) => {
          clearTimeout(timer);
          if (code !== null)
            reject(new Error(`Crash fixture exited early: ${code}`));
        });
      });
    } finally {
      child.kill("SIGKILL");
      await once(child, "exit");
    }
    const runtime = new TestBrowser(),
      workspace = new Workspace({ dataDir, runtime });
    runtime.stopFailure = true;
    cleanups.push(() => workspace.close());
    await workspace.initialize();
    const state = await workspace.getState();
    expect(state.sessions[0]?.status).toBe("crashed");
    expect(state.proposals[0]?.status).toBe("uncertain");
    expect(state.operations[0]?.status).toBe("uncertain");
    expect(state.profiles).toHaveLength(2);
    expect(
      state.sessions.every(
        (session) => session.cleanupPending && session.stoppedAt === null,
      ),
    ).toBe(true);
    await expect(
      workspace.execute(
        { type: "session.start", profileId: state.sessions[0]!.profileId },
        human,
      ),
    ).rejects.toMatchObject({ code: "profile_busy" });
    runtime.stopFailure = false;
    for (const session of state.sessions)
      await workspace.execute(
        { type: "session.stop", sessionId: session.id },
        human,
      );
    expect((await workspace.getState()).profiles).toHaveLength(1);
    const proposal = state.proposals[0]!;
    await workspace.execute(
      { type: "proposal.approve", proposalId: proposal.id },
      human,
    );
    expect(runtime.inputs).toHaveLength(0);
    expect(
      (
        await workspace.execute(
          {
            type: "proposal.create",
            sessionId: proposal.sessionId,
            requestId: "crash-write",
            title: "Publish",
            action: { type: "click", selector: "#publish" },
            verification: { selector: "#receipt" },
          },
          agent,
        )
      ).data.proposal?.id,
    ).toBe(proposal.id);
  }, 15000);

  it("reserves identity configuration before asynchronous engine checks begin", async () => {
    const { workspace, runtime } = await setup();
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Atomic launch" } },
        human,
      )
    ).data.profile!;
    let release!: () => void;
    runtime.engineGate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const launching = workspace.execute(
      { type: "session.start", profileId: profile.id },
      human,
    );
    const editing = workspace
      .execute(
        {
          type: "profile.update",
          profileId: profile.id,
          input: { timezone: "Asia/Singapore" },
        },
        human,
      )
      .catch((error) => error);
    release();
    await launching;
    expect(await editing).toMatchObject({ code: "profile_busy" });
    expect(runtime.launches[0]?.profile.timezone).toBe("UTC");
  });

  it("revokes control and releases capacity when the actual browser disappears", async () => {
    const { workspace, runtime } = await setup();
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Closed externally" } },
        human,
      )
    ).data.profile!;
    const started = await workspace.execute(
      { type: "session.start", profileId: profile.id },
      agent,
    );
    runtime.closed = true;
    const session = (await workspace.getState()).sessions[0]!;
    expect(session).toMatchObject({
      status: "crashed",
      owner: null,
      control: "attention",
    });
    await expect(
      workspace.execute(
        {
          type: "session.act",
          sessionId: session.id,
          lease: started.data.lease,
          action: { type: "click", selector: "#send" },
        },
        agent,
      ),
    ).rejects.toMatchObject({ code: "session_not_running" });
    runtime.closed = false;
    await workspace.execute(
      { type: "session.start", profileId: profile.id },
      human,
    );
    expect(
      (await workspace.getState()).sessions.filter(
        (s) => s.status === "running",
      ),
    ).toHaveLength(1);
  });

  it("never mints a replacement capability from an owner ID alone", async () => {
    const { workspace } = await setup();
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Capability owner" } },
        human,
      )
    ).data.profile!;
    const started = await workspace.execute(
        { type: "session.start", profileId: profile.id },
        agent,
      ),
      sessionId = started.data.session!.id;
    await expect(
      workspace.execute(
        { type: "session.acquire", sessionId, owner: agent.id },
        agent,
      ),
    ).rejects.toMatchObject({ code: "control_busy" });
    await expect(
      workspace.execute({ type: "session.stop", sessionId }, agent),
    ).rejects.toMatchObject({ code: "lease_required" });
    await workspace.execute({ type: "session.takeover", sessionId }, human);
    await expect(
      workspace.execute(
        { type: "session.acquire", sessionId, owner: human.id },
        { kind: "agent", id: human.id },
      ),
    ).rejects.toMatchObject({ code: "control_busy" });
  });

  it("redacts input and keeps a lost dispatch response uncertain and deduplicated", async () => {
    const { workspace, runtime } = await setup();
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Private input" } },
        human,
      )
    ).data.profile!;
    const started = await workspace.execute(
      { type: "session.start", profileId: profile.id },
      agent,
    );
    const command = {
      type: "session.act" as const,
      sessionId: started.data.session!.id,
      lease: started.data.lease,
      requestId: "input-once",
      action: {
        type: "fill" as const,
        selector: "#password",
        text: "secret-password-999",
      },
    };
    runtime.perform = async () => {
      throw new Error("Response lost for secret-password-999");
    };
    await expect(workspace.execute(command, agent)).rejects.toMatchObject({
      code: "browser_operation_failed",
    });
    const state = await workspace.getState();
    expect(state.operations[0]?.status).toBe("uncertain");
    expect(JSON.stringify(state)).not.toContain("secret-password-999");
    runtime.perform = null;
    await workspace.execute(command, agent);
    expect(runtime.inputs).toHaveLength(1);
    await expect(
      workspace.execute(
        { ...command, action: { ...command.action, text: "changed" } },
        agent,
      ),
    ).rejects.toMatchObject({ code: "request_conflict" });
  });

  it("requires a fresh proposal when visible draft inputs change on the same document", async () => {
    const { workspace, runtime } = await setup();
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Draft review" } },
        human,
      )
    ).data.profile!;
    const sessionId = (
      await workspace.execute(
        { type: "session.start", profileId: profile.id },
        human,
      )
    ).data.session!.id;
    const proposal = (
      await workspace.execute(
        {
          type: "proposal.create",
          sessionId,
          title: "Publish draft",
          action: { type: "click", selector: "#publish" },
          verification: { selector: "#receipt" },
        },
        human,
      )
    ).data.proposal!;
    runtime.draftValue = "A different draft";
    expect(
      (
        await workspace.execute(
          { type: "proposal.approve", proposalId: proposal.id },
          human,
        )
      ).data.proposal,
    ).toMatchObject({ status: "failed" });
    expect(runtime.inputs).toHaveLength(0);
  });

  it("does not run crash recovery while another workspace owns the same private directory", async () => {
    const { workspace, runtime, dataDir } = await setup();
    const profile = (
      await workspace.execute(
        { type: "profile.create", input: { name: "Live workspace" } },
        human,
      )
    ).data.profile!;
    const session = (
      await workspace.execute(
        { type: "session.start", profileId: profile.id },
        human,
      )
    ).data.session!;
    const second = new Workspace({ dataDir, runtime });
    cleanups.push(() => second.close());
    await expect(second.initialize()).rejects.toMatchObject({
      code: "workspace_in_use",
    });
    expect(
      (await workspace.getState()).sessions.find(
        (item) => item.id === session.id,
      )?.status,
    ).toBe("running");
  });

  it("keeps human work and MFA attention open while an idle agent session expires", async () => {
    let clock = new Date("2026-10-03T00:00:00Z");
    const { workspace } = await setup(() => clock);
    await workspace.execute(
      { type: "settings.update", input: { idleTimeoutMinutes: 1 } },
      human,
    );
    const manual = (await workspace.execute({ type: "session.quick" }, human))
      .data.session!;
    const waiting = await workspace.execute({ type: "session.quick" }, agent);
    await workspace.execute(
      {
        type: "session.attention",
        sessionId: waiting.data.session!.id,
        lease: waiting.data.lease,
        reason: "Complete MFA",
      },
      agent,
    );
    const idle = (await workspace.execute({ type: "session.quick" }, agent))
      .data.session!;
    clock = new Date("2026-10-03T00:02:00Z");
    const state = await workspace.getState();
    expect(
      state.sessions.find((session) => session.id === manual.id),
    ).toMatchObject({ status: "running", control: "human" });
    expect(
      state.sessions.find((session) => session.id === waiting.data.session!.id),
    ).toMatchObject({ status: "running", control: "attention" });
    expect(
      state.sessions.find((session) => session.id === idle.id)?.status,
    ).toBe("stopped");
  });
});
