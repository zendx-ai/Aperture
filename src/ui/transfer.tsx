import { useRef, useState, type FormEvent } from "react";
import { Download, FileSpreadsheet, FileUp, KeyRound, Lock, Package, Upload } from "lucide-react";
import type {
  CookieExportResult,
  CookieImportResult,
  ItemOutcome,
  Profile,
  Proxy,
} from "../shared/types";
import type { UploadResult } from "../shared/connection.types";
import { useClient } from "./client";
import { download, errorMessage } from "./common";
import { requestJson } from "./request";

async function uploadStagedFile(file: File): Promise<UploadResult> {
  if (file.size > 20 * 1024 * 1024) {
    throw new Error("Choose a file of at most 20 MiB.");
  }
  const form = new FormData();
  form.set("file", file);
  return requestJson<UploadResult>(
    "/api/uploads",
    { method: "POST", body: form },
    { fallback: "The file could not be uploaded." },
  );
}

function parseCSVPreview(text: string): string[][] {
  const rows: string[][] = [];
  let row: string[] = [];
  let cur = "";
  let inQuotes = false;
  const src = text.replace(/^\uFEFF/, "");
  for (let i = 0; i < src.length; i++) {
    const ch = src[i];
    if (inQuotes) {
      if (ch === '"' && src[i + 1] === '"') {
        cur += '"';
        i++;
      } else if (ch === '"') {
        inQuotes = false;
      } else {
        cur += ch;
      }
    } else if (ch === '"') {
      inQuotes = true;
    } else if (ch === ",") {
      row.push(cur.trim());
      cur = "";
    } else if (ch === "\n" || ch === "\r") {
      if (ch === "\r" && src[i + 1] === "\n") i++;
      row.push(cur.trim());
      if (row.some((cell) => cell !== "")) rows.push(row);
      row = [];
      cur = "";
      if (rows.length >= 6) break;
    } else {
      cur += ch;
    }
  }
  if (rows.length < 6 && (cur !== "" || row.length > 0)) {
    row.push(cur.trim());
    if (row.some((cell) => cell !== "")) rows.push(row);
  }
  return rows;
}

export function ProfileTransferSection({
  profile,
  reserved,
  busy,
}: {
  profile: Profile;
  reserved: boolean;
  busy: boolean;
}) {
  const { execute, notify } = useClient();
  const [cookieFormat, setCookieFormat] = useState<"json" | "netscape">("json");
  const [exportResult, setExportResult] = useState<CookieExportResult | null>(null);
  const [importFormat, setImportFormat] = useState<"json" | "netscape">("json");
  const [importMode, setImportMode] = useState<"merge" | "replace">("merge");
  const [cookieFile, setCookieFile] = useState<File | null>(null);
  const cookieInputRef = useRef<HTMLInputElement>(null);
  const [importResult, setImportResult] = useState<CookieImportResult | null>(null);
  const [importingCookies, setImportingCookies] = useState(false);

  const [archivePass, setArchivePass] = useState("");
  const [archivePassConfirm, setArchivePassConfirm] = useState("");
  const [includeCreds, setIncludeCreds] = useState(false);
  const [exportingArchive, setExportingArchive] = useState(false);

  const archivePassBytes = new TextEncoder().encode(archivePass).length;
  const archivePassValid =
    archivePassBytes >= 8 && archivePassBytes <= 1024 && archivePass === archivePassConfirm;

  const disabled = busy || reserved || !!profile.trashedAt || profile.purging;

  async function handleExportCookies() {
    setExportResult(null);
    const res = await execute(
      { type: "cookie.export", profileId: profile.id, format: cookieFormat },
      { success: "Cookies exported." },
    );
    const out = res?.data.cookieExport;
    if (out) {
      setExportResult(out);
      if (out.artifact) {
        download(`/api/artifacts/${encodeURIComponent(out.artifact.id)}/file`, out.artifact.name);
      }
    }
  }

  async function handleImportCookies(e: FormEvent) {
    e.preventDefault();
    if (!cookieFile || importingCookies) return;
    setImportingCookies(true);
    setImportResult(null);
    try {
      const uploaded = await uploadStagedFile(cookieFile);
      const res = await execute(
        {
          type: "cookie.import",
          profileId: profile.id,
          input: { format: importFormat, mode: importMode, fileId: uploaded.fileId },
        },
        { success: "Cookie import completed." },
      );
      if (res?.data.cookieImport) {
        setImportResult(res.data.cookieImport);
        setCookieFile(null);
        if (cookieInputRef.current) cookieInputRef.current.value = "";
      }
    } catch (err) {
      notify(errorMessage(err, "Cookies could not be imported."), "error");
    } finally {
      setImportingCookies(false);
    }
  }

  async function handleExportArchive(e: FormEvent) {
    e.preventDefault();
    if (!archivePassValid || exportingArchive) return;
    setExportingArchive(true);
    try {
      const response = await fetch(`/api/archives/${encodeURIComponent(profile.id)}`, {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          passphrase: archivePass,
          includeProxyCredentials: includeCreds,
        }),
      });
      if (!response.ok) {
        const text = await response.text();
        let message = "Archive export failed.";
        try {
          const parsed = JSON.parse(text) as { error?: { message?: string } };
          if (parsed.error?.message) message = parsed.error.message;
        } catch {
          if (text) message = text;
        }
        throw new Error(message);
      }
      const blob = await response.blob();
      download(blob, `profile-${profile.name.replace(/\s+/g, "-")}.aperture.zip`, true);
      setArchivePass("");
      setArchivePassConfirm("");
      notify("Encrypted archive downloaded.");
    } catch (err) {
      notify(errorMessage(err, "Archive export failed."), "error");
    } finally {
      setExportingArchive(false);
    }
  }

  return (
    <section className="inspector-section" aria-label="Portable cookies and archives">
      <h3>Cookies &amp; portable archive</h3>
      {reserved && (
        <p className="field-help">
          Stop this session before exporting or importing cookies or portable archives.
        </p>
      )}

      <div className="transfer-block">
        <div className="button-row wrap">
          <select
            aria-label="Cookie export format"
            value={cookieFormat}
            onChange={(e) => setCookieFormat(e.target.value as "json" | "netscape")}
          >
            <option value="json">Cookies JSON</option>
            <option value="netscape">Cookies Netscape (.txt)</option>
          </select>
          <button
            type="button"
            className="button secondary small"
            disabled={disabled}
            onClick={() => void handleExportCookies()}
          >
            <Download size={13} /> Export cookies
          </button>
        </div>

        {exportResult?.loss &&
          (exportResult.loss.sameSite > 0 ||
            exportResult.loss.priority > 0 ||
            exportResult.loss.partition > 0) && (
            <p className="inline-warning" role="status">
              Netscape export dropped attributes: {exportResult.loss.sameSite} SameSite,{" "}
              {exportResult.loss.priority} priority, {exportResult.loss.partition} partition keys.
            </p>
          )}

        <form className="transfer-form" onSubmit={(e) => void handleImportCookies(e)}>
          <div className="form-grid">
            <label className="field compact-field">
              Import format
              <select
                aria-label="Cookie import format"
                value={importFormat}
                onChange={(e) => setImportFormat(e.target.value as "json" | "netscape")}
              >
                <option value="json">JSON</option>
                <option value="netscape">Netscape</option>
              </select>
            </label>
            <label className="field compact-field">
              Import mode
              <select
                aria-label="Cookie import mode"
                value={importMode}
                onChange={(e) => setImportMode(e.target.value as "merge" | "replace")}
              >
                <option value="merge">Merge</option>
                <option value="replace">Replace (with backup)</option>
              </select>
            </label>
          </div>
          <label className="field compact-field">
            Cookie file
            <input
              ref={cookieInputRef}
              aria-label="Cookie import file"
              type="file"
              accept=".json,.txt"
              onChange={(e) => setCookieFile(e.target.files?.[0] ?? null)}
            />
          </label>
          <button
            type="submit"
            className="button secondary small"
            disabled={disabled || !cookieFile || importingCookies}
          >
            <Upload size={13} /> {importingCookies ? "Importing…" : "Import cookies"}
          </button>
        </form>

        {importResult && (
          <div className="bulk-status-card" role="status">
            <span>
              Applied {importResult.applied} · Skipped {importResult.skipped} · Failed{" "}
              {importResult.failed}
              {importResult.backupArtifactId ? " · Backup saved" : ""}
            </span>
            {importResult.failed > 0 && (
              <ul>
                {importResult.items
                  .filter((it) => it.status === "failed")
                  .slice(0, 5)
                  .map((it) => (
                    <li key={`${it.index}-${it.key}`}>
                      {it.key}: {it.message || it.code}
                    </li>
                  ))}
              </ul>
            )}
          </div>
        )}
      </div>

      <form className="transfer-form" onSubmit={(e) => void handleExportArchive(e)}>
        <label className="field compact-field">
          <Lock size={12} /> Archive passphrase (8–1024 bytes)
          <input
            aria-label="Export archive passphrase"
            type="password"
            minLength={8}
            required
            placeholder="Passphrase to encrypt archive"
            value={archivePass}
            onChange={(e) => setArchivePass(e.target.value)}
          />
        </label>
        <label className="field compact-field">
          Confirm passphrase
          <input
            aria-label="Confirm export archive passphrase"
            type="password"
            minLength={8}
            required
            placeholder="Re-enter archive passphrase"
            value={archivePassConfirm}
            onChange={(e) => setArchivePassConfirm(e.target.value)}
          />
        </label>
        <label className="checkbox-field">
          <input
            type="checkbox"
            checked={includeCreds}
            onChange={(e) => setIncludeCreds(e.target.checked)}
          />
          <span>
            <KeyRound size={12} /> Include proxy credentials in encrypted payload
          </span>
        </label>
        <button
          type="submit"
          className="button secondary small"
          disabled={disabled || !archivePassValid || exportingArchive}
        >
          <Package size={13} /> {exportingArchive ? "Encrypting…" : "Export portable archive"}
        </button>
      </form>
    </section>
  );
}

export function WorkspaceImportDrawer({
  onClose,
  onSelectProfile,
}: {
  onClose: () => void;
  onSelectProfile: (id: string) => void;
}) {
  const { execute, notify, refresh } = useClient();
  const [mode, setMode] = useState<"archive" | "csv">("csv");

  const [archiveFile, setArchiveFile] = useState<File | null>(null);
  const archiveInputRef = useRef<HTMLInputElement>(null);
  const [archivePass, setArchivePass] = useState("");
  const [importingArchive, setImportingArchive] = useState(false);

  const [csvFile, setCsvFile] = useState<File | null>(null);
  const csvInputRef = useRef<HTMLInputElement>(null);
  const [csvPreview, setCsvPreview] = useState<string[][]>([]);
  const [csvDupPolicy, setCsvDupPolicy] = useState<"error" | "create" | "reuse">("error");
  const [csvOutcomes, setCsvOutcomes] = useState<ItemOutcome[] | null>(null);
  const [importingCsv, setImportingCsv] = useState(false);

  async function onChooseCSV(file: File | null) {
    setCsvFile(file);
    setCsvOutcomes(null);
    if (!file) {
      setCsvPreview([]);
      return;
    }
    const text = await file.slice(0, 64 * 1024).text();
    setCsvPreview(parseCSVPreview(text));
  }

  async function handleImportCSV(e: FormEvent) {
    e.preventDefault();
    if (!csvFile || importingCsv) return;
    setImportingCsv(true);
    try {
      const uploaded = await uploadStagedFile(csvFile);
      const res = await execute(
        {
          type: "profile.importCsv",
          input: { fileId: uploaded.fileId, duplicates: csvDupPolicy },
        },
        { success: "CSV import finished." },
      );
      if (res?.data.importOutcomes) {
        setCsvOutcomes(res.data.importOutcomes);
        setCsvFile(null);
        if (csvInputRef.current) csvInputRef.current.value = "";
      }
      if (res?.data.profiles && res.data.profiles.length > 0) {
        onSelectProfile(res.data.profiles[0].id);
      }
    } catch (err) {
      notify(errorMessage(err, "CSV import failed."), "error");
    } finally {
      setImportingCsv(false);
    }
  }

  async function handleImportArchive(e: FormEvent) {
    e.preventDefault();
    if (!archiveFile || !archivePass || importingArchive) return;
    setImportingArchive(true);
    try {
      const form = new FormData();
      form.set("passphrase", archivePass);
      form.set("file", archiveFile);
      const response = await fetch("/api/archives", {
        method: "POST",
        credentials: "include",
        body: form,
      });
      const text = await response.text();
      if (!response.ok) {
        let message = "Archive import failed.";
        try {
          const parsed = JSON.parse(text) as { error?: { message?: string } };
          if (parsed.error?.message) message = parsed.error.message;
        } catch {
          if (text) message = text;
        }
        throw new Error(message);
      }
      const parsed = JSON.parse(text) as {
        data?: { profile?: Profile; proxy?: Proxy | null };
      };
      await refresh();
      setArchivePass("");
      setArchiveFile(null);
      if (archiveInputRef.current) archiveInputRef.current.value = "";
      notify(`Imported archive as ${parsed.data?.profile?.name ?? "profile"}.`);
      if (parsed.data?.profile?.id) {
        onSelectProfile(parsed.data.profile.id);
        onClose();
      }
    } catch (err) {
      notify(errorMessage(err, "Archive import failed."), "error");
    } finally {
      setImportingArchive(false);
    }
  }

  return (
    <section className="group-drawer" aria-label="Import profiles">
      <div className="group-drawer-head">
        <strong>Import profiles</strong>
        <button type="button" className="text-button" onClick={onClose}>
          Close
        </button>
      </div>
      <div className="segmented-control small" aria-label="Import source">
        <button
          type="button"
          className={mode === "csv" ? "active" : ""}
          onClick={() => setMode("csv")}
        >
          <FileSpreadsheet size={12} /> CSV
        </button>
        <button
          type="button"
          className={mode === "archive" ? "active" : ""}
          onClick={() => setMode("archive")}
        >
          <Package size={12} /> Encrypted archive
        </button>
      </div>

      {mode === "csv" ? (
        <form className="transfer-form" onSubmit={(e) => void handleImportCSV(e)}>
          <label className="field compact-field">
            CSV file (name, group, tags, startUrl, locale, timezone, proxy, notes)
            <input
              ref={csvInputRef}
              aria-label="CSV profile file"
              type="file"
              accept=".csv,text/csv"
              onChange={(e) => void onChooseCSV(e.target.files?.[0] ?? null)}
            />
          </label>
          <label className="field compact-field">
            Duplicate proxy handling
            <select
              aria-label="CSV duplicate proxy policy"
              value={csvDupPolicy}
              onChange={(e) => setCsvDupPolicy(e.target.value as "error" | "create" | "reuse")}
            >
              <option value="error">Error on duplicate proxy</option>
              <option value="reuse">
                Reuse matching unauthenticated / credential-verified proxy
              </option>
              <option value="create">Create separate proxy per row</option>
            </select>
          </label>

          {csvPreview.length > 0 && (
            <div className="csv-preview-wrap">
              <table className="csv-preview-table" aria-label="CSV preview">
                <thead>
                  <tr>
                    {csvPreview[0].map((col, idx) => (
                      <th key={idx}>{col}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {csvPreview.slice(1).map((row, rIdx) => (
                    <tr key={rIdx}>
                      {row.map((cell, cIdx) => (
                        <td key={cIdx}>{cell}</td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          <button
            type="submit"
            className="button small primary"
            disabled={!csvFile || importingCsv}
          >
            <FileUp size={13} /> {importingCsv ? "Importing CSV…" : "Import CSV"}
          </button>

          {csvOutcomes && (
            <ul className="blocker-list" role="status">
              {csvOutcomes.map((it) => (
                <li key={`${it.index}-${it.key}`}>
                  <strong>{it.key}</strong>: {it.status}
                  {it.message ? ` (${it.message})` : ""}
                </li>
              ))}
            </ul>
          )}
        </form>
      ) : (
        <form className="transfer-form" onSubmit={(e) => void handleImportArchive(e)}>
          <label className="field compact-field">
            Portable archive (.zip)
            <input
              ref={archiveInputRef}
              aria-label="Archive zip file"
              type="file"
              accept=".zip,application/zip"
              onChange={(e) => setArchiveFile(e.target.files?.[0] ?? null)}
            />
          </label>
          <label className="field compact-field">
            Archive passphrase
            <input
              aria-label="Import archive passphrase"
              type="password"
              required
              value={archivePass}
              onChange={(e) => setArchivePass(e.target.value)}
            />
          </label>
          <button
            type="submit"
            className="button small primary"
            disabled={!archiveFile || !archivePass || importingArchive}
          >
            <Package size={13} /> {importingArchive ? "Verifying…" : "Import archive"}
          </button>
        </form>
      )}
    </section>
  );
}
