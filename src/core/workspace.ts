import {
  createCipheriv,
  createDecipheriv,
  createHash,
  randomBytes,
  randomInt,
  randomUUID,
  timingSafeEqual,
} from "node:crypto";
import {
  chmod,
  mkdir,
  readFile,
  realpath,
  rename,
  rm,
  stat,
  writeFile,
} from "node:fs/promises";
import { basename, join, resolve, sep } from "node:path";
import { PROFILE_NAME_MAX_LENGTH } from "../shared/limits.ts";
import { actionSchema, commandSchema, extractInputSchema, profileNameSchema as profileName, profileSchema as profileInput, proposalTitleSchema, requestIdSchema, settingsSchema, verificationSchema } from "../shared/commands.ts";
import { retainOperationHistory, retainProposalHistory, retainSessionHistory } from "../shared/history.ts";
import { publicUrl, redactUrlCredentialsInText } from "../shared/url.ts";
import type {
  Artifact,
  BrowserAction,
  BrowserRuntime,
  Checkpoint,
  Collection,
  CollectionRecord,
  Command,
  CommandData,
  CommandResult,
  Lease,
  Operation,
  Principal,
  Profile,
  ProfileInput,
  Proposal,
  ProxyConfig,
  ResearchRecord,
  RuntimeArtifact,
  Session,
  Verification,
  WorkspaceSettings,
  WorkspaceState,
} from "../shared/types.ts";
import { Store, WorkspaceInUseError } from "./store.ts";
import {
  readCheckpoint,
  restoreCheckpoint,
  writeCheckpoint,
} from "./checkpoints.ts";

export class WorkspaceError extends Error {
  constructor(
    public readonly code: string,
    message: string,
    public readonly statusCode = 400,
    public readonly uncertain = false,
    public readonly details?: string,
  ) {
    super(message);
    this.name = "WorkspaceError";
  }
}
function generatedProfileName(name: string, suffix: string): string {
  return (
    name
      .slice(0, PROFILE_NAME_MAX_LENGTH - suffix.length)
      .replace(/[\uD800-\uDBFF]$/u, "")
      .trimEnd() + suffix
  );
}
const defaults: WorkspaceSettings = {
  maxSessions: 3,
  defaultEngine: "chromium",
  defaultInteraction: "natural",
  idleTimeoutMinutes: 15,
};
const blankMetrics = () => ({
  memoryMb: null,
  memorySource: "unavailable",
  responseBytes: 0,
  requests: 0,
  failedRequests: 0,
  actions: 0,
});
const active = (session: Session) =>
  session.status === "starting" || session.status === "running";
const reserved = (session: Session) =>
  active(session) || session.cleanupPending === true;
type CleanupGrant = { owner: string; generation: number; hash: string };
type RequestRecord = {
  proposalId?: string;
  operationId?: string;
  sessionId: string;
};
function canonical(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(canonical).join(",")}]`;
  if (value && typeof value === "object")
    return `{${Object.entries(value)
      .filter(([, v]) => v !== undefined)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([k, v]) => `${JSON.stringify(k)}:${canonical(v)}`)
      .join(",")}}`;
  return JSON.stringify(value) ?? "null";
}

export class Workspace {
  private store!: Store;
  private key!: Buffer;
  private ready = false;
  private closed = false;
  private readonly profileLocks = new Set<string>();
  private readonly queues = new Map<string, Promise<void>>();
  private readonly inputs = new Map<string, AbortController>();
  private readonly stopping = new Set<string>();
  private readonly activity = new Map<string, number>();
  private idleTimer: ReturnType<typeof setInterval> | null = null;
  private expiring: Promise<void> | null = null;
  private readonly dataDir: string;
  private readonly runtime: BrowserRuntime;
  private readonly now: () => Date;
  constructor(options: {
    dataDir: string;
    runtime: BrowserRuntime;
    now?: () => Date;
  }) {
    this.dataDir = resolve(options.dataDir);
    this.runtime = options.runtime;
    this.now = options.now ?? (() => new Date());
  }
  private date() {
    return this.now().toISOString();
  }
  private requireReady() {
    if (!this.ready || this.closed)
      throw new WorkspaceError(
        "workspace_closed",
        "The workspace is not open.",
        503,
      );
  }
  async initialize() {
    if (this.ready) return;
    await mkdir(this.dataDir, { recursive: true, mode: 0o700 });
    await chmod(this.dataDir, 0o700);
    for (const folder of ["profiles", "artifacts", "uploads", "checkpoints"])
      await mkdir(join(this.dataDir, folder), { recursive: true, mode: 0o700 });
    const keyPath = join(this.dataDir, "workspace.key");
    try {
      await writeFile(keyPath, randomBytes(32), { flag: "wx", mode: 0o600 });
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== "EEXIST") throw error;
    }
    this.key = await readFile(keyPath);
    if (this.key.length !== 32)
      throw new WorkspaceError(
        "invalid_workspace_key",
        "Workspace key is invalid; preserve the data directory and recover the original key.",
        500,
      );
    await chmod(keyPath, 0o600);
    try {
      this.store = new Store(join(this.dataDir, "workspace.sqlite"));
    } catch (error) {
      if (error instanceof WorkspaceInUseError)
        throw new WorkspaceError(
          "workspace_in_use",
          "This workspace is already open in another process. Close it or use a different data directory.",
          409,
        );
      throw error;
    }
    await chmod(join(this.dataDir, "workspace.sqlite"), 0o600);
    const disposable = new Set<string>();
    const cleanupResults = new Map<string, boolean>();
    for (const session of this.sessions())
      if (reserved(session) || session.status === "crashed") {
        try {
          await this.runtime.stop(session.id);
          cleanupResults.set(session.id, true);
        } catch {
          cleanupResults.set(session.id, false);
        }
      }
    for (const profile of this.store.list<Profile>("profile"))
      if (profile.mode === "quick") {
        const sessions = this.sessions().filter(
          (session) => session.profileId === profile.id,
        );
        if (
          sessions.length &&
          sessions.every((session) => cleanupResults.get(session.id) === true)
        ) {
          try {
            await rm(join(this.dataDir, "profiles", profile.id), {
              recursive: true,
              force: true,
            });
            disposable.add(profile.id);
          } catch {
            for (const session of sessions)
              cleanupResults.set(session.id, false);
          }
        }
      }
    this.store.transaction(() => {
      if (!this.store.get("settings", "default"))
        this.store.set("settings", "default", defaults);
      for (const session of this.sessions())
        if (cleanupResults.has(session.id)) {
          const cleaned = cleanupResults.get(session.id) === true;
          if (!cleaned) this.retainCleanupGrant(session);
          else this.store.remove("cleanup-grant", session.id);
          this.saveSession(
            {
              ...session,
              status: "crashed",
              control: "attention",
              owner: null,
              generation: session.generation + 1,
              stoppedAt: cleaned ? this.date() : null,
              cleanupPending: !cleaned,
              recording: false,
              attentionReason: cleaned
                ? "Workspace restarted. Inspect saved state before continuing."
                : "Cleanup is incomplete after restart. Retry Stop before reopening this profile.",
            },
            null,
          );
        }
      for (const id of disposable) this.store.remove("profile", id);
      for (const op of this.store.list<Operation>("operation"))
        if (op.status === "running")
          this.store.set("operation", op.id, {
            ...op,
            status: "uncertain",
            detail:
              "The workspace stopped before the outcome was recorded. Inspect before retrying.",
            completedAt: this.date(),
          });
      for (const proposal of this.store.list<Proposal>("proposal"))
        if (proposal.status === "executing")
          this.store.set("proposal", proposal.id, {
            ...proposal,
            status: "uncertain",
            error: "Interrupted before verification.",
            updatedAt: this.date(),
          });
    });
    this.ready = true;
    this.idleTimer = setInterval(() => {
      void this.expireIdle().catch(() => {});
    }, 30000);
    this.idleTimer.unref();
  }
  private seal(value: unknown) {
    const iv = randomBytes(12);
    const cipher = createCipheriv("aes-256-gcm", this.key, iv);
    const encrypted = Buffer.concat([
      cipher.update(JSON.stringify(value), "utf8"),
      cipher.final(),
    ]);
    return Buffer.concat([iv, cipher.getAuthTag(), encrypted]).toString(
      "base64",
    );
  }
  private unseal<T>(value: string): T {
    const bytes = Buffer.from(value, "base64");
    const decipher = createDecipheriv(
      "aes-256-gcm",
      this.key,
      bytes.subarray(0, 12),
    );
    decipher.setAuthTag(bytes.subarray(12, 28));
    return JSON.parse(
      Buffer.concat([
        decipher.update(bytes.subarray(28)),
        decipher.final(),
      ]).toString("utf8"),
    ) as T;
  }
  private profile(id: string) {
    const profile = this.store.get<Profile>("profile", id);
    if (!profile)
      throw new WorkspaceError("profile_not_found", "Profile not found.", 404);
    return profile;
  }
  private sessions(): Session[] {
    return this.store.db
      .prepare("SELECT data FROM sessions ORDER BY rowid DESC")
      .all()
      .map((row) => JSON.parse(String(row.data)) as Session);
  }
  private session(id: string) {
    const row = this.store.db
      .prepare("SELECT data FROM sessions WHERE id=?")
      .get(id);
    if (!row)
      throw new WorkspaceError("session_not_found", "Session not found.", 404);
    return JSON.parse(String(row.data)) as Session;
  }
  private saveSession(session: Session, hash?: string | null) {
    if (hash === undefined)
      this.store.db
        .prepare("UPDATE sessions SET profile_id=?,status=?,data=? WHERE id=?")
        .run(
          session.profileId,
          session.status,
          JSON.stringify(session),
          session.id,
        );
    else
      this.store.db
        .prepare(
          "INSERT INTO sessions(id,profile_id,status,data,lease_hash) VALUES (?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET status=excluded.status,data=excluded.data,lease_hash=excluded.lease_hash",
        )
        .run(
          session.id,
          session.profileId,
          session.status,
          JSON.stringify(session),
          hash,
        );
  }
  private settings() {
    return this.store.get<WorkspaceSettings>("settings", "default")!;
  }
  private running(id: string) {
    const session = this.session(id);
    if (
      session.status !== "running" ||
      session.cleanupPending ||
      this.stopping.has(id)
    )
      throw new WorkspaceError(
        "session_not_running",
        "The browser session is not running.",
        409,
      );
    return session;
  }
  private human(principal: Principal) {
    if (principal.kind !== "human")
      throw new WorkspaceError(
        "human_required",
        "This action requires a person.",
        403,
      );
  }
  private hash(value: string) {
    return createHash("sha256").update(value).digest("hex");
  }
  private enqueue<T>(id: string, run: () => Promise<T>): Promise<T> {
    const work = (this.queues.get(id) ?? Promise.resolve()).then(run);
    const tail = work.then(
      () => {},
      () => {},
    );
    this.queues.set(id, tail);
    void tail.then(() => {
      if (this.queues.get(id) === tail) this.queues.delete(id);
    });
    return work;
  }
  private revoke(
    id: string,
    control: Session["control"],
    owner: string | null,
    reason: string | null = null,
  ) {
    const session = this.session(id);
    const next = {
      ...session,
      control,
      owner,
      generation: session.generation + 1,
      attentionReason: reason,
    };
    this.saveSession(next, null);
    this.inputs.get(id)?.abort();
    this.activity.set(id, this.now().getTime());
    return next;
  }
  private acquire(id: string, owner: string, principal: Principal): Lease {
    if (owner !== principal.id)
      throw new WorkspaceError(
        "invalid_owner",
        "Lease owner must match the authenticated client.",
        403,
      );
    const session = this.running(id);
    if (session.control === "attention" || session.owner)
      throw new WorkspaceError(
        "control_busy",
        "This session already has a controller. Retain its lease or ask a person to release it.",
        409,
      );
    const next = this.revoke(id, principal.kind, principal.id);
    const token = randomBytes(32).toString("base64url");
    this.saveSession(next, this.hash(token));
    return {
      sessionId: id,
      owner: principal.id,
      generation: next.generation,
      token,
    };
  }
  private grant(id: string, principal: Principal, lease?: Lease): number {
    const session = this.running(id);
    if (principal.kind === "human") {
      if (session.control !== "human" || session.owner !== principal.id)
        throw new WorkspaceError(
          "control_busy",
          "Take control of this session before issuing input.",
          409,
        );
      return session.generation;
    }
    if (!lease)
      throw new WorkspaceError(
        "lease_required",
        "Acquire a session lease before issuing agent input.",
        403,
      );
    const row = this.store.db
      .prepare("SELECT lease_hash FROM sessions WHERE id=?")
      .get(id);
    const expected = String(row?.lease_hash ?? "");
    const actual =
      typeof lease.token === "string" ? this.hash(lease.token) : "";
    if (
      lease.sessionId !== id ||
      lease.owner !== principal.id ||
      lease.generation !== session.generation ||
      expected.length !== actual.length ||
      !expected ||
      !timingSafeEqual(Buffer.from(expected), Buffer.from(actual))
    )
      throw new WorkspaceError(
        "stale_lease",
        "This control lease has been revoked. Acquire a new lease.",
        409,
      );
    if (session.owner !== principal.id || session.control !== "agent")
      throw new WorkspaceError(
        "control_busy",
        "Another controller owns this session.",
        409,
      );
    return session.generation;
  }
  private retainCleanupGrant(session: Session) {
    if (
      this.store.get("cleanup-grant", session.id) ||
      session.control !== "agent" ||
      !session.owner
    )
      return;
    const row = this.store.db
      .prepare("SELECT lease_hash FROM sessions WHERE id=?")
      .get(session.id);
    if (row?.lease_hash)
      this.store.set("cleanup-grant", session.id, {
        owner: session.owner,
        generation: session.generation,
        hash: String(row.lease_hash),
      } satisfies CleanupGrant);
  }
  private stopGrant(session: Session, principal: Principal, lease?: Lease) {
    if (principal.kind === "human" || !reserved(session)) return;
    if (!session.cleanupPending && !this.stopping.has(session.id)) {
      this.grant(session.id, principal, lease);
      return;
    }
    if (!lease)
      throw new WorkspaceError(
        "lease_required",
        "Provide the original control lease to retry cleanup, or ask a person to stop the session.",
        403,
      );
    const grant = this.store.get<CleanupGrant>("cleanup-grant", session.id),
      actual = typeof lease.token === "string" ? this.hash(lease.token) : "";
    if (
      !grant ||
      lease.sessionId !== session.id ||
      lease.owner !== principal.id ||
      grant.owner !== principal.id ||
      lease.generation !== grant.generation ||
      grant.hash.length !== actual.length ||
      !timingSafeEqual(Buffer.from(grant.hash), Buffer.from(actual))
    )
      throw new WorkspaceError(
        "stale_lease",
        "This lease cannot authorize cleanup. Ask a person to retry Stop.",
        409,
      );
  }
  private cleanupFailed(id: string) {
    this.saveSession(
      {
        ...this.session(id),
        status: "crashed",
        cleanupPending: true,
        owner: null,
        control: "attention",
        stoppedAt: null,
        attentionReason:
          "Cleanup is incomplete. Retry Stop before reopening or changing this profile.",
      },
      null,
    );
  }
  private async cleanupPrevious(session: Session) {
    try {
      await this.runtime.stop(session.id);
    } catch {
      this.retainCleanupGrant(session);
      this.cleanupFailed(session.id);
      throw new WorkspaceError(
        "browser_stop_failed",
        "Previous browser cleanup is incomplete. Retry Stop before reopening this profile.",
        502,
      );
    }
  }
  private checkGeneration(
    id: string,
    principal: Principal,
    generation: number,
    lease?: Lease,
  ) {
    if (this.grant(id, principal, lease) !== generation)
      throw new WorkspaceError(
        "stale_lease",
        "Control changed before this action could run.",
        409,
      );
  }
  private validateAction(action: BrowserAction): BrowserAction {
    const parsed = actionSchema.safeParse(action);
    if (!parsed.success)
      throw new WorkspaceError("invalid_action", "Browser action is invalid.");
    const result = structuredClone(parsed.data) as BrowserAction;
    if (result.type === "navigate") this.url(result.url);
    if (result.type === "newPage" && result.url) this.url(result.url);
    return result;
  }
  private async action(
    id: string,
    action: BrowserAction,
    principal: Principal,
    lease?: Lease,
  ) {
    const validated = this.validateAction(action);
    const generation = this.grant(id, principal, lease);
    await this.enqueue(id, async () => {
      this.checkGeneration(id, principal, generation, lease);
      const controller = new AbortController();
      this.inputs.set(id, controller);
      try {
        await this.runtime.act(id, validated, controller.signal);
        if (controller.signal.aborted)
          throw new WorkspaceError(
            "action_interrupted",
            "Control changed while input was in flight. Inspect the page before retrying.",
            409,
          );
        this.activity.set(id, this.now().getTime());
      } catch (error) {
        if (controller.signal.aborted)
          throw new WorkspaceError(
            "action_interrupted",
            "Control changed while input was in flight. Inspect the page before retrying.",
            409,
            true,
          );
        const safe = this.browserError(error);
        throw new WorkspaceError(
          safe.code,
          safe.message,
          safe.statusCode,
          true,
        );
      } finally {
        if (this.inputs.get(id) === controller) this.inputs.delete(id);
      }
    });
  }
  private operation(
    id: string,
    session: Session,
    principal: Principal,
    type: string,
    summary: string,
    status: Operation["status"],
  ): Operation {
    return {
      id,
      sessionId: session.id,
      profileId: session.profileId,
      actor: principal.id,
      type,
      summary,
      status,
      detail: null,
      createdAt: this.date(),
      completedAt: null,
    };
  }
  private finishOperation(
    id: string,
    status: Operation["status"],
    detail: string | null,
  ) {
    const operation = this.store.get<Operation>("operation", id);
    if (operation)
      this.store.set("operation", id, {
        ...operation,
        status,
        detail,
        completedAt: this.date(),
      });
  }
  private requestKey(_principal: Principal, requestId?: string) {
    if (requestId === undefined) return null;
    if (!requestIdSchema.safeParse(requestId).success)
      throw new WorkspaceError(
        "invalid_request_id",
        "Request ID must contain 1–200 characters.",
      );
    return requestId;
  }
  private previousRequest(
    key: string | null,
    hash: string,
  ): RequestRecord | null {
    if (!key) return null;
    const row = this.store.db
      .prepare("SELECT hash,result FROM requests WHERE id=?")
      .get(key);
    if (!row) return null;
    if (row.hash !== hash)
      throw new WorkspaceError(
        "request_conflict",
        "This request ID was already used with a different command.",
        409,
      );
    return JSON.parse(String(row.result)) as RequestRecord;
  }
  private saveRequest(key: string | null, hash: string, result: RequestRecord) {
    if (key)
      this.store.db
        .prepare("INSERT INTO requests(id,hash,result) VALUES (?,?,?)")
        .run(key, hash, JSON.stringify(result));
  }
  private async actCommand(
    command: Extract<Command, { type: "session.act" }>,
    principal: Principal,
  ): Promise<CommandData> {
    const action = this.validateAction(command.action);
    const key = this.requestKey(principal, command.requestId);
    const hash = this.hash(
      canonical({ sessionId: command.sessionId, action, type: command.type }),
    );
    if (this.previousRequest(key, hash))
      return { session: this.session(command.sessionId) };
    this.grant(command.sessionId, principal, command.lease);
    const id = randomUUID();
    this.store.transaction(() => {
      this.store.set(
        "operation",
        id,
        this.operation(
          id,
          this.session(command.sessionId),
          principal,
          "session.act",
          `Browser ${action.type}`,
          "running",
        ),
      );
      this.saveRequest(key, hash, {
        sessionId: command.sessionId,
        operationId: id,
      });
    });
    try {
      await this.action(command.sessionId, action, principal, command.lease);
      this.finishOperation(
        id,
        "succeeded",
        "Input dispatch completed; this is not a website transaction confirmation.",
      );
    } catch (error) {
      const safe = this.browserError(error);
      this.finishOperation(
        id,
        safe.uncertain ? "uncertain" : "failed",
        safe.message,
      );
      throw safe;
    }
    return { session: this.session(command.sessionId) };
  }
  private proposal(id: string) {
    const proposal = this.store.get<Proposal>("proposal", id);
    if (!proposal)
      throw new WorkspaceError(
        "proposal_not_found",
        "Proposal not found.",
        404,
      );
    return proposal;
  }
  private verification(value: Verification): Verification {
    const result = verificationSchema.safeParse(value);
    if (!result.success)
      throw new WorkspaceError(
        "invalid_verification",
        "Verification settings are invalid.",
      );
    return structuredClone(result.data);
  }
  private publicAction(action: BrowserAction): BrowserAction {
    return action.type === "fill" || action.type === "type"
      ? { ...action, text: "[redacted]" }
      : structuredClone(action);
  }
  private async propose(
    command: Extract<Command, { type: "proposal.create" }>,
    principal: Principal,
  ): Promise<CommandData> {
    const action = this.validateAction(command.action),
      verification = this.verification(command.verification);
    const title = proposalTitleSchema.safeParse(command.title);
    if (!title.success)
      throw new WorkspaceError(
        "invalid_title",
        "Provide a short proposal title.",
      );
    const key = this.requestKey(principal, command.requestId),
      hash = this.hash(
        canonical({
          type: command.type,
          sessionId: command.sessionId,
          title: title.data,
          action,
          verification,
        }),
      );
    const previous = this.previousRequest(key, hash);
    if (previous?.proposalId)
      return { proposal: this.proposal(previous.proposalId) };
    const generation = this.grant(command.sessionId, principal, command.lease);
    const observation = await this.runtime.observe(command.sessionId);
    const draftDigest = await this.runtime.draftDigest(command.sessionId);
    this.checkGeneration(
      command.sessionId,
      principal,
      generation,
      command.lease,
    );
    const session = this.session(command.sessionId),
      id = randomUUID(),
      at = this.date();
    const proposal: Proposal = {
      id,
      sessionId: session.id,
      profileId: session.profileId,
      title: title.data,
      destination: observation.url,
      action: this.publicAction(action),
      verification,
      status: "pending",
      evidence: null,
      error: null,
      createdAt: at,
      updatedAt: at,
    };
    const duplicate = this.store.transaction(() => {
      const found = this.previousRequest(key, hash);
      if (found) return found;
      this.store.set(
        "proposal",
        id,
        proposal,
        this.seal({
          action,
          verification,
          target: {
            pageId: observation.pageId,
            revision: observation.revision,
            url: observation.url,
            draftDigest,
          },
        }),
      );
      this.store.set(
        "operation",
        id,
        this.operation(
          id,
          session,
          principal,
          "proposal.submit",
          title.data,
          "waiting",
        ),
      );
      this.saveRequest(key, hash, { sessionId: session.id, proposalId: id });
      return null;
    });
    if (duplicate?.proposalId)
      return { proposal: this.proposal(duplicate.proposalId) };
    if (
      principal.kind === "agent" &&
      this.profile(session.profileId).allowUnattendedWrites
    )
      return {
        proposal: await this.dispatchProposal(id, principal, command.lease),
      };
    return { proposal };
  }
  private async verifyResult(sessionId: string, verification: Verification) {
    if (
      !verification.selector &&
      !verification.text &&
      !verification.urlIncludes
    )
      return {
        confirmed: false,
        evidence:
          "No observable postcondition was supplied. Inspect before retrying.",
      };
    return this.runtime.verify(sessionId, verification);
  }
  private async dispatchProposal(
    id: string,
    principal: Principal,
    lease?: Lease,
  ): Promise<Proposal> {
    const proposal = this.proposal(id);
    if (proposal.status !== "pending") return proposal;
    const generation = this.grant(proposal.sessionId, principal, lease);
    const payload = this.unseal<{
      action: BrowserAction;
      verification: Verification;
      target: {
        pageId: string;
        revision: number;
        url: string;
        draftDigest: string;
      };
    }>(this.store.secret("proposal", id)!);
    this.store.transaction(() => {
      this.store.set("proposal", id, {
        ...proposal,
        status: "executing",
        updatedAt: this.date(),
      });
      const op = this.store.get<Operation>("operation", id)!;
      this.store.set("operation", id, { ...op, status: "running" });
    });
    return this.enqueue(proposal.sessionId, async () => {
      let dispatched = false;
      const controller = new AbortController();
      try {
        this.checkGeneration(proposal.sessionId, principal, generation, lease);
        const current = await this.runtime.observe(proposal.sessionId);
        if (
          !payload.target ||
          current.pageId !== payload.target.pageId ||
          current.revision !== payload.target.revision ||
          current.url !== payload.target.url
        )
          throw new WorkspaceError(
            "stale_proposal",
            "The proposal page or document changed. Prepare a new proposal after inspection.",
            409,
          );
        if (
          (await this.runtime.draftDigest(proposal.sessionId)) !==
          payload.target.draftDigest
        )
          throw new WorkspaceError(
            "draft_changed",
            "Draft inputs changed after preparation. Review the current content and prepare a new proposal.",
            409,
          );
        const before = await this.verifyResult(proposal.sessionId, {
          ...payload.verification,
          timeoutMs: 100,
        });
        if (before.confirmed)
          throw new WorkspaceError(
            "preexisting_confirmation",
            "The requested confirmation was already present before dispatch. Use a new, distinguishable receipt condition.",
            409,
          );
        this.checkGeneration(proposal.sessionId, principal, generation, lease);
        this.inputs.set(proposal.sessionId, controller);
        dispatched = true;
        await this.runtime.act(
          proposal.sessionId,
          payload.action,
          controller.signal,
        );
        if (controller.signal.aborted)
          throw new WorkspaceError(
            "action_interrupted",
            "Control changed before verification.",
            409,
          );
        const result = await this.verifyResult(
          proposal.sessionId,
          payload.verification,
        );
        this.checkGeneration(proposal.sessionId, principal, generation, lease);
        const next: Proposal = {
          ...this.proposal(id),
          status: result.confirmed ? "confirmed" : "uncertain",
          evidence: String(result.evidence).slice(0, 4000),
          error: null,
          updatedAt: this.date(),
        };
        this.store.transaction(() => {
          this.store.set("proposal", id, next);
          this.finishOperation(
            id,
            result.confirmed ? "succeeded" : "uncertain",
            result.confirmed
              ? "The requested postcondition was observed."
              : "The requested postcondition was not observed. Inspect before retrying.",
          );
        });
        this.activity.set(proposal.sessionId, this.now().getTime());
        return next;
      } catch (error) {
        const safe = this.browserError(error);
        const next: Proposal = {
          ...this.proposal(id),
          status: dispatched ? "uncertain" : "failed",
          error: dispatched
            ? "Dispatch began, but the final outcome could not be verified. Inspect before retrying."
            : safe.message,
          updatedAt: this.date(),
        };
        this.store.transaction(() => {
          this.store.set("proposal", id, next);
          this.finishOperation(
            id,
            dispatched ? "uncertain" : "failed",
            next.error,
          );
        });
        return next;
      } finally {
        if (this.inputs.get(proposal.sessionId) === controller)
          this.inputs.delete(proposal.sessionId);
      }
    });
  }
  private async verifyProposal(id: string) {
    const proposal = this.proposal(id);
    if (proposal.status === "confirmed") return proposal;
    if (proposal.status !== "uncertain")
      throw new WorkspaceError(
        "proposal_not_uncertain",
        "Only an uncertain operation can be reconciled.",
        409,
      );
    const session =
      this.sessions().find(
        (s) => s.id === proposal.sessionId && s.status === "running",
      ) ??
      this.sessions().find(
        (s) => s.profileId === proposal.profileId && s.status === "running",
      );
    if (!session)
      throw new WorkspaceError(
        "session_not_running",
        "Open this profile to inspect the operation outcome.",
        409,
      );
    const result = await this.verifyResult(session.id, proposal.verification);
    const next = {
      ...proposal,
      status: result.confirmed
        ? ("confirmed" as const)
        : ("uncertain" as const),
      evidence: String(result.evidence).slice(0, 4000),
      error: result.confirmed ? null : proposal.error,
      updatedAt: this.date(),
    };
    this.store.transaction(() => {
      this.store.set("proposal", id, next);
      if (result.confirmed)
        this.finishOperation(
          id,
          "succeeded",
          "The requested postcondition was observed during read-only reconciliation.",
        );
    });
    return next;
  }
  private collection(id: string) {
    const collection = this.store.get<Collection>("collection", id);
    if (!collection)
      throw new WorkspaceError(
        "collection_not_found",
        "Collection not found.",
        404,
      );
    return this.normalizeCollection(collection);
  }
  private collectionQuery(records: CollectionRecord[], initialQuery: string): string | null {
    const queries = new Set(records.map(record => record.query));
    return queries.size === 0 ? initialQuery : queries.size === 1 ? [...queries][0]! : null;
  }
  private normalizeCollection(collection: Collection): Collection {
    const records = collection.records.map(record => ({
      ...record,
      sourceUrl: publicUrl(record.sourceUrl),
      href: record.href === null ? null : publicUrl(record.href),
      query: typeof record.query === "string" ? record.query : null,
    }));
    const unknownCount = this.collectionQuery(records, collection.query) === null;
    return {
      ...collection,
      records,
      expectedCount: unknownCount ? null : collection.expectedCount,
      terminationReason: unknownCount && collection.expectedCount !== null
        ? collection.terminationReason + " Expected count is unavailable for mixed or unrecorded capture queries."
        : collection.terminationReason,
    };
  }
  private async extract(
    command: Extract<Command, { type: "session.extract" }>,
  ): Promise<Collection> {
    const session = this.running(command.sessionId);
    const parsed = extractInputSchema.safeParse(command.input);
    if (!parsed.success)
      throw new WorkspaceError(
        "invalid_extraction",
        "Collection settings are invalid.",
      );
    const input = parsed.data;
    if (
      input.collectionId &&
      this.collection(input.collectionId).profileId !== session.profileId
    )
      throw new WorkspaceError(
        "collection_profile_mismatch",
        "Append records using the collection’s profile.",
        409,
      );
    const records = await this.runtime.extract(session.id, {
      ...input,
      limit: input.limit ?? 200,
    });
    this.activity.set(session.id, this.now().getTime());
    return this.store.transaction(() => {
      const previous = input.collectionId
        ? this.collection(input.collectionId)
        : null;
      const query = input.query ?? input.selector ?? "Visible page content";
      // Preserve every historical row and its ID, even when URL redaction makes
      // old identities coincide. Deduplication only filters incoming records.
      const retained = [...(previous?.records ?? [])];
      const seen = new Set(retained.map(record => this.recordKey(record)));
      for (const record of records.slice(0, input.limit ?? 200)) {
        if (!record.text && !record.href) continue;
        const captured: CollectionRecord = {
          ...record,
          sourceUrl: publicUrl(record.sourceUrl),
          href: record.href === null ? null : publicUrl(record.href),
          capturedAt: record.capturedAt || this.date(),
          query,
        };
        const key = this.recordKey(captured);
        if (!seen.has(key)) {
          seen.add(key);
          retained.push({ ...captured, id: key });
        }
      }
      const scope = this.collectionQuery(retained, previous?.query ?? query);
      const previousScope = previous ? this.collectionQuery(previous.records, previous.query) : null;
      const expectedCount = scope !== null && scope === query && input.expectedCount !== undefined
        ? input.expectedCount
        : scope !== null && scope === previousScope ? previous?.expectedCount ?? null : null;
      const countExplanation = input.expectedCount !== undefined && scope !== query
        ? " Supplied expected count was not applied because it does not cover the saved records' query context."
        : scope === null ? " Expected count is unavailable for mixed or unrecorded capture queries." : "";
      const at = this.date();
      const collection: Collection = {
        id: previous?.id ?? randomUUID(),
        name: previous?.name ?? input.name ?? "Visible research",
        profileId: session.profileId,
        query:
          previous?.query ??
          input.query ??
          input.selector ??
          "Visible page content",
        records: retained,
        completeness: "partial",
        terminationReason:
          "Visible matching content only. Pagination and hidden records were not traversed." + countExplanation,
        expectedCount,
        createdAt: previous?.createdAt ?? at,
        updatedAt: at,
      };
      this.store.set("collection", collection.id, collection);
      return collection;
    });
  }
  private recordKey(record: ResearchRecord) {
    return this.hash(
      canonical({
        text: record.text,
        href: record.href,
        sourceUrl: record.sourceUrl,
        parentId: record.parentId ?? null,
      }),
    );
  }
  private async saveArtifact(
    name: string,
    kind: Artifact["kind"],
    profileId: string | null,
    mimeType: string,
    bytes: Buffer,
  ): Promise<Artifact> {
    const id = randomUUID(),
      path = join(this.dataDir, "artifacts", id);
    await writeFile(path, bytes, { mode: 0o600, flag: "wx" });
    const artifact: Artifact = {
      id,
      name: basename(name),
      kind,
      profileId,
      mimeType,
      bytes: bytes.length,
      createdAt: this.date(),
    };
    this.store.transaction(() => {
      this.store.set("artifact", id, artifact);
      this.store.set("artifact-path", id, path);
    });
    return artifact;
  }
  private async runtimeArtifact(
    source: RuntimeArtifact,
    profileId: string,
  ): Promise<Artifact> {
    const path = await realpath(source.path),
      root = await realpath(join(this.dataDir, "artifacts"));
    if (!path.startsWith(root + sep))
      throw new WorkspaceError(
        "invalid_artifact",
        "The browser returned an artifact outside its private directory.",
        500,
      );
    const info = await stat(path);
    if (!info.isFile())
      throw new WorkspaceError(
        "invalid_artifact",
        "The browser artifact is not a file.",
        500,
      );
    await chmod(path, 0o600);
    const id = randomUUID(),
      artifact: Artifact = {
        id,
        name: basename(source.name),
        kind: "recording",
        profileId,
        mimeType: source.mimeType,
        bytes: info.size,
        createdAt: this.date(),
      };
    this.store.transaction(() => {
      this.store.set("artifact", id, artifact);
      this.store.set("artifact-path", id, path);
    });
    return artifact;
  }
  private async exportCollection(
    id: string,
    format: "json" | "csv" | "markdown",
  ) {
    const collection = this.collection(id);
    let content: string, mime: string, extension: string;
    if (format === "json") {
      content = JSON.stringify(collection, null, 2);
      mime = "application/json";
      extension = "json";
    } else if (format === "csv") {
      const cell = (value: unknown) => {
        let text = String(value ?? "");
        if (/^[\s\u0000]*[=+@-]/u.test(text) || /^[\t\r\n]/.test(text))
          text = "'" + text;
        return '"' + text.replaceAll('"', '""') + '"';
      };
      const headers = [
        "text",
        "href",
        "sourceUrl",
        "capturedAt",
        "parentId",
        "query",
        "queryRecorded",
        "completeness",
        "boundary",
      ];
      content =
        "\uFEFF" +
        [
          headers.map(cell).join(","),
          ...collection.records.map((r) =>
            [
              r.text,
              r.href,
              r.sourceUrl,
              r.capturedAt,
              r.parentId,
              r.query,
              r.query !== null,
              collection.completeness,
              collection.terminationReason,
            ]
              .map(cell)
              .join(","),
          ),
        ].join("\r\n");
      mime = "text/csv; charset=utf-8";
      extension = "csv";
    } else if (format === "markdown") {
      const escape = (text: string) =>
        text
          .replace(/([\\`*_{}\[\]()#+.!|>])/g, "\\$1")
          .replaceAll("<", "&lt;");
      content =
        `# ${escape(collection.name)}\n\nInitial query: ${escape(collection.query)}\n\nCoverage: ${collection.completeness}. ${collection.terminationReason}\n\n` +
        collection.records
          .map(
            (r) =>
              `- ${escape(r.text)}\n  Source: ${escape(r.sourceUrl)}\n  Captured: ${r.capturedAt}\n  Query: ${r.query === null ? "Not recorded (legacy)" : escape(r.query)}${r.href ? `\n  Link: ${escape(r.href)}` : ""}`,
          )
          .join("\n\n");
      mime = "text/markdown; charset=utf-8";
      extension = "md";
    } else
      throw new WorkspaceError(
        "invalid_export",
        "Choose JSON, CSV, or Markdown.",
      );
    return this.saveArtifact(
      `${collection.name.replace(/[^\p{L}\p{N}_-]/gu, "_").slice(0, 80)}.${extension}`,
      format,
      collection.profileId,
      mime,
      Buffer.from(content, "utf8"),
    );
  }
  private async checkpoint(profileId: string): Promise<Checkpoint> {
    this.inactive(profileId);
    this.profileLocks.add(profileId);
    const id = randomUUID(),
      temporary = join(this.dataDir, "checkpoints", `.${id}.tmp`),
      destination = join(this.dataDir, "checkpoints", id);
    try {
      const profile = this.profile(profileId);
      for (const session of this.sessions().filter(
        (s) => s.profileId === profileId && s.status === "crashed",
      ))
        await this.cleanupPrevious(session);
      await mkdir(temporary, { mode: 0o700 });
      const createdAt = this.date();
      const coverage = [
        "Profile identity and proxy configuration (proxy secret encrypted with this workspace key)",
        "Files in the stopped browser user-data directory; SHA-256 per file",
        "Cookies and origin storage present in those files; website acceptance is not guaranteed",
      ];
      const exclusions = [
        "Live JavaScript heap and in-flight requests",
        "Transient Chromium Singleton locks and DevTools port file",
        "OS keychain, hardware-bound credentials and cross-OS login portability",
        "External extension files and downloaded files outside the profile directory",
      ];
      const saved = await writeCheckpoint(
        join(this.dataDir, "profiles", profileId),
        temporary,
        {
          profile,
          encryptedProxy: this.store.secret("profile", profileId),
          createdAt,
          platform: process.platform,
          architecture: process.arch,
          engineVersion:
            this.sessions().find((s) => s.profileId === profileId)
              ?.engineVersion ?? null,
          coverage,
          exclusions,
        },
      );
      await rename(temporary, destination);
      const checkpoint: Checkpoint = {
        id,
        profileId,
        profileName: profile.name,
        engine: profile.engine,
        createdAt,
        bytes: saved.bytes,
        integrity: saved.integrity,
        coverage,
        exclusions,
      };
      this.store.set("checkpoint", id, checkpoint);
      return checkpoint;
    } catch (error) {
      await rm(temporary, { recursive: true, force: true });
      if (!this.store.get("checkpoint", id))
        await rm(destination, { recursive: true, force: true });
      if (error instanceof WorkspaceError) throw error;
      throw new WorkspaceError(
        "checkpoint_failed",
        "Checkpoint could not be verified. The original profile was preserved.",
        409,
      );
    } finally {
      this.profileLocks.delete(profileId);
    }
  }
  private async restore(id: string, name?: string): Promise<Profile> {
    if (name !== undefined && !profileName.safeParse(name).success)
      throw new WorkspaceError(
        "validation_error",
        `Profile names must contain 1–${PROFILE_NAME_MAX_LENGTH} characters.`,
      );
    const checkpoint = this.store.get<Checkpoint>("checkpoint", id);
    if (!checkpoint)
      throw new WorkspaceError(
        "checkpoint_not_found",
        "Checkpoint not found.",
        404,
      );
    const source = join(this.dataDir, "checkpoints", id),
      profileId = randomUUID(),
      temporary = join(this.dataDir, "profiles", `.${profileId}.restore`),
      destination = join(this.dataDir, "profiles", profileId);
    let renamed = false;
    try {
      const manifest = await readCheckpoint(source, checkpoint.integrity);
      const selectedName =
        name ?? generatedProfileName(manifest.profile.name, " restored");
      const parsed = profileInput.safeParse({
        ...this.profileConfig(manifest.profile),
        name: selectedName,
        allowUnattendedWrites: false,
      });
      if (!parsed.success) throw new Error("Invalid profile configuration.");
      const proxy = manifest.encryptedProxy
        ? this.normalizeProxy(this.unseal<ProxyConfig>(manifest.encryptedProxy))
        : null;
      await restoreCheckpoint(source, temporary, manifest);
      await rename(temporary, destination);
      renamed = true;
      const at = this.date(),
        profile: Profile = {
          ...manifest.profile,
          id: profileId,
          name: parsed.data.name,
          mode: "persistent",
          allowUnattendedWrites: false,
          proxy: proxy
            ? { server: proxy.server, hasPassword: Boolean(proxy.password) }
            : null,
          createdAt: at,
          updatedAt: at,
          lastUsedAt: null,
        };
      this.store.set(
        "profile",
        profileId,
        profile,
        proxy ? this.seal(proxy) : null,
      );
      return profile;
    } catch {
      await rm(temporary, { recursive: true, force: true });
      if (renamed && !this.store.get("profile", profileId))
        await rm(destination, { recursive: true, force: true });
      throw new WorkspaceError(
        "checkpoint_corrupt",
        "Checkpoint could not be restored or verified. Existing profiles and checkpoints were preserved.",
        409,
      );
    }
  }
  private browserError(error: unknown) {
    if (error instanceof WorkspaceError) return error;
    const code = (error as { code?: unknown })?.code;
    return new WorkspaceError(
      typeof code === "string" && /^[a-z_]{1,80}$/i.test(code)
        ? code
        : "browser_operation_failed",
      "Browser operation failed. Inspect the current page and configuration.",
      502,
    );
  }
  /** Public DTOs are copies: private navigation and approval payloads stay intact. */
  private publicProjection<T>(value: T): T {
    const urls = new Set(["url", "href", "sourceUrl", "destination", "startUrl", "server"]);
    const diagnostics = new Set(["urlIncludes", "error", "evidence", "detail", "details", "summary", "attentionReason"]);
    const project = (item: unknown, field = ""): unknown => {
      if (typeof item === "string") {
        if (urls.has(field)) return publicUrl(item);
        if (diagnostics.has(field)) return redactUrlCredentialsInText(item);
        return item;
      }
      if (Array.isArray(item)) return item.map(child => project(child, field));
      if (item && typeof item === "object") return Object.fromEntries(Object.entries(item).map(([key, child]) => [key, project(child, key)]));
      return item;
    };
    return project(value) as T;
  }
  private proxy(profileId: string) {
    const secret = this.store.secret("profile", profileId);
    return secret ? this.unseal<ProxyConfig>(secret) : null;
  }
  private inactive(profileId: string) {
    this.profile(profileId);
    if (
      this.profileLocks.has(profileId) ||
      this.sessions().some((s) => s.profileId === profileId && reserved(s))
    )
      throw new WorkspaceError(
        "profile_busy",
        "Stop this profile before changing, copying, deleting, or checkpointing it.",
        409,
      );
  }
  private profileConfig(profile: Profile): ProfileInput {
    return {
      name: profile.name,
      notes: profile.notes,
      tags: profile.tags,
      color: profile.color,
      engine: profile.engine,
      mode: profile.mode,
      locale: profile.locale,
      timezone: profile.timezone,
      viewport: profile.viewport,
      seed: profile.seed,
      interaction: profile.interaction,
      startUrl: profile.startUrl,
      allowUnattendedWrites: profile.allowUnattendedWrites,
    };
  }
  private url(value: string) {
    try {
      const url = new URL(value);
      if (
        !["http:", "https:", "about:"].includes(url.protocol) ||
        (url.protocol === "about:" && value !== "about:blank") ||
        url.username ||
        url.password
      )
        throw new Error();
      return value;
    } catch {
      throw new WorkspaceError(
        "invalid_url",
        "Use an HTTP(S) address or about:blank without embedded credentials.",
      );
    }
  }
  private normalizeProxy(
    value: ProxyConfig | null | undefined,
  ): ProxyConfig | null {
    if (!value) return null;
    try {
      const url = new URL(value.server);
      if (
        !["http:", "https:", "socks5:"].includes(url.protocol) ||
        !url.hostname ||
        (url.pathname && url.pathname !== "/") ||
        url.search ||
        url.hash
      )
        throw new Error();
      const username =
        value.username ??
        (url.username ? decodeURIComponent(url.username) : undefined);
      const password =
        value.password ??
        (url.password ? decodeURIComponent(url.password) : undefined);
      url.username = "";
      url.password = "";
      return {
        server: `${url.protocol}//${url.host}`,
        ...(username ? { username } : {}),
        ...(password ? { password } : {}),
      };
    } catch {
      throw new WorkspaceError(
        "invalid_proxy",
        "Use an HTTP, HTTPS, or SOCKS5 proxy host and port.",
      );
    }
  }
  private async createProfile(
    input: ProfileInput,
    principal: Principal,
  ): Promise<Profile> {
    const parsed = profileInput.safeParse(input);
    if (!parsed.success)
      throw new WorkspaceError(
        "validation_error",
        "Profile settings are invalid.",
      );
    const p = parsed.data;
    if (p.allowUnattendedWrites && principal.kind !== "human")
      throw new WorkspaceError(
        "human_required",
        "Only a person can enable unattended declared writes.",
        403,
      );
    try {
      Intl.getCanonicalLocales(p.locale ?? "en-US");
      new Intl.DateTimeFormat("en", { timeZone: p.timezone ?? "UTC" });
    } catch {
      throw new WorkspaceError(
        "invalid_locale",
        "Locale or timezone is invalid.",
      );
    }
    const proxy = this.normalizeProxy(p.proxy);
    const at = this.date();
    const settings = this.settings();
    const profile: Profile = {
      id: randomUUID(),
      name: p.name,
      notes: p.notes ?? "",
      tags: [...new Set(p.tags ?? [])],
      color: p.color ?? "#4f8a70",
      engine: p.engine ?? settings.defaultEngine,
      mode: p.mode ?? "persistent",
      locale: p.locale ?? "en-US",
      timezone: p.timezone ?? "UTC",
      viewport: p.viewport ?? { width: 1365, height: 900 },
      seed: p.seed ?? randomInt(1, 2147483647),
      interaction: p.interaction ?? settings.defaultInteraction,
      proxy: proxy
        ? { server: proxy.server, hasPassword: Boolean(proxy.password) }
        : null,
      startUrl: this.url(p.startUrl ?? "about:blank"),
      allowUnattendedWrites: p.allowUnattendedWrites ?? false,
      createdAt: at,
      updatedAt: at,
      lastUsedAt: null,
    };
    await mkdir(join(this.dataDir, "profiles", profile.id), { mode: 0o700 });
    this.store.set(
      "profile",
      profile.id,
      profile,
      proxy ? this.seal(proxy) : null,
    );
    return profile;
  }
  private updateProfile(
    id: string,
    input: Partial<ProfileInput>,
    principal: Principal,
  ): Profile {
    this.inactive(id);
    const previous = this.profile(id);
    const parsed = profileInput.partial().safeParse(input);
    if (!parsed.success)
      throw new WorkspaceError(
        "validation_error",
        "Profile settings are invalid.",
      );
    if (input.allowUnattendedWrites !== undefined && principal.kind !== "human")
      throw new WorkspaceError(
        "human_required",
        "Only a person can change unattended write policy.",
        403,
      );
    const merged = {
      ...this.profileConfig(previous),
      ...Object.fromEntries(
        Object.entries(parsed.data).filter(([, value]) => value !== undefined),
      ),
    };
    try {
      Intl.getCanonicalLocales(merged.locale!);
      new Intl.DateTimeFormat("en", { timeZone: merged.timezone });
    } catch {
      throw new WorkspaceError(
        "invalid_locale",
        "Locale or timezone is invalid.",
      );
    }
    const oldProxy = this.proxy(id);
    let nextProxy = oldProxy;
    if (input.proxy !== undefined) {
      nextProxy = this.normalizeProxy(input.proxy);
      if (nextProxy && oldProxy?.server === nextProxy.server) {
        nextProxy.username ??= oldProxy.username;
        nextProxy.password ??= oldProxy.password;
      }
    }
    const profile: Profile = {
      ...previous,
      ...merged,
      tags: [...new Set(merged.tags)],
      startUrl: this.url(merged.startUrl!),
      proxy: nextProxy
        ? { server: nextProxy.server, hasPassword: Boolean(nextProxy.password) }
        : null,
      updatedAt: this.date(),
    } as Profile;
    this.store.set(
      "profile",
      id,
      profile,
      nextProxy ? this.seal(nextProxy) : null,
    );
    return profile;
  }
  private async duplicateProfile(id: string, principal: Principal) {
    this.inactive(id);
    const previous = this.profile(id);
    let seed = randomInt(1, 2147483647);
    while (seed === previous.seed) seed = randomInt(1, 2147483647);
    return this.createProfile(
      {
        ...this.profileConfig(previous),
        name: generatedProfileName(previous.name, " copy"),
        seed,
        allowUnattendedWrites: false,
        proxy: this.proxy(id),
      },
      principal,
    );
  }
  private async deleteProfile(id: string) {
    this.inactive(id);
    this.profileLocks.add(id);
    try {
      for (const session of this.sessions().filter(
        (s) => s.profileId === id && s.status === "crashed",
      ))
        await this.cleanupPrevious(session);
      await rm(join(this.dataDir, "profiles", id), {
        recursive: true,
        force: true,
      });
      this.store.remove("profile", id);
    } finally {
      this.profileLocks.delete(id);
    }
  }
  private async start(
    profileId: string,
    principal: Principal,
    headless = false,
  ): Promise<CommandData> {
    const profile = this.profile(profileId);
    const session: Session = {
      id: randomUUID(),
      profileId,
      engine: profile.engine,
      engineVersion: "",
      status: "starting",
      control: principal.kind,
      owner: principal.id,
      generation: 1,
      activePageId: null,
      pages: [],
      startedAt: this.date(),
      stoppedAt: null,
      attentionReason: null,
      metrics: blankMetrics(),
      recording: false,
    };
    const lease: Lease = {
      sessionId: session.id,
      owner: principal.id,
      generation: 1,
      token: randomBytes(32).toString("base64url"),
    };
    this.store.transaction(() => {
      this.inactive(profileId);
      if (
        this.sessions().filter(reserved).length >= this.settings().maxSessions
      )
        throw new WorkspaceError(
          "capacity_exceeded",
          "Stop a session before starting another.",
          409,
        );
      this.saveSession(
        session,
        principal.kind === "agent" ? this.hash(lease.token) : null,
      );
    });
    try {
      return await this.enqueue(session.id, async () => {
        for (const previous of this.sessions().filter(
          (s) => s.profileId === profileId && s.status === "crashed",
        ))
          await this.cleanupPrevious(previous);
        const status = (await this.runtime.engines()).find(
          (e) => e.id === profile.engine,
        );
        if (!status?.available)
          throw new WorkspaceError(
            "engine_unavailable",
            status?.reason ?? "The selected browser engine is unavailable.",
            503,
          );
        const info = await this.runtime.launch({
          sessionId: session.id,
          profile,
          proxy: this.proxy(profileId),
          dataDir: join(this.dataDir, "profiles", profileId),
          headless,
          artifactDir: join(this.dataDir, "artifacts"),
          uploadDir: join(this.dataDir, "uploads"),
        });
        const running: Session = {
          ...this.session(session.id),
          ...info,
          engineVersion: info.version,
          status: "running",
        };
        this.saveSession(running);
        this.store.set("profile", profile.id, {
          ...profile,
          lastUsedAt: this.date(),
        });
        this.activity.set(session.id, this.now().getTime());
        return {
          session: running,
          ...(principal.kind === "agent" &&
          running.generation === lease.generation &&
          running.owner === principal.id
            ? { lease }
            : {}),
        };
      });
    } catch (error) {
      await this.enqueue(session.id, async () => {
        const current = this.session(session.id);
        if (current.status === "stopped" && !current.cleanupPending) return;
        this.retainCleanupGrant(current);
        let cleaned = false;
        try {
          await this.runtime.stop(session.id);
          cleaned = true;
        } catch {
          /* Keep an acknowledged cleanup reservation. */
        }
        this.saveSession(
          {
            ...this.session(session.id),
            status: "crashed",
            control: "attention",
            owner: null,
            generation: this.session(session.id).generation + 1,
            cleanupPending: !cleaned,
            stoppedAt: cleaned ? this.date() : null,
            attentionReason: cleaned
              ? "Browser launch failed. Check engine and proxy configuration."
              : "Launch failed and cleanup is incomplete. Retry Stop before reopening this profile.",
          },
          null,
        );
        if (cleaned) this.store.remove("cleanup-grant", session.id);
      });
      throw this.browserError(error);
    }
  }
  private async stop(id: string): Promise<Session> {
    const session = this.session(id);
    if (!reserved(session)) return session;
    if (this.stopping.has(id)) {
      await this.queues.get(id);
      return this.session(id);
    }
    this.stopping.add(id);
    this.store.transaction(() => {
      this.retainCleanupGrant(session);
      const next = this.revoke(
        id,
        "attention",
        null,
        "Stopping browser; waiting for cleanup.",
      );
      this.saveSession(
        { ...next, cleanupPending: true, stoppedAt: null },
        null,
      );
    });
    return this.enqueue(id, async () => {
      try {
        const artifacts = await this.runtime.stop(id);
        for (const artifact of artifacts) {
          try {
            await this.runtimeArtifact(artifact, session.profileId);
          } catch {
            const operation = this.operation(
              randomUUID(),
              session,
              { kind: "human", id: "workspace" },
              "artifact.capture",
              "Recording could not be retained",
              "failed",
            );
            this.store.set("operation", operation.id, {
              ...operation,
              completedAt: this.date(),
            });
          }
        }
        const profile = this.store.get<Profile>("profile", session.profileId);
        if (profile?.mode === "quick") {
          await rm(join(this.dataDir, "profiles", profile.id), {
            recursive: true,
            force: true,
          });
          this.store.remove("profile", profile.id);
        }
        const stopped: Session = {
          ...this.session(id),
          status: "stopped",
          cleanupPending: false,
          owner: null,
          stoppedAt: this.date(),
          recording: false,
          attentionReason: null,
        };
        this.store.transaction(() => {
          this.saveSession(stopped, null);
          this.store.remove("cleanup-grant", id);
        });
        return stopped;
      } catch {
        this.cleanupFailed(id);
        throw new WorkspaceError(
          "browser_stop_failed",
          "Cleanup did not complete. Retry Stop before reopening this profile.",
          502,
        );
      } finally {
        this.stopping.delete(id);
        this.activity.delete(id);
      }
    });
  }
  private async expireIdle(): Promise<void> {
    if (this.closed || !this.ready) return;
    if (this.expiring) return this.expiring;
    if (this.settings().idleTimeoutMinutes === 0) return;
    const work = (async () => {
      const cutoff =
        this.now().getTime() - this.settings().idleTimeoutMinutes * 60000;
      // Native human input and MFA are outside our mediated activity clock.
      // Expire only agent-owned or explicitly released-to-agent sessions;
      // human control and attention must remain open until explicitly stopped.
      for (const session of this.sessions())
        if (
          session.status === "running" &&
          session.control === "agent" &&
          !this.queues.has(session.id) &&
          !this.stopping.has(session.id) &&
          (this.activity.get(session.id) ?? Date.parse(session.startedAt)) <=
            cutoff
        ) {
          try {
            await this.stop(session.id);
          } catch {
            /* stop failure is recorded on the session */
          }
        }
    })();
    this.expiring = work;
    try {
      await work;
    } finally {
      if (this.expiring === work) this.expiring = null;
    }
  }
  private async lostSession(id: string) {
    const current = this.session(id);
    if (!active(current) || this.stopping.has(id)) return;
    this.profileLocks.add(current.profileId);
    this.store.transaction(() => {
      this.retainCleanupGrant(current);
      const next = this.revoke(
        id,
        "attention",
        null,
        "The browser closed outside the workspace. Inspect saved state before continuing.",
      );
      this.saveSession(
        {
          ...next,
          status: "crashed",
          recording: false,
          stoppedAt: null,
          cleanupPending: true,
        },
        null,
      );
      for (const operation of this.store.list<Operation>("operation"))
        if (operation.sessionId === id && operation.status === "running")
          this.finishOperation(
            operation.id,
            "uncertain",
            "Browser closed before the outcome could be verified.",
          );
      for (const proposal of this.store.list<Proposal>("proposal"))
        if (proposal.sessionId === id && proposal.status === "executing")
          this.store.set("proposal", proposal.id, {
            ...proposal,
            status: "uncertain",
            error: "Browser closed before verification.",
            updatedAt: this.date(),
          });
    });
    try {
      await this.enqueue(id, () => this.runtime.stop(id));
      const profile = this.store.get<Profile>("profile", current.profileId);
      if (profile?.mode === "quick") {
        await rm(join(this.dataDir, "profiles", profile.id), {
          recursive: true,
          force: true,
        });
        this.store.remove("profile", profile.id);
      }
      this.store.transaction(() => {
        this.saveSession(
          {
            ...this.session(id),
            cleanupPending: false,
            stoppedAt: this.date(),
          },
          null,
        );
        this.store.remove("cleanup-grant", id);
      });
    } catch {
      this.cleanupFailed(id);
    } finally {
      this.profileLocks.delete(current.profileId);
      this.activity.delete(id);
    }
  }
  async getState(): Promise<WorkspaceState> {
    this.requireReady();
    await this.expireIdle();
    for (const session of this.sessions())
      if (session.status === "running") {
        try {
          const info = await this.runtime.info(session.id);
          const current = this.session(session.id);
          if (current.status === "running")
            this.saveSession({
              ...current,
              ...info,
              engineVersion: info.version,
            });
        } catch (error) {
          const code = String(
            (error as { code?: unknown })?.code ?? "",
          ).toLowerCase();
          if (code === "session_closed" || code === "session_not_found")
            await this.lostSession(
              session.id,
            ); /* Other failures preserve the last measured values. */
        }
      }
    return this.publicProjection({
      profiles: this.store.list<Profile>("profile"),
      sessions: retainSessionHistory(this.sessions(), 100),
      collections: this.store.list<Collection>("collection").map(collection => this.normalizeCollection(collection)),
      proposals: retainProposalHistory(this.store.list<Proposal>("proposal"), 200),
      operations: retainOperationHistory(this.store.list<Operation>("operation"), 300),
      artifacts: this.store.list<Artifact>("artifact"),
      checkpoints: this.store.list<Checkpoint>("checkpoint"),
      engines: await this.runtime.engines(),
      settings: this.settings(),
      version: "0.1.0",
    });
  }
  async execute(
    command: Command,
    principal: Principal,
  ): Promise<CommandResult> {
    this.requireReady();
    const validated = commandSchema.safeParse(command);
    if (!validated.success) {
      const field = validated.error.issues[0]?.path[0];
      const code = field === "action" ? "invalid_action"
        : field === "verification" ? "invalid_verification"
        : field === "requestId" ? "invalid_request_id"
        : field === "title" ? "invalid_title"
        : command?.type === "session.extract" && field === "input" ? "invalid_extraction"
        : field === "type" ? "unsupported_command" : "validation_error";
      const details = [...new Set(validated.error.issues.map(issue =>
        issue.path.join(".") || "command",
      ))].join(", ").slice(0, 1600);
      throw new WorkspaceError(code, "Command settings are invalid.", 400, false, details);
    }
    command = validated.data;
    let data: CommandData;
    switch (command.type) {
      case "profile.create":
        data = { profile: await this.createProfile(command.input, principal) };
        break;
      case "profile.update":
        data = {
          profile: this.updateProfile(
            command.profileId,
            command.input,
            principal,
          ),
        };
        break;
      case "profile.duplicate":
        data = {
          profile: await this.duplicateProfile(command.profileId, principal),
        };
        break;
      case "profile.delete":
        await this.deleteProfile(command.profileId);
        data = {};
        break;
      case "session.start":
        data = await this.start(command.profileId, principal, command.headless);
        break;
      case "session.quick": {
        const profile = await this.createProfile(
          {
            name: "Quick session",
            mode: "quick",
            engine: command.engine,
            startUrl: command.url ?? "about:blank",
          },
          principal,
        );
        try {
          data = await this.start(profile.id, principal);
        } catch (error) {
          if (
            this.store.get("profile", profile.id) &&
            !this.sessions().some(
              (session) =>
                session.profileId === profile.id && reserved(session),
            )
          )
            await this.deleteProfile(profile.id);
          throw error;
        }
        break;
      }
      case "session.stop": {
        const session = this.session(command.sessionId);
        this.stopGrant(session, principal, command.lease);
        data = { session: await this.stop(command.sessionId) };
        break;
      }
      case "session.acquire":
        data = {
          lease: this.acquire(command.sessionId, command.owner, principal),
          session: this.session(command.sessionId),
        };
        break;
      case "session.takeover":
        this.human(principal);
        this.running(command.sessionId);
        this.revoke(command.sessionId, "human", principal.id);
        await this.queues.get(command.sessionId);
        data = { session: this.session(command.sessionId) };
        break;
      case "session.release": {
        const session = this.running(command.sessionId);
        if (principal.kind === "agent") {
          if (!session.owner) {
            data = { session };
            break;
          }
          this.grant(command.sessionId, principal, command.lease);
        }
        this.revoke(command.sessionId, "agent", null);
        await this.queues.get(command.sessionId);
        data = { session: this.session(command.sessionId) };
        break;
      }
      case "session.attention": {
        this.running(command.sessionId);
        if (principal.kind === "agent")
          this.grant(command.sessionId, principal, command.lease);
        this.revoke(
          command.sessionId,
          "attention",
          null,
          String(command.reason).slice(0, 500),
        );
        await this.queues.get(command.sessionId);
        data = { session: this.session(command.sessionId) };
        break;
      }
      case "session.resume":
        this.human(principal);
        this.running(command.sessionId);
        this.revoke(command.sessionId, "human", principal.id);
        await this.queues.get(command.sessionId);
        data = { session: this.session(command.sessionId) };
        break;
      case "session.observe":
        this.running(command.sessionId);
        data = {
          observation: await this.runtime.observe(
            command.sessionId,
            command.pageId,
          ),
        };
        this.activity.set(command.sessionId, this.now().getTime());
        break;
      case "session.act":
        data = await this.actCommand(command, principal);
        break;
      case "session.extract":
        data = { collection: await this.extract(command) };
        break;
      case "session.screenshot": {
        const session = this.running(command.sessionId);
        data = {
          artifact: await this.saveArtifact(
            "screenshot.png",
            "screenshot",
            session.profileId,
            "image/png",
            await this.runtime.screenshot(session.id),
          ),
        };
        break;
      }
      case "session.record": {
        this.human(principal);
        const session = this.running(command.sessionId),
          generation = this.grant(session.id, principal);
        data = await this.enqueue(session.id, async () => {
          this.checkGeneration(session.id, principal, generation);
          const result = await this.runtime.record(session.id, command.enabled);
          return result
            ? {
                artifact: await this.runtimeArtifact(result, session.profileId),
              }
            : { session: this.session(session.id) };
        });
        break;
      }
      case "proposal.create":
        data = await this.propose(command, principal);
        break;
      case "proposal.approve":
        this.human(principal);
        data = {
          proposal: await this.dispatchProposal(command.proposalId, principal),
        };
        break;
      case "proposal.reject": {
        this.human(principal);
        const proposal = this.proposal(command.proposalId);
        if (proposal.status !== "pending" && proposal.status !== "rejected")
          throw new WorkspaceError(
            "proposal_not_pending",
            "Only a pending proposal can be rejected.",
            409,
          );
        const next: Proposal = {
          ...proposal,
          status: "rejected",
          updatedAt: this.date(),
        };
        this.store.transaction(() => {
          this.store.set("proposal", proposal.id, next);
          this.finishOperation(
            proposal.id,
            "failed",
            "Proposal rejected before dispatch.",
          );
        });
        data = { proposal: next };
        break;
      }
      case "proposal.verify":
        data = { proposal: await this.verifyProposal(command.proposalId) };
        break;
      case "collection.export":
        data = {
          artifact: await this.exportCollection(
            command.collectionId,
            command.format,
          ),
        };
        break;
      case "collection.delete":
        this.collection(command.collectionId);
        this.store.remove("collection", command.collectionId);
        data = {};
        break;
      case "checkpoint.create":
        data = { checkpoint: await this.checkpoint(command.profileId) };
        break;
      case "checkpoint.restore":
        data = {
          profile: await this.restore(command.checkpointId, command.name),
        };
        break;
      case "settings.update": {
        this.human(principal);
        const parsed = settingsSchema.safeParse(command.input);
        if (!parsed.success)
          throw new WorkspaceError(
            "validation_error",
            "Workspace settings are invalid.",
          );
        this.store.set("settings", "default", {
          ...this.settings(),
          ...Object.fromEntries(
            Object.entries(parsed.data).filter(
              ([, value]) => value !== undefined,
            ),
          ),
        });
        data = {};
        break;
      }
      default:
        throw new WorkspaceError(
          "unsupported_command",
          "This command is not implemented.",
        );
    }
    return { data: this.publicProjection(data), state: await this.getState() };
  }
  async preview(sessionId: string): Promise<Buffer> {
    this.requireReady();
    if (this.session(sessionId).status !== "running")
      throw new WorkspaceError(
        "session_not_running",
        "Session is not running.",
        409,
      );
    return this.runtime.screenshot(sessionId);
  }
  artifactFile(id: string): { path: string; mimeType: string; name: string } {
    this.requireReady();
    const artifact = this.store.get<Artifact>("artifact", id);
    const path = this.store.get<string>("artifact-path", id);
    if (!artifact || !path)
      throw new WorkspaceError(
        "artifact_not_found",
        "Artifact not found.",
        404,
      );
    return { path, mimeType: artifact.mimeType, name: artifact.name };
  }
  async close() {
    if (!this.ready || this.closed) return;
    this.closed = true;
    if (this.idleTimer) clearInterval(this.idleTimer);
    await this.expiring;
    for (const session of this.sessions())
      if (reserved(session)) {
        try {
          await this.stop(session.id);
        } catch {
          /* already recorded as crashed */
        }
      }
    try {
      await this.runtime.close();
    } finally {
      this.store.close();
      this.key.fill(0);
    }
  }
}
