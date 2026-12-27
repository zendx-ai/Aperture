import {
  ArrowUp,
  AudioLines,
  ListChecks,
  Check,
  ChevronDown,
  Layers,
  Lightbulb,
  Mic,
  SlidersHorizontal,
  Square,
  X,
  LoaderCircle,
} from "lucide-react";
import { useLayoutEffect, useRef, useState } from "react";
import { VoiceFields } from "./voice-settings";
import { windowNames } from "./window-runner";
import { managementExamples } from "./voice-templates";
import { englishShortcuts, shortcutExamples } from "./voice-shortcuts";
import { CollectFromWindows, PlanSetup, Examples, profileExample } from "./window-tools";
import { voiceLanguages } from "./voice-language";
import { useWindowCommand, type WindowControllerInput } from "./use-window-command";

type Props = WindowControllerInput & {
  picked?: { id: string };
  narrow: boolean;
  onCollections: (id: string) => void;
  onRun: (taskId: string, runId: string) => void;
  onProfile: (id: string) => void;
};

const phaseLabel = {
  starting: "Connecting microphone…",
  listening: "Listening…",
  processing: "Transcribing…",
};

export function WindowConsole(props: Props) {
  const { config, narrow, onCollections, selected, tiles } = props;
  const {
    input,
    mic,
    canUseMic,
    togglePanel,
    collectionTargets,
    setCollectionTargets,
    closePanel,
    chooseExample,
    startCollection,
    assistant,
    toggleAssistant,
    includeLabels,
    setIncludeLabels,
    allWindows,
    shareWindows,
    reviewHeading,
    text,
    change,
    panel,
    setPanel,
    feedback,
    dismiss,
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
    editRequest,
    send,
  } = useWindowCommand(props);
  const reviewArea = useRef<HTMLDivElement>(null);
  const [details, setDetails] = useState<"fits" | "more" | "end">("fits");
  useLayoutEffect(() => {
    const box = reviewArea.current;
    if (!box || !review) {
      setDetails("fits");
      return;
    }
    const update = () => {
      const overflow = box.scrollHeight - box.clientHeight;
      setDetails(overflow <= 3 ? "fits" : overflow - box.scrollTop > 3 ? "more" : "end");
    };
    const observer = new ResizeObserver(update);
    observer.observe(box);
    for (const child of box.children) observer.observe(child);
    box.addEventListener("scroll", update);
    update();
    return () => {
      observer.disconnect();
      box.removeEventListener("scroll", update);
    };
  }, [review]);
  const saved = tiles.length ? undefined : profileExample(props.state);
  const quick = shortcutExamples(config.options.language) ?? englishShortcuts;
  const group = assistant && allWindows;
  const assistantReady = !!config.service?.planner?.available;
  const assistantTitle = assistant
    ? "Use quick commands"
    : !assistantReady
      ? "Set up the assistant"
      : !tiles.length
        ? "Open a window first"
        : "Ask the assistant to plan a request";
  const target = group
    ? windowNames(tiles)
    : selected
      ? "Window " + selected.number + " · " + selected.name
      : "Voice or text";
  return (
    <section
      className={
        "windows-command" + (review ? " reviewing" : "") + (tiles.length ? " has-windows" : "")
      }
      aria-label="Voice and text control"
    >
      <form
        className="windows-compose"
        onSubmit={(e) => {
          e.preventDefault();
          send();
        }}
      >
        <button
          ref={mic}
          className={"window-mic" + (phase ? " active" : "")}
          type="button"
          aria-label={
            phase === "starting"
              ? "Cancel microphone connection"
              : phase === "processing"
                ? "Transcribing audio"
                : phase
                  ? "Finish recording"
                  : "Start voice command"
          }
          aria-pressed={!!phase}
          title={
            phase === "starting"
              ? "Cancel connection"
              : phase === "processing"
                ? "Transcribing audio"
                : phase
                  ? "Finish recording"
                  : "Speak a command or plan · Hold Space"
          }
          disabled={!canUseMic}
          onClick={() => begin()}
        >
          {phase === "processing" || phase === "starting" ? (
            <LoaderCircle size={19} className="window-spin" />
          ) : phase ? (
            <Square size={16} fill="currentColor" />
          ) : (
            <Mic size={19} />
          )}
        </button>
        <div className="window-entry">
          <label
            className="window-caption"
            id="window-caption"
            aria-live="polite"
            htmlFor="window-command"
          >
            {phase ? (
              <>
                <AudioLines size={14} />
                {phaseLabel[phase]}{" "}
                {group
                  ? "· " + windowNames(tiles)
                  : recordingTarget
                    ? "· Window " + recordingTarget.number + " locked"
                    : ""}
              </>
            ) : review ? (
              "Review · " + windowNames(review.tiles)
            ) : progress ? (
              progress.title + " · " + windowNames(progress.tiles)
            ) : panel === "collect" ? (
              "Collect · " + windowNames(collectionTargets)
            ) : (
              (assistant ? "Assistant · " : "") + target
            )}
          </label>
          <input
            id="window-command"
            dir="auto"
            aria-label="Window command"
            aria-describedby="window-caption"
            autoComplete="off"
            spellCheck={false}
            maxLength={1400}
            ref={input}
            value={phase ? partial : text}
            readOnly={disabled || !!review || panel === "collect"}
            onChange={(e) => change(e.target.value)}
            placeholder={
              panel === "collect"
                ? "Choose what to save below"
                : phase
                  ? phase === "starting"
                    ? "Wait for the microphone…"
                    : phase === "listening"
                      ? "Speak now…"
                      : "Processing audio…"
                  : review
                    ? "Check the destination below"
                    : !tiles.length
                      ? ready
                        ? saved
                          ? "Try “" +
                            managementExamples(config.options.language, {
                              profile: saved.name,
                            })[0] +
                            "”"
                          : "Enter a saved profile command"
                        : "Open a browser to get started"
                      : assistant
                        ? "Describe what to do in your windows"
                        : narrow
                          ? quick.down
                          : tiles.length > 1
                            ? "Try “" + quick.scrollCollect + "”"
                            : "Try “" + quick.down + "” or “" + quick.articles + "”"
            }
          />
        </div>
        {review ? null : disabled ? (
          <button
            type="button"
            className="button quiet"
            onClick={cancel}
            disabled={stopping}
            aria-label="Cancel command"
          >
            <X size={18} />
          </button>
        ) : (
          <button
            className="window-send"
            type="submit"
            aria-label="Run window command"
            disabled={!ready || !text.trim() || panel === "collect"}
          >
            <ArrowUp size={18} />
          </button>
        )}
        <div className="window-tools">
          {!!tiles.length && (
            <button
              type="button"
              disabled={disabled || !!review}
              className="button quiet small"
              aria-label="Collect from windows"
              title="Collect page content"
              aria-expanded={panel === "collect"}
              onClick={() => togglePanel("collect")}
            >
              <Layers size={16} />
              <span>Collect</span>
            </button>
          )}
          <button
            type="button"
            className="button quiet small"
            aria-label="Planning assistant"
            aria-pressed={assistant}
            aria-expanded={assistantReady ? undefined : panel === "assistant"}
            disabled={disabled || !!review || (assistantReady && !tiles.length)}
            title={assistantTitle}
            onClick={toggleAssistant}
          >
            <ListChecks size={16} />
            <span>Assistant</span>
          </button>
          <button
            disabled={disabled || !!review}
            type="button"
            className="button quiet small"
            aria-expanded={panel === "examples"}
            aria-label="Command examples"
            title="Command examples"
            onClick={() => togglePanel("examples")}
          >
            <Lightbulb size={16} />
            <span>Examples</span>
            <ChevronDown size={12} />
          </button>
          <button
            disabled={disabled || !!review}
            type="button"
            className="button quiet small"
            aria-label="Voice settings"
            aria-expanded={panel === "voice"}
            title="Voice settings"
            onClick={() => togglePanel("voice")}
          >
            <SlidersHorizontal size={16} />
            <span className="window-settings-label">Voice</span>
            <span className="window-language-label">
              Voice ·{" "}
              {voiceLanguages.find(([id]) => id === config.options.language)?.[1].split(" · ")[0] ??
                config.options.language}
            </span>
          </button>
        </div>
      </form>
      {assistant && !panel && !review && !disabled && (
        <div className="window-assistant">
          {tiles.length > 1 && (
            <select
              className="window-scope"
              aria-label="Assistant windows"
              value={allWindows ? "all" : "selected"}
              onChange={(event) => shareWindows(event.target.value === "all")}
            >
              <option value="selected">Window {selected?.number} only</option>
              <option value="all">All {tiles.length} windows</option>
            </select>
          )}
          <span>
            <strong>{config.service?.planner?.model}</strong> receives your request, language and
            window numbers.{" "}
            {config.service?.planner?.hosted
              ? "Review before sending outside this device."
              : "This server may forward requests to a provider."}{" "}
            Review before running.
          </span>
          <label className="checkbox-field">
            <input
              type="checkbox"
              checked={includeLabels}
              disabled={!selected?.eligible}
              onChange={(e) => setIncludeLabels(e.target.checked)}
            />
            Review control names from window {selected?.number} before sharing
          </label>
        </div>
      )}
      {panel === "voice" && (
        <div className="window-tray voice-preferences">
          <div className="window-between">
            <h3>Voice control</h3>
            <button className="button quiet small" onClick={closePanel}>
              Done
            </button>
          </div>
          <VoiceFields config={config} compact assistant={assistant} />
          {config.options.provider === "local" && !config.local && config.browser && (
            <button
              type="button"
              className="button secondary small"
              onClick={() => {
                config.update({ provider: "browser" });
                setPanel("consent");
              }}
            >
              Try browser speech
            </button>
          )}
          <p className="field-help">
            Click the microphone to speak for up to 20 seconds. Click again to finish or press
            Escape to cancel. Outside controls, hold Space to talk and release to finish.
          </p>
        </div>
      )}
      {panel === "consent" && (
        <div className="window-tray">
          <h3>Use browser speech?</h3>
          <p>
            Your browser may send audio to its speech provider. Only speak a command. Don’t include
            passwords, private data or codes.
          </p>
          <div className="button-row">
            <button className="button primary small" onClick={() => begin(true)}>
              Use browser speech
            </button>
            <button className="button secondary small" onClick={closePanel}>
              Cancel
            </button>
          </div>
        </div>
      )}
      {panel === "examples" && (
        <Examples
          state={props.state}
          tiles={tiles}
          language={config.options.language}
          choose={chooseExample}
          close={closePanel}
        />
      )}
      {panel === "assistant" && (
        <PlanSetup
          close={closePanel}
          choose={chooseExample}
          reason={config.service?.planner?.reason}
          canTry={!!tiles.length}
        />
      )}
      {panel === "collect" && (
        <CollectFromWindows
          close={closePanel}
          tiles={tiles}
          selected={selected}
          prepare={startCollection}
          highlight={setCollectionTargets}
          picked={props.picked}
        />
      )}
      {review && (
        <div className="window-tray window-review" role="group" aria-label="Review command">
          <div
            ref={reviewArea}
            className={"window-review-content" + (review.steps ? " has-steps" : "")}
            role="region"
            aria-label="Review details"
            tabIndex={0}
          >
            <h3 ref={reviewHeading} tabIndex={-1}>
              {review.title}
            </h3>
            {review.goal && (
              <p>
                Request · <bdi>{review.goal}</bdi>
              </p>
            )}
            {review.steps && (
              <ol className="window-steps">
                {review.steps.map((step, index) => (
                  <li key={index}>
                    <bdi>{step}</bdi>
                  </li>
                ))}
              </ol>
            )}
            <div className="window-targets">
              {review.details.map((detail, index) => (
                <p key={index}>
                  <bdi>{detail}</bdi>
                </p>
              ))}
              {review.identifiers?.length ? (
                <details>
                  <summary>Show saved IDs</summary>
                  {review.identifiers.map((item) => (
                    <p key={item}>
                      <bdi>{item}</bdi>
                    </p>
                  ))}
                </details>
              ) : null}
            </div>
          </div>
          <div className="button-row">
            {details !== "fits" && (
              <button
                type="button"
                className="button quiet small window-more"
                aria-disabled={details === "end"}
                onClick={() => {
                  if (details === "end") return;
                  const box = reviewArea.current;
                  if (box)
                    box.scrollBy({ top: Math.max(40, box.clientHeight - 24), behavior: "instant" });
                }}
              >
                More details <ChevronDown size={14} />
              </button>
            )}
            <button className="button secondary small" onClick={cancel}>
              Cancel
            </button>
            {review.canEdit && (
              <button type="button" className="button secondary small" onClick={editRequest}>
                Edit request
              </button>
            )}
            <button type="button" className="button primary small" onClick={confirm}>
              {review.button}
            </button>
          </div>
        </div>
      )}
      <div aria-live="polite" className="window-results">
        {busy && !review && (
          <div className="window-feedback">
            <LoaderCircle className="window-spin" size={15} />
            {stopping
              ? "Stopping… Waiting for the last action to finish."
              : progress
                ? progress.title + " · " + windowNames(progress.tiles) + "…"
                : "Preparing…"}
          </div>
        )}
        {feedback && (
          <div
            className={"window-feedback" + (feedback.failed ? " error" : "")}
            role={feedback.failed ? "alert" : "status"}
          >
            {feedback.failed ? (
              <X size={15} />
            ) : feedback.stopped ? (
              <Square size={14} />
            ) : feedback.advice ? (
              <Lightbulb size={15} />
            ) : (
              <Check size={15} />
            )}
            <span>{feedback.message}</span>
            {feedback.run && (
              <button
                type="button"
                className="button secondary small"
                onClick={() => {
                  if (feedback.run) props.onRun(feedback.run.taskId, feedback.run.runId);
                }}
              >
                View run
              </button>
            )}
            {feedback.profileId && (
              <button
                type="button"
                className="button secondary small"
                onClick={() => {
                  if (feedback.profileId) props.onProfile(feedback.profileId);
                }}
              >
                Open profile
              </button>
            )}
            <button className="button quiet small" aria-label="Dismiss result" onClick={dismiss}>
              <X size={14} />
            </button>
          </div>
        )}
        {!!feedback?.saved?.length && (
          <div className="window-captures">
            {feedback.saved.map((item) => (
              <button
                key={item.id}
                type="button"
                className="button secondary small"
                onClick={() => onCollections(item.id)}
              >
                Window {item.number} · {item.added} added · {item.duplicates} duplicates ·{" "}
                {item.omitted
                  ? "Some matches omitted"
                  : item.limit
                    ? "Limit reached"
                    : item.completeness}{" "}
                ↗
              </button>
            ))}
          </div>
        )}
        {!!feedback?.labels?.length && (
          <div className="window-labels">
            {feedback.labels.map((label) => (
              <span key={label}>{label}</span>
            ))}
          </div>
        )}
      </div>
    </section>
  );
}
