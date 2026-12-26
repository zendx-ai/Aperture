import {
  ArrowUp,
  AudioLines,
  Check,
  ChevronDown,
  Command,
  Lightbulb,
  Mic,
  SlidersHorizontal,
  Square,
  X,
  LoaderCircle,
} from "lucide-react";
import { VoiceFields } from "./voice-settings";
import { useWindowCommand, windowNames, type WindowControllerInput } from "./use-window-command";

type Props = WindowControllerInput & {
  narrow: boolean;
  onCollections: (id: string) => void;
};

const examples = [
  "Window 2, scroll down",
  "All windows, scroll up",
  "Next window",
  "Show controls",
  "Next tab",
  "Collect articles",
  "窗口二，向下滚动",
];
const phaseLabel = {
  starting: "Connecting microphone…",
  listening: "Listening…",
  processing: "Transcribing…",
};

export function WindowConsole(props: Props) {
  const { config, narrow, onCollections, selected, tiles } = props;
  const {
    input,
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
    send,
  } = useWindowCommand(props);
  return (
    <section className="windows-command" aria-label="Voice and text control">
      <form
        className="windows-compose"
        onSubmit={(e) => {
          e.preventDefault();
          send();
        }}
      >
        <button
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
                  : "Speak one command · Hold Space"
          }
          disabled={!ready || busy || !!review || phase === "processing"}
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
                {recordingTarget ? "· Window " + recordingTarget.number + " locked" : ""}
              </>
            ) : review ? (
              "Review · " + windowNames(review.tiles)
            ) : progress ? (
              progress.title + " · " + windowNames(progress.tiles)
            ) : selected ? (
              "Window " + selected.number + " · " + selected.name
            ) : (
              "Voice or text"
            )}
          </label>
          <input
            id="window-command"
            aria-label="Window command"
            aria-describedby="window-caption"
            autoComplete="off"
            spellCheck={false}
            maxLength={1400}
            ref={input}
            value={phase ? partial : text}
            readOnly={disabled || !!review}
            onChange={(e) => change(e.target.value)}
            placeholder={
              phase
                ? phase === "starting"
                  ? "Wait for the microphone…"
                  : phase === "listening"
                    ? "Speak now…"
                    : "Processing audio…"
                : review
                  ? "Check the destination below"
                  : !tiles.length
                    ? "Open a browser to get started"
                    : narrow
                      ? "Scroll down"
                      : tiles.length > 1
                        ? "Try “Window " + tiles[1].number + ", scroll down”"
                        : "Try “Scroll down” or “Collect articles”"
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
            disabled={!ready || !text.trim()}
          >
            <ArrowUp size={18} />
          </button>
        )}
        <div className="window-tools">
          <button
            disabled={disabled || !!review}
            type="button"
            className="button quiet small"
            aria-expanded={panel === "examples"}
            aria-label="Command examples"
            onClick={() => setPanel(panel === "examples" ? null : "examples")}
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
            onClick={() => setPanel(panel === "voice" ? null : "voice")}
          >
            <SlidersHorizontal size={16} />
            <span>
              {config.options.language === "en" ? "English" : "中文"} ·{" "}
              {config.options.provider === "browser"
                ? "Browser"
                : config.local
                  ? "Local"
                  : "Set up"}
            </span>
          </button>
        </div>
      </form>
      {panel === "voice" && (
        <div className="window-tray voice-preferences">
          <div className="window-between">
            <h3>Voice control</h3>
            <button className="button quiet small" onClick={() => setPanel(null)}>
              Done
            </button>
          </div>
          <VoiceFields config={config} />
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
            <button className="button secondary small" onClick={() => setPanel(null)}>
              Cancel
            </button>
          </div>
        </div>
      )}
      {panel === "examples" && (
        <div className="window-tray">
          <div className="window-between">
            <h3>
              <Command size={15} /> Try a command
            </h3>
            <button type="button" className="button quiet small" onClick={() => setPanel(null)}>
              Done
            </button>
          </div>
          <p>
            Click the microphone or hold <kbd>Space</kbd> outside a control. Wait for “Listening”
            before speaking.
          </p>
          <div className="window-examples">
            {examples.map((example) => (
              <button
                type="button"
                key={example}
                className="button secondary small"
                onClick={() => {
                  change(example);
                  setPanel(null);
                  input.current?.focus();
                }}
              >
                {example}
              </button>
            ))}
          </div>
          <p>
            Give a window number or use the selected window. Scroll or collect across windows. Try
            “Click Search” or “Type apples into Search” to review a labeled action. Avoid sensitive
            text.
          </p>
        </div>
      )}
      {review && (
        <div className="window-tray window-review" role="group" aria-label="Review command">
          <div>
            <h3 ref={reviewHeading} tabIndex={-1}>
              {review.title}
            </h3>
            <p>
              {review.tiles
                .map(
                  (tile) =>
                    "Window " +
                    tile.number +
                    " · " +
                    tile.name +
                    " · " +
                    (review.control?.origin ?? URL.parse(tile.url)?.origin ?? "New tab"),
                )
                .join(" / ")}
            </p>
          </div>
          <div className="button-row">
            <button className="button secondary small" onClick={cancel}>
              Cancel
            </button>
            <button type="button" className="button primary small" onClick={confirm}>
              {review.collection
                ? "Collect records"
                : review.control?.kind === "fill"
                  ? "Type in window " + review.tiles[0].number
                  : "Confirm action"}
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
            {feedback.failed ? <X size={15} /> : <Check size={15} />}
            <span>{feedback.message}</span>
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
