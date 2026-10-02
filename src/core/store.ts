import { DatabaseSync } from "node:sqlite";

export class WorkspaceInUseError extends Error {}

/** The database is private to Workspace; callers use commands, never rows. */
export class Store {
  readonly db: DatabaseSync;
  private readonly workspaceLock: DatabaseSync;
  constructor(path: string) {
    // Hold an OS-backed owner lock in a separate file; process death releases it.
    this.workspaceLock = new DatabaseSync(`${path}.lock`);
    try {
      this.workspaceLock.exec("PRAGMA busy_timeout=0; BEGIN EXCLUSIVE;");
    } catch {
      this.workspaceLock.close();
      throw new WorkspaceInUseError(
        "This workspace is already open in another process.",
      );
    }
    let database: DatabaseSync | undefined;
    try {
      database = new DatabaseSync(path);
      database.exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000;
      CREATE TABLE IF NOT EXISTS documents (kind TEXT NOT NULL, id TEXT NOT NULL, data TEXT NOT NULL, secret TEXT, PRIMARY KEY(kind,id));
      CREATE TABLE IF NOT EXISTS sessions (id TEXT PRIMARY KEY, profile_id TEXT NOT NULL, status TEXT NOT NULL, data TEXT NOT NULL, lease_hash TEXT);
      CREATE UNIQUE INDEX IF NOT EXISTS one_active_profile ON sessions(profile_id) WHERE status IN ('starting','running');
      CREATE TABLE IF NOT EXISTS requests (id TEXT PRIMARY KEY, hash TEXT NOT NULL, result TEXT NOT NULL);`);
      this.db = database;
    } catch (error) {
      database?.close();
      this.workspaceLock.close();
      throw error;
    }
  }
  transaction<T>(run: () => T): T {
    this.db.exec("BEGIN IMMEDIATE");
    try {
      const result = run();
      this.db.exec("COMMIT");
      return result;
    } catch (error) {
      this.db.exec("ROLLBACK");
      throw error;
    }
  }
  get<T>(kind: string, id: string): T | undefined {
    const row = this.db
      .prepare("SELECT data FROM documents WHERE kind=? AND id=?")
      .get(kind, id);
    return row ? (JSON.parse(String(row.data)) as T) : undefined;
  }
  list<T>(kind: string): T[] {
    return this.db
      .prepare("SELECT data FROM documents WHERE kind=? ORDER BY rowid DESC")
      .all(kind)
      .map((row) => JSON.parse(String(row.data)) as T);
  }
  set(kind: string, id: string, value: unknown, secret?: string | null): void {
    if (secret === undefined)
      this.db
        .prepare(
          "INSERT INTO documents(kind,id,data) VALUES (?,?,?) ON CONFLICT(kind,id) DO UPDATE SET data=excluded.data",
        )
        .run(kind, id, JSON.stringify(value));
    else
      this.db
        .prepare(
          "INSERT INTO documents(kind,id,data,secret) VALUES (?,?,?,?) ON CONFLICT(kind,id) DO UPDATE SET data=excluded.data,secret=excluded.secret",
        )
        .run(kind, id, JSON.stringify(value), secret);
  }
  secret(kind: string, id: string): string | null {
    const row = this.db
      .prepare("SELECT secret FROM documents WHERE kind=? AND id=?")
      .get(kind, id);
    return row?.secret ? String(row.secret) : null;
  }
  remove(kind: string, id: string) {
    this.db
      .prepare("DELETE FROM documents WHERE kind=? AND id=?")
      .run(kind, id);
  }
  close() {
    try {
      this.db.close();
    } finally {
      this.workspaceLock.close();
    }
  }
}
