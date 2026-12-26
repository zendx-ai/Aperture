import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useClient } from "./client";
import { errorMessage } from "./common";
import { assertTarget, expectedTarget, type Tile } from "./window-model";
import type { CommandSource } from "./window-command";
import {
  preparePlan,
  recheckControl,
  windowCollectionLimit,
  type Plan,
  type WindowSnapshot,
} from "./window-actions";
import { listen, type Capture, type SpeechPhase } from "./voice-capture";
import type { VoiceConfiguration } from "./voice-settings";

export type WindowControllerInput = {
  tiles: Tile[];
  selected: Tile | undefined;
  config: VoiceConfiguration;
  select: (tile: Tile) => void;
  onRefresh: (id: string) => void;
  onTargets: (ids: string[]) => void;
};
type Panel = "voice" | "examples" | "consent" | null;
type SavedResult = {
  number: number;
  id: string;
  added: number;
  duplicates: number;
  completeness: string;
  limit: boolean;
  omitted: boolean;
};
type Feedback = { message: string; failed?: boolean; labels?: string[]; saved?: SavedResult[] };

export function windowNames(tiles: Tile[]) {
  return (
    (tiles.length === 1 ? "Window " : "Windows ") + tiles.map((tile) => tile.number).join(", ")
  );
}

export function useWindowCommand({
  tiles,
  selected,
  config,
  select,
  onRefresh,
  onTargets,
}: WindowControllerInput) {
  const { execute, pendingTarget, connectionError } = useClient();
  const [text, setText] = useState("");
  const [panel, setPanel] = useState<Panel>(null);
  const [feedback, setFeedback] = useState<Feedback | null>(null);
  const [review, setReview] = useState<Plan | null>(null);
  const [phase, setPhase] = useState<SpeechPhase | null>(null);
  const [partial, setPartial] = useState("");
  const [busy, setBusy] = useState(false);
  const [stopping, setStopping] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const capture = useRef<Capture | null>(null);
  const held = useRef<Capture | null>(null);
  const approved = useRef(false);
  const reviewHeading = useRef<HTMLHeadingElement>(null);
  const [recordingTarget, setRecordingTarget] = useState<Tile>();
  const [progress, setProgress] = useState<{ title: string; tiles: Tile[] }>();
  const previousReview = useRef(false);
  useLayoutEffect(() => {
    if (review) reviewHeading.current?.focus({ preventScroll: true });
    else if (previousReview.current) input.current?.focus({ preventScroll: true });
    previousReview.current = !!review;
  }, [review]);
  useEffect(() => {
    const targets =
      review?.tiles ?? progress?.tiles ?? (phase && recordingTarget ? [recordingTarget] : []);
    onTargets(targets.map((tile) => tile.id));
  }, [review, progress, phase, recordingTarget, onTargets]);
  const running = useRef<AbortController | null>(null);
  const locked = useRef(false);
  const current = useRef({
    tiles,
    selected: selected?.number ?? null,
    pendingTarget,
    connectionError,
  });
  useLayoutEffect(() => {
    current.current = { tiles, selected: selected?.number ?? null, pendingTarget, connectionError };
  });
  const ready = !!tiles.length && !connectionError;
  const disabled = !!phase || busy;
  function resetDraft() {
    setText("");
    setReview(null);
  }
  function cancel() {
    running.current?.abort();
    // execute may already have reached the browser. Keep the lock visible
    // until it settles and skip every remaining destination.
    if (locked.current) {
      setStopping(true);
      return;
    }
    running.current = null;
    const c = capture.current;
    capture.current = null;
    c?.cancel();
    setPhase(null);
    setPartial("");
    setBusy(false);
    setProgress(undefined);
    setPanel(null);
    resetDraft();
    setFeedback({ message: "Command cancelled." });
    input.current?.focus({ preventScroll: true });
  }
  function guard(tile: Tile) {
    const latest = current.current;
    if (latest.connectionError || document.hidden || document.querySelector("dialog[open]"))
      throw new Error("Return to a connected Windows view and try again.");
    assertTarget(tile, latest.tiles);
    if (latest.pendingTarget({ sessionId: tile.id }))
      throw new Error("Window " + tile.number + " is busy. Wait for its current action.");
  }
  async function dispatch(plan: Plan, request: AbortController) {
    let completed = 0;
    const saved: SavedResult[] = [];
    setProgress({
      title: plan.collection ? "Collecting" : plan.scrolling ? "Scrolling" : "Running command",
      tiles: plan.tiles,
    });
    try {
      for (const op of plan.operations) guard(op.tile);
      const reviewedSnapshotId = plan.control
        ? await recheckControl(plan.tiles[0], plan.control, () => current.current, request.signal)
        : undefined;
      for (const { tile, command } of plan.operations) {
        if (request.signal.aborted) return;
        guard(tile);
        let reason = "Command failed. Check the window before retrying.";
        locked.current = true;
        const requestCommand =
          reviewedSnapshotId && command.type === "session.act"
            ? { ...command, expectedTarget: { ...expectedTarget(tile), reviewedSnapshotId } }
            : command;
        const result = await execute(requestCommand, {
          onError: (message) => {
            reason = message;
          },
        });
        locked.current = false;
        if (request.signal.aborted) return;
        if (!result) throw new Error("Window " + tile.number + " · " + reason);
        const collection = result.data.collection;
        if (collection)
          saved.push({
            id: collection.id,
            number: tile.number,
            added: result.data.added ?? 0,
            duplicates: result.data.duplicates ?? 0,
            completeness: collection.textClipped ? "Text clipped" : collection.completeness,
            omitted: !!collection.omittedByReadLimit,
            limit:
              (result.data.added ?? 0) + (result.data.duplicates ?? 0) >= windowCollectionLimit,
          });
        onRefresh(tile.id);
        completed++;
      }
      if (request.signal.aborted) return;
      if (plan.tiles.length === 1) select(plan.tiles[0]);
      const count = saved.reduce((sum, item) => sum + item.added, 0);
      setFeedback({
        message: plan.collection
          ? count
            ? count + (count === 1 ? " record saved" : " records saved")
            : saved.some((item) => item.omitted)
              ? "No records saved. Some matches exceeded the text or node limit. Use a narrower selector in Browser."
              : "No matching records. Check the active page or choose another preset."
          : plan.operations.length
            ? (plan.completion ?? plan.title) + " · " + windowNames(plan.tiles)
            : plan.labels
              ? windowNames(plan.tiles) + " · " + plan.title
              : plan.title,
        labels: plan.labels,
        saved,
        failed: !!plan.collection && !count,
      });
      resetDraft();
    } catch (error) {
      if (!request.signal.aborted)
        setFeedback({
          failed: true,
          saved,
          message:
            (completed ? "Completed " + completed + " of " + plan.operations.length + ". " : "") +
            errorMessage(error, "Could not finish the command."),
        });
    } finally {
      locked.current = false;
      if (running.current === request) {
        if (request.signal.aborted) {
          setStopping(false);
          resetDraft();
          setFeedback({
            message: "Stopped pending actions. Check any action already sent.",
            saved,
          });
        }
        setProgress(undefined);
        running.current = null;
        setBusy(false);
      }
    }
  }
  async function submit(raw: string, scope: WindowSnapshot, source: CommandSource) {
    if (running.current || locked.current || capture.current) return;
    if (/^(stop listening|stop|cancel|取消|停止)[.。!！]?$/i.test(raw.trim())) {
      cancel();
      return;
    }
    const request = new AbortController();
    running.current = request;
    setBusy(true);
    setFeedback(null);
    setPanel(null);
    setReview(null);
    try {
      const plan = await preparePlan(
        raw,
        scope,
        () => current.current,
        request.signal,
        (targets) => setProgress({ title: "Preparing command", tiles: targets }),
        source,
      );
      if (request.signal.aborted) return;
      if (plan.review) {
        plan.tiles.forEach(guard);
        setProgress(undefined);
        setReview(plan);
        setText("");
        setBusy(false);
        running.current = null;
      } else await dispatch(plan, request);
    } catch (error) {
      if (request.signal.aborted) return;
      setProgress(undefined);
      setFeedback({ failed: true, message: errorMessage(error, "Could not prepare the command.") });
      running.current = null;
      setBusy(false);
    }
  }
  function begin(consent = false) {
    if (capture.current) {
      if (phase === "starting") cancel();
      else if (phase === "listening") capture.current.stop();
      return;
    }
    if (
      !ready ||
      busy ||
      locked.current ||
      review ||
      document.hidden ||
      document.querySelector("dialog[open]")
    )
      return;
    if (!document.hasFocus()) {
      setFeedback({ failed: true, message: "Focus Aperture to start a voice command." });
      return;
    }
    if (!config.available) {
      setPanel("voice");
      return;
    }
    if (config.options.provider === "browser" && !approved.current) {
      if (!consent) {
        setPanel("consent");
        return;
      }
      approved.current = true;
    }
    const scope = current.current;
    setRecordingTarget(scope.tiles.find((tile) => tile.number === scope.selected));
    setFeedback(null);
    setPartial("");
    setPanel(null);
    resetDraft();
    setPhase("starting");
    try {
      const turn = listen(config.options.provider, config.options.language, {
        phase: setPhase,
        preview: setPartial,
      });
      capture.current = turn;
      void turn.result.then(
        (value) => {
          if (turn !== capture.current) return;
          capture.current = null;
          setPhase(null);
          setPartial("");
          if (!document.hasFocus() || document.hidden || document.querySelector("dialog[open]")) {
            cancel();
            return;
          }
          setText(value);
          void submit(value, scope, "voice");
        },
        (error) => {
          if (turn !== capture.current) return;
          capture.current = null;
          setPhase(null);
          setPartial("");
          setFeedback({ failed: true, message: errorMessage(error, "No speech recognized.") });
        },
      );
    } catch (error) {
      setPhase(null);
      setFeedback({ failed: true, message: errorMessage(error, "Speech unavailable.") });
    }
  }
  useEffect(() => {
    function hide() {
      if (document.hidden && (capture.current || running.current || review)) cancel();
    }
    function key(e: KeyboardEvent) {
      if (e.defaultPrevented || document.querySelector("dialog[open]")) return;
      if (e.key === "Escape" && (capture.current || review || panel || running.current)) {
        e.preventDefault();
        if (panel) {
          setPanel(null);
          input.current?.focus();
        } else cancel();
        return;
      }
      if (
        e.repeat ||
        e.isComposing ||
        e.key !== " " ||
        e.ctrlKey ||
        e.metaKey ||
        e.altKey ||
        e.shiftKey ||
        phase === "processing" ||
        !!review ||
        !!panel ||
        (e.target instanceof Element &&
          e.target.closest("input,textarea,select,button,[contenteditable],a,summary"))
      )
        return;
      e.preventDefault();
      if (capture.current) return;
      begin();
      held.current = capture.current;
    }
    function release(e: KeyboardEvent) {
      if (e.key !== " " || !held.current) return;
      const turn = held.current;
      held.current = null;
      if (turn !== capture.current || phase === "processing") return;
      e.preventDefault();
      if (phase === "listening") turn.stop();
      else cancel();
    }
    function blur() {
      if (capture.current) {
        cancel();
        setFeedback({ message: "Voice command cancelled. Return to Aperture and start again." });
      }
      held.current = null;
    }
    window.addEventListener("blur", blur);
    document.addEventListener("keyup", release);
    document.addEventListener("visibilitychange", hide);
    document.addEventListener("keydown", key);
    return () => {
      document.removeEventListener("keyup", release);
      window.removeEventListener("blur", blur);
      document.removeEventListener("visibilitychange", hide);
      document.removeEventListener("keydown", key);
    };
  });
  useEffect(
    () => () => {
      const turn = capture.current;
      capture.current = null;
      turn?.cancel();
      running.current?.abort();
      running.current = null;
    },
    [],
  );
  useEffect(() => {
    if (connectionError || !tiles.length) {
      if (capture.current || running.current || review) cancel();
    }
  }, [connectionError, tiles.length, review]);
  useLayoutEffect(() => {
    if (!phase) return;
    if (selected?.id !== recordingTarget?.id || document.querySelector("dialog[open]")) {
      cancel();
      return;
    }
    const modal = new MutationObserver(() => {
      if (capture.current && document.querySelector("dialog[open]")) cancel();
    });
    modal.observe(document.body, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ["open"],
    });
    return () => modal.disconnect();
  }, [phase, selected?.id, recordingTarget?.id]);
  function change(value: string) {
    setText(value);
    setFeedback(null);
    setReview(null);
  }

  function confirm() {
    if (!review || running.current || locked.current) return;
    const request = new AbortController();
    running.current = request;
    setReview(null);
    setBusy(true);
    void dispatch(review, request);
  }
  function send() {
    if (!disabled && ready && text.trim() && !review) void submit(text, current.current, "typed");
  }
  return {
    input,
    reviewHeading,
    text,
    change,
    panel,
    setPanel,
    feedback,
    dismiss: () => setFeedback(null),
    review,
    phase,
    partial,
    busy,
    stopping,
    recordingTarget,
    progress,
    ready,
    disabled,
    begin,
    cancel,
    confirm,
    send,
  };
}
