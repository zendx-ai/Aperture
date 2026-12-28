# Work across browser windows

Each tile in **Windows** shows the active tab of one live Aperture session. Selecting a tile chooses where an unqualified command goes. It never takes control from another person, an agent or an external client.

## Try two windows

1. Open **Windows** in the sidebar or the narrow-screen page selector.
2. Choose **Open practice pair**. With one free slot, the button opens a single practice window. The practice pages use temporary Chrome sessions and synthetic data.
3. Type `Window 2, scroll down` and press **Enter**. Look for the highlighted tile and the result naming window 2.
4. Choose **Collect**, select **All windows** and **Articles**, then choose **Review collection**. You can also type `All windows, collect articles`. Check the window names and site addresses, then choose **Collect records**. Each result opens its own collection. Check the number saved, duplicates and coverage before exporting.
5. Use the arrow on a tile to open it in **Browser**. To close a window you control, choose **Stop** beside its address and confirm the window number and name. In the compact grid, select a window first. **Keep running** cancels. Save a Quick session as a profile before stopping if you need its website state.

The address normally hides query values and fragments. Focus the field to inspect the complete address. To compare two destinations side by side, use the eye button on each applicable address bar. Hide them again before sharing your screen. To review an agent-owned window, open it in Browser and check the controller before taking over.

![Four live research windows in a two-by-two layout with a numbered address bar and command box](assets/workspace-windows.jpg)

The example shows four local reading and catalog pages. The practice pair uses the built-in practice pages. For empty results, check the capture limits. If a text or node limit omitted content, choose a narrower selector in **Browser**.

## Plan work across windows

Say or type **“All windows, scroll down then collect articles”**. Review the destinations and choose **Run plan**. Add up to eight steps, use a saved task by name, or assign a saved connection before starting a browser. For a request in your own words, enable the optional planning assistant.

See [voice workflows and Freefall integration](voice-workflows.md) for exact commands, language coverage, provider setup and privacy controls.

## Choose a destination

- Click a tile’s name or preview to select it. The preview is an image. Use the address bar, navigation buttons or a command to operate the active page. Open **Browser** for direct interaction, dialogs, a control handoff or a write proposal.
- **Quick session** uses the workspace default engine. **Start profile** lists stopped, saved profiles. A maintenance operation can occupy a slot without showing a tile. Change **Settings → Local capacity** if your computer can support more live sessions.
- The arrow beside **Quick session** offers **Save bandwidth** for one window. To give each window its own exceptions, set [Page loading](page-loading.md) on each stopped profile before starting the group.
- With at least three sessions, **Fit windows** shares the available height between rows. **Large previews** gives each tile more space. Small screens show two columns and controls for the selected window. Scroll to reach additional rows.
- **Pause previews** leaves the browsers running. Hidden views stop requesting frames. **Economy** refreshes less often. A failed preview can be retried without repeating the last action. If the browser changes pages on its own, the tile refreshes its page details before displaying the new image.
- Window numbers stay with live sessions in this interface while it is open. A vacant number can be reused. Confirm the profile and site before sending a new command. Agents use session IDs and grants.

## Voice control

Choose **Settings → Windows and voice**, or the sliders beside the command box. Choose a named language, automatic detection or a supported regional code. Browser speech uses the browser’s default locale for automatic mode. Speech source, language, translation, spoken status and preview refresh are saved immediately in this browser for the current workspace address. They are separate from workspace defaults. A changed address or blocked local storage can reset these preferences.

![Windows and voice in Settings with speech source, language, local setup and preview frequency](assets/workspace-voice.jpg)

Choose the microphone and wait for **Listening**. Speak a command or a sequence. Pause briefly or click the microphone again to finish. For a longer request, hold **Space** outside interactive controls. Local recording waits through pauses until you release the key. A recording that exceeds 20 seconds is cancelled. Browser speech may finish earlier. Press **Esc** to cancel. The first microphone request may require permission from the browser or operating system. Keep Aperture in the foreground. If the permission prompt moves focus elsewhere, return to Windows and start a fresh command after granting permission.

Open **Examples** for commands in the selected language. Choose a command to edit it before running. **Across windows** includes commands with two steps and shows how to link them in that language. If a recording fails before a final transcript arrives, your typed draft stays in the command box. If the words are wrong, correct them before trying again.

**Speak status on this device** uses an available local voice to announce readiness, completion or a problem. It never reads page text, names, field values or planner output aloud. Only the final transcript is considered. Audio from the room can be misheard, so check the displayed destination, text and site before confirming. Never dictate credentials, verification codes or private data.

| Intent | Examples | What happens |
| --- | --- | --- |
| Select a session | `Window two`, `Next window`, `切换到窗口二` | Updates the selected tile. |
| Scroll | `Scroll down`, `Window 2, scroll left`, `第二个窗口，向下滚动` | Scrolls the active tab. |
| Work across sessions | `Windows 1 and 2, scroll down`, `All windows, collect links` | Runs in order on the named sessions. Scrolling, collection, control inspection and text checks support several windows. |
| Navigate | `Window 1, open example.org`, `Go back`, `Go forward`, `Reload` | Asks you to review before navigating. Use HTTP or HTTPS addresses without embedded credentials. |
| Work with tabs | `New tab`, `Next tab`, `Previous tab` | Moves through one session’s tabs in opening order. Dragging a tab in Chrome does not renumber the windows or change that order. |
| Inspect controls | `Window 1, show controls`, `窗口二，列出操作` | Lists up to 16 distinct labels from a bounded observation. |
| Operate a labeled control | `Click Search`, `Type redwood into Search`, `在搜索框输入松树` | Requires a unique match and confirmation. Typing replaces ordinary text or search field contents. Use Browser for sensitive fields. |
| Check text | `Wait for Results`, `Window 2, check for Forecast` | Waits up to ten seconds or checks briefly for visible text. |
| Point and choose | `Hover over Details`, `Choose South in Region` | Reviews the named control and checks it again before input. Selection requires one exact, enabled option label. |
| Save visible content | `Collect articles`, `Collect links`, `Collect rows`, `Collect headings`, `Collect content` | Review before saving up to 100 matches per window. Each window creates its own collection. |

For clicks, text entry, hovering and selection, use a unique control in the main document on the displayed site. Aperture checks the label, identity and origin again after confirmation. It also verifies the reviewed control before sending input, including after focus or pointer movement. Open **Browser** to use embedded controls or review a page with incomplete coverage. A site can still change what a control does. Check the result before retrying.

Speech recognition sometimes adds a period to a label. For a spoken control label, Aperture considers the label with and without one final period. If both match separate controls, open **Browser** to choose. Review shows the actual page label. Typed labels, dictated field contents and URLs keep their punctuation.

A typed command uses the selection at submission. Speech uses the windows present when listening began. Changing the selection during speech, leaving Windows or losing the connection cancels pending speech. When a session, active page, document or control grant changes, inspect it again before retrying. A late transcript cannot follow a recycled window number.

A group command checks the whole group before starting. If a later window becomes unavailable, earlier work can already have completed. Cancellation stops remaining actions. It cannot undo an action already sent. Inspect the per-window results or **Activity** before trying again.

## Local speech

When the larger model is selected, Aperture requests eight recognition threads if the controller has at least eight logical processors available to Go. Smaller allocations and the base model keep the recognizer’s default. The local recognition deadline is 45 seconds. An interrupted or timed-out request does not switch to an external provider.

Local speech is the default provider. Original-language transcription is the default. If enabled, local translation to English can alter names or meaning. Translated window commands require a review. Assistant requests use the original language. The optional source installer requires Git, CMake, Python 3.9 or newer and a C++ compiler on macOS or Linux. From the checkout, after [installing the project](../README.md#quick-start), stop the existing service and run the following commands.

```sh
npm run setup:voice
npm run start:voice
```

Setup downloads the pinned [multilingual base model](https://huggingface.co/ggerganov/whisper.cpp/tree/5359861c739e955e79d9a303bcbc70fb988958b1) (148 MB), checks its SHA-256 digest and builds [whisper.cpp](https://github.com/ggml-org/whisper.cpp/tree/c331e9ca30b539cb5104150cabd654b6d6cd011c). Files stay in the checkout’s ignored `build/voice-local` directory. Repeating setup verifies an existing installation. If verification fails, move that directory aside before running setup again. On macOS, `npm run desktop:voice` launches the development desktop host with those files.

For additional languages, [the assistant setup](voice-workflows.md#install-the-optional-local-planner) includes a larger speech model. For a separately installed recognizer, set the following variables in the environment that starts the controller. Use absolute paths and a trusted executable that accepts the WAV on standard input and returns plain text on standard output. A multilingual model is required for Mandarin.

```sh
export APERTURE_VOICE_MODEL=/absolute/path/to/ggml-base.bin
export APERTURE_WHISPER_CLI=/absolute/path/to/whisper-cli
aperture serve
```

To use an additional transcription model for languages other than English or Mandarin, set `APERTURE_VOICE_LARGE_MODEL` to its absolute path. Translation continues to use the original model. A missing configured model reports an error. The CLI path is optional when `whisper-cli` is on PATH. Restart after changing the environment. Aperture accepts up to 20 seconds of mono audio per command. Its local controller pipes the audio to one recognizer at a time. The shipped capture flow has no recording library or transcript history. A command can still change a page, create an activity receipt, or save records in the private workspace. A separate executable is trusted code on your machine.

## Browser speech and recovery

**Browser speech** is optional. The browser may send audio to its own provider. Aperture asks for consent before the first use in each Windows view. It never switches to that provider after a local failure.

| Symptom | What to do |
| --- | --- |
| Local speech unavailable | Check both paths and restart the controller. Check microphone permission in a supported local browser. The microphone button also opens setup guidance. |
| Permission denied or no audio | Review microphone access for the app or browser and the selected input device. Type a command while resolving it. |
| No speech or wrong words | Check the language and model. Shorten the command, use a window number and speak after **Listening** appears. |
| Ambiguous label or changed page | Use **Show controls** again or open the session in **Browser**. Avoid retrying a consequential action without checking its result. |
| Another controller or a pending dialog | Open **Browser** to inspect control and attention. A group command will not silently skip an ineligible session. |
| Service interrupted | Reconnect, recheck the live windows and issue a new command. A pending confirmation is discarded. |

For multi-page collection, explicit field mappings, resuming or comparing results, use [Tasks](tasks.md). For automated use, follow the [agent workflow](agents-setup.md#keep-work-on-the-intended-page).
