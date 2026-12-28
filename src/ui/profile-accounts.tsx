import { ChevronDown, ChevronRight, ContactRound, Plus } from "lucide-react";
import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type FormEvent,
} from "react";
import type { Profile, WebsiteAccount, WebsiteAccountList } from "../shared/types";
import { query, useClient, useCommand, type CommandDraft } from "./client";
import { ApiError } from "./request";
import "./profile-accounts.css";

const fields = [
  { name: "platform", label: "Platform", limit: 80 },
  { name: "username", label: "Username", limit: 160 },
  { name: "email", label: "Email", limit: 254 },
] as const;
type AccountField = (typeof fields)[number]["name"];
type AccountDraft = Record<AccountField, string>;
type AccountAction =
  | { kind: "edit"; original?: WebsiteAccount; draft: AccountDraft }
  | { kind: "remove"; original: WebsiteAccount };
type ValidationError = { field: AccountField; message: string };

const nonPrinting = /[\p{Cc}\p{Zl}\p{Zp}]/u;
const unreadable = "Saved website accounts could not be read. Restore the workspace from a backup.";

function validate(draft: AccountDraft, trimmed: AccountDraft): ValidationError | null {
  for (const { name, label, limit } of fields) {
    if (nonPrinting.test(draft[name])) {
      return { field: name, message: `${label} must be a single line without control characters.` };
    }
    if ([...trimmed[name]].length > limit) {
      return { field: name, message: `${label} can have up to ${limit} characters.` };
    }
  }
  if (!trimmed.platform) return { field: "platform", message: "Enter a platform." };
  if (!trimmed.username && !trimmed.email) {
    return { field: "username", message: "Enter a username or email." };
  }
  // The service validates full mailbox syntax, including quoted and internationalized names.
  if (trimmed.email && !/^(?:"(?:[^"\\]|\\.)+"|[^\s@<>,;:"]+)@[^\s@<>,;"]+$/u.test(trimmed.email)) {
    return { field: "email", message: "Enter a valid email address." };
  }
  return null;
}

export function ProfileAccounts({ profile, reveal }: { profile: Profile; reveal?: boolean }) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const trigger = useRef<HTMLButtonElement>(null);

  useLayoutEffect(() => {
    if (!reveal) return;
    setOpen(true);
    trigger.current?.focus({ preventScroll: true });
    trigger.current?.scrollIntoView({ block: "start" });
  }, [reveal]);

  function close() {
    setOpen(false);
    trigger.current?.focus();
  }

  return (
    <div className="profile-accounts">
      <button
        ref={trigger}
        type="button"
        className="button small secondary"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => (open ? close() : setOpen(true))}
        onKeyDown={(event) => {
          if (!open || event.key !== "Escape") return;
          event.stopPropagation();
          close();
        }}
      >
        <ContactRound size={14} aria-hidden="true" />
        Website accounts
        {open ? (
          <ChevronDown size={13} aria-hidden="true" />
        ) : (
          <ChevronRight size={13} aria-hidden="true" />
        )}
      </button>
      <div id={id} hidden={!open}>
        {open && <AccountPanel key={profile.id} profile={profile} onClose={close} />}
      </div>
    </div>
  );
}

function AccountPanel({ profile, onClose }: { profile: Profile; onClose: () => void }) {
  const { id: profileId } = profile;
  const { subscribeEvent, profileLabels } = useClient();
  const { run, busy, stillWorking } = useCommand(
    (command) =>
      (command.type === "account.save" || command.type === "account.remove") &&
      command.profileId === profileId,
  );
  const [list, setList] = useState<WebsiteAccountList | null>(null);
  const items = list?.items ?? null;
  const exit = list?.lastVerifiedExit;
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [action, setAction] = useState<AccountAction | null>(null);
  const [status, setStatus] = useState("");
  const [writeError, setWriteError] = useState("");
  const [validation, setValidation] = useState<ValidationError | null>(null);
  const id = useId();
  const active = useRef(false);
  const reading = useRef<AbortController | null>(null);
  const writing = useRef(false);
  const invalidated = useRef(false);
  const pendingOnOpen = useRef(busy);
  const addButton = useRef<HTMLButtonElement>(null);
  const retryButton = useRef<HTMLButtonElement>(null);
  const actionTrigger = useRef<HTMLButtonElement | null>(null);
  const restoreFocus = useRef(false);
  const nextFocus = useRef<HTMLInputElement | HTMLButtonElement | null>(null);

  const refresh = useCallback(async () => {
    if (!active.current) return;
    if (writing.current) {
      invalidated.current = true;
      return;
    }
    reading.current?.abort();
    const controller = new AbortController();
    reading.current = controller;
    setLoading(true);
    setLoadError("");
    try {
      const result = await query(
        { type: "account.list", profileId, omitState: true },
        controller.signal,
      );
      if (controller.signal.aborted) return;
      if (result.data.accounts?.profileId !== profileId) throw new Error("Missing account list");
      setList(result.data.accounts);
    } catch (error) {
      if (controller.signal.aborted) return;
      setLoadError(
        error instanceof ApiError && error.code === "account_data_unreadable"
          ? unreadable
          : "Could not load website accounts.",
      );
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [profileId]);

  useEffect(() => {
    active.current = true;
    const unsubscribe = subscribeEvent((event) => {
      if (
        event.type === "reset" ||
        (event.type === "state" &&
          profile.proxyId &&
          (event.data.command === "proxy.update" || event.data.command === "proxy.delete")) ||
        (event.type === "state" &&
          (event.data.command === "account.save" || event.data.command === "account.remove") &&
          (event.data.profileId === undefined || event.data.profileId === profileId))
      ) {
        void refresh();
      }
    });
    void refresh();
    return () => {
      active.current = false;
      reading.current?.abort();
      unsubscribe();
    };
  }, [profileId, profile.proxyId, profile.lastUsedAt, refresh, subscribeEvent]);

  useEffect(() => {
    if (busy || !pendingOnOpen.current) return;
    pendingOnOpen.current = false;
    void refresh();
  }, [busy, refresh]);

  const selected = action?.original;
  const changed =
    !!selected &&
    items !== null &&
    items.find((item) => item.id === selected.id)?.revision !== selected.revision;
  const blocked = busy || !!loadError || action !== null;
  const submitBlocked = busy || changed || !!loadError || (!!writeError && loading);
  const actionKind = action?.kind;

  useLayoutEffect(() => {
    if (actionKind) nextFocus.current?.focus();
  }, [actionKind]);

  useLayoutEffect(() => {
    if (action || busy || loading || !restoreFocus.current) return;
    restoreFocus.current = false;
    const button = actionTrigger.current;
    (loadError ? retryButton.current : button?.isConnected ? button : addButton.current)?.focus();
  }, [action, busy, loading, loadError]);

  function openAction(next: AccountAction, trigger: HTMLButtonElement) {
    setStatus("");
    setValidation(null);
    setWriteError("");
    actionTrigger.current = trigger;
    setAction(next);
  }

  function edit(original: WebsiteAccount | undefined, trigger: HTMLButtonElement) {
    openAction(
      {
        kind: "edit",
        original,
        draft: {
          platform: original?.platform ?? "",
          username: original?.username ?? "",
          email: original?.email ?? "",
        },
      },
      trigger,
    );
  }

  function closeAction() {
    restoreFocus.current = true;
    setValidation(null);
    setWriteError("");
    setAction(null);
  }

  async function write(command: CommandDraft, feedback: string) {
    if (writing.current || submitBlocked) return;
    writing.current = true;
    invalidated.current = reading.current !== null && loading;
    reading.current?.abort();
    setLoading(false);
    setWriteError("");
    let errorCode: string | undefined;
    const result = await run(command, {
      onError: (_message, error) => {
        if (error instanceof ApiError) errorCode = error.code;
      },
    });
    writing.current = false;
    if (!active.current) return;
    if (result?.data.accounts?.profileId === profileId) {
      setList(result.data.accounts);
      setLoadError("");
      setStatus(feedback);
      closeAction();
    } else if (errorCode === "account_duplicate") {
      setWriteError("This website account already exists on this profile.");
    } else if (errorCode === "account_data_unreadable") {
      setWriteError(unreadable);
    } else if (
      (errorCode === "INVALID_COMMAND" || errorCode === "validation_error") &&
      command.type === "account.save"
    ) {
      setWriteError("Check the field lengths and enter a single valid email address if using one.");
    } else {
      setWriteError(
        command.type === "account.save"
          ? "Could not save the label. Review the current labels before trying again."
          : "Could not remove the label. Review the current labels before trying again.",
      );
    }
    if (invalidated.current || result?.data.accounts?.profileId !== profileId) void refresh();
  }

  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (action?.kind !== "edit") return;
    const { draft, original } = action;
    const input = {
      platform: draft.platform.trim(),
      username: draft.username.trim(),
      email: draft.email.trim(),
    };
    const form = event.currentTarget;
    if (submitBlocked) return;
    const invalid = validate(draft, input);
    setValidation(invalid);
    if (invalid) {
      (form.elements.namedItem(invalid.field) as HTMLInputElement).focus();
      return;
    }
    void write(
      {
        type: "account.save",
        profileId,
        omitState: true,
        input: {
          platform: input.platform,
          username: input.username || undefined,
          email: input.email || undefined,
          ...(original && { id: original.id, expectedRevision: original.revision }),
        },
      },
      "Website account saved.",
    );
  }

  return (
    <section
      className="profile-accounts-panel"
      aria-label="Website accounts"
      onKeyDown={(event) => {
        if (event.key !== "Escape" || event.nativeEvent.isComposing) return;
        event.stopPropagation();
        if (action && !busy && !writing.current) closeAction();
        else onClose();
      }}
    >
      <p className="field-help" id={`${id}-scope`}>
        Saved locally for <strong>{profileLabels.get(profileId)?.title ?? profile.name}</strong>.
        Labels don’t sign you in or verify the active login.
      </p>
      {profile.proxyId && list && !loadError && !loading && (
        <div className="account-connection">
          {profile.expectedProxyIp && (
            <div>
              Required exit IP <strong>{profile.expectedProxyIp}</strong>
            </div>
          )}
          {exit ? (
            <>
              <div>
                Last verified at launch{" "}
                <strong>
                  {exit.exitIp}
                  {exit.country && ` · ${exit.country}`}
                </strong>
              </div>
              <time dateTime={exit.checkedAt}>{new Date(exit.checkedAt).toLocaleString()}</time>
            </>
          ) : (
            <div>No verified launch on this connection yet.</div>
          )}
        </div>
      )}
      {loading && items === null && <p role="status">Loading website accounts…</p>}
      {loadError && (
        <div className="button-row">
          <p className="inline-error" role="alert">
            {loadError}
          </p>
          <button
            ref={retryButton}
            className="button small secondary"
            type="button"
            onClick={() => {
              restoreFocus.current = !action;
              actionTrigger.current = null;
              void refresh();
            }}
          >
            Retry
          </button>
        </div>
      )}
      {items?.length ? (
        <ul className="profile-accounts-list" aria-label="Saved website accounts">
          {items.map((item, index) => {
            const row = `${id}-row-${index}`;
            return (
              <li key={item.id}>
                <div className="profile-account-identity" id={row}>
                  <strong>{item.platform}</strong>
                  {item.username && <span>{item.username}</span>}
                  {item.email && <span>{item.email}</span>}
                </div>
                <div className="button-row">
                  <button
                    type="button"
                    className="button small quiet"
                    aria-describedby={row}
                    disabled={blocked}
                    onClick={(event) => edit(item, event.currentTarget)}
                  >
                    Edit
                  </button>
                  <button
                    type="button"
                    className="button small quiet destructive-text"
                    aria-describedby={row}
                    disabled={blocked}
                    onClick={(event) =>
                      openAction({ kind: "remove", original: item }, event.currentTarget)
                    }
                  >
                    Remove
                  </button>
                </div>
              </li>
            );
          })}
        </ul>
      ) : (
        items && !loadError && !action && <p className="field-help">No website accounts saved.</p>
      )}
      {items && !action && (
        <button
          ref={addButton}
          type="button"
          className="button small secondary"
          disabled={blocked}
          onClick={(event) => edit(undefined, event.currentTarget)}
        >
          <Plus size={14} aria-hidden="true" />
          Add website account
        </button>
      )}
      {action && (
        <form
          className="profile-account-editor"
          noValidate
          aria-label={
            action.kind === "remove"
              ? "Remove website account"
              : action.original
                ? "Edit website account"
                : "Add website account"
          }
          aria-describedby={`${id}-scope`}
          onSubmit={
            action.kind === "edit"
              ? save
              : (event) => {
                  event.preventDefault();
                  void write(
                    {
                      type: "account.remove",
                      profileId,
                      omitState: true,
                      input: { id: action.original.id, expectedRevision: action.original.revision },
                    },
                    "Website account removed.",
                  );
                }
          }
        >
          {action.kind === "edit" ? (
            <>
              {fields.map(({ name, label }, index) => (
                <label className="field" key={name}>
                  {label}
                  <input
                    ref={
                      index === 0
                        ? (node) => {
                            nextFocus.current = node;
                          }
                        : undefined
                    }
                    name={name}
                    placeholder={name === "platform" ? "Any website or service" : undefined}
                    inputMode={name === "email" ? "email" : undefined}
                    value={action.draft[name]}
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    required={name === "platform"}
                    readOnly={busy}
                    aria-invalid={validation?.field === name || undefined}
                    aria-describedby={name === "platform" ? undefined : `${id}-identifier-help`}
                    aria-errormessage={validation?.field === name ? `${id}-validation` : undefined}
                    onChange={(event) => {
                      setValidation(null);
                      setWriteError("");
                      setAction({
                        ...action,
                        draft: { ...action.draft, [name]: event.currentTarget.value },
                      });
                    }}
                  />
                </label>
              ))}
              <p className="field-help" id={`${id}-identifier-help`}>
                Enter a username, an email, or both.
              </p>
            </>
          ) : (
            <p>
              Remove the <strong>{action.original.platform}</strong> label for{" "}
              <strong>{action.original.username ?? action.original.email}</strong>
              {action.original.username && action.original.email && (
                <> ({action.original.email})</>
              )}{" "}
              from this profile?
            </p>
          )}
          {validation && (
            <p className="inline-error" role="alert" id={`${id}-validation`}>
              {validation.message}
            </p>
          )}
          {(changed || writeError) && (
            <p className="inline-error" role="alert">
              {changed ? "This label changed. Cancel and review the current labels." : writeError}
            </p>
          )}
          <div className="button-row">
            <button
              ref={
                action.kind === "remove"
                  ? (node) => {
                      nextFocus.current = node;
                    }
                  : undefined
              }
              type="button"
              className="button small secondary"
              disabled={busy}
              onClick={closeAction}
            >
              Cancel
            </button>
            <button
              type="submit"
              className={`button small ${action.kind === "edit" ? "primary" : "danger"}`}
              aria-disabled={submitBlocked}
            >
              {stillWorking
                ? "Still working…"
                : action.kind === "edit"
                  ? busy
                    ? "Saving…"
                    : "Save website account"
                  : busy
                    ? "Removing…"
                    : "Remove website account"}
            </button>
          </div>
        </form>
      )}
      <div role="status" className="profile-account-status">
        {status}
      </div>
    </section>
  );
}
