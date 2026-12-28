# Plan browser work by voice

Use **Windows** for a request you want to watch. For repeated collection across many pages, save a [Task](tasks.md) first. You can start it by name from the same command box. To find this page in the app, search for “voice” in **Pages & profiles** or choose **Settings → Windows and voice → Open Windows**.

## First workflow

1. Open **Windows → Open practice pair**. If you have one free slot, stop an unused session first.
2. For a simple capture, choose **Collect → All windows → Articles → Review collection**. To try a plan instead, say or type `All windows, scroll down then collect articles`.
3. Check the two destinations. Choose **Collect records** for a capture. For a sequence, **Edit request** lets you fix a name or number and **Run plan** sends each step in order.
4. Open each result to see the saved records. The badges show the records added, duplicates and any limits. An empty result does not prove the page contained no records.

![Reviewing two collection steps across four synthetic research windows](assets/voice-plan.jpg)

The local command parser handles up to eight steps. Use “then”, “然后”, “然後” or the word shown under **Examples → Across windows**. You can also type a semicolon followed by a space. A step without a new target keeps the previous one. Use explicit numbers when switching windows. A recording uses the windows present when you began speaking. Changing the selected window during capture cancels the recording.

| Say or type | What to review |
| --- | --- |
| `Windows 1 and 3, collect articles then collect links` | Both collections run on both windows. Each capture creates its own result. |
| `Window 1, show controls then window 2, show controls` | Check the exact page labels before using them for input. |
| `Window 2, type redwood into Search products then click Search then wait for Results then collect rows` | Use a page with these labels. Confirm the field, replacement and button separately. |
| `Window 1, hover over Details then choose South in Region` | Use a standard single-choice menu with one enabled option of that name. |
| `Window 2, open example.org then collect headings` | Confirm the URL and the returned page before saving. |
| `All windows, check for Updated then collect articles` | A failed check stops the plan before collection. Use “wait for” if content is still loading. |
| `所有窗口，向下滚动，然后采集文章` | Scroll and collect from all open windows. |

A check looks for visible text in the main document for up to 750 ms. A wait allows up to ten seconds per window. Use literal text and respect case. A text match alone cannot prove a form submission succeeded. Each collection is limited to 100 matches per window. For fields, pagination, deduplication across pages, comparison and work outside the interface, use [Tasks](tasks.md) and the [agent workflow](agents-setup.md).

Aperture checks the full group before starting. It stops when a command fails or a window changes unexpectedly. **Esc** stops future actions. Review saved results and **Activity** before retrying because a sent action may have finished. A navigation or labeled action inside a plan can require another confirmation. The microphone cannot answer that confirmation.

## Assign a saved connection

Create approved connections in **Proxies** first. Keep account credentials, provider keys and login details out of speech and the command box. The commands below work with no live windows. Substitute your own saved names or exact IDs. The sample IP is reserved for documentation.

| Command | Effect after review |
| --- | --- |
| `Assign static proxy Office to profile Research with IP 203.0.113.7` | Saves Office and requires this address to match a fresh check before launch. You can supply an IPv6 address instead. |
| `Assign dynamic proxy Office to profile Research` | Saves Office with provider-managed addressing. The provider decides how long an address lasts. |
| `Start profile Research` | Opens the saved profile with its engine, start page and connection rules. |
| `Run task Headlines` | Queues the saved recipe at the reviewed revision. Choose **View run** to inspect the Run in Tasks, resolve attention or cancel. |

The profile must be stopped. Use one request per assignment, launch or task. Choose **Open profile** after saving an assignment to check the result. In the profile editor, **Proxy & IP** takes you straight to these settings. Ambiguous names, incomplete inventories, a changed connection or a changed profile require a fresh review. Review the current connection, the new endpoint and the expected address. Switching to a dynamic connection cannot remove an existing fixed-IP rule. To deliberately remove the rule, use the profile editor. Strict country checks remain independent. The launch check cannot guarantee the address later in the session. See [provider coverage and static IPs](proxy-pools.md).

![Reviewing a saved connection, stopped profile and fixed exit requirement before saving the assignment](assets/voice-connection.jpg)

## Request a plan in your own words

With a planner configured, choose **Assistant** beside the command box. It starts with the selected window. For work across windows, choose **All windows** from the assistant scope menu. Only existing window numbers are available. Name individual windows in the request when you need a subset.

Try “Take the articles from both windows, then save the links only from window two.” Check the proposed order and every destination, especially where a later step targets fewer windows. A model can omit a window or infer the wrong intent. **Edit request** lets you rephrase before any action. **Cancel** discards the proposal. Turn off **Assistant** to use the direct grammar.

When a request begins with a recognized shortcut followed by a connector and another clause, Aperture checks that the proposal contains enough steps. A shorter proposal stops before approval and leaves your request available to edit. This catches some missed instructions. It cannot establish that a free-form plan covers the full intent.

The assistant gets your request, language, selected number and allowed window numbers. It does not automatically receive screenshots, URLs, cookies, page bodies or form values. Anything you put in your request is part of that text. To help the model identify a control, enable **Review control names to share for this request**. Inspect the proposed list of up to 24 labels from the selected top document before sending. A label can itself contain private or misleading text. A hosted Freefall provider requires a separate review of the outgoing request. A loopback server that you configure may relay data elsewhere.

Proposals have no access to workspace commands or system tools. Use the exact management commands above for profiles, tasks and connections. Check a page before clicking a control. Sensitive fields, embedded controls, ambiguous matches and incomplete inspection require direct interaction in **Browser**.

## Install the optional local planner

On macOS or Linux, use a trusted source checkout with Node, Go, Python 3.9+, Git, CMake and a C++ compiler. Stop any controller already using your workspace. These commands install the local recognizer and a CPU-only planner, then start Aperture.

```sh
npm run setup:assistant
npm run start:assistant
```

Setup downloads the [Qwen3 4B Instruct Q4_K_M weights](https://huggingface.co/unsloth/Qwen3-4B-Instruct-2507-GGUF/tree/a06e946bb6b655725eafa393f4a9745d460374c9) (2.50 GB), verifies the pinned SHA-256 and builds [llama.cpp](https://github.com/ggml-org/llama.cpp/tree/a7309679fed956cbe27856a5e013835b8c658db5). Allow additional disk space for the build and several GB of available RAM. Setup also verifies two speech models, the 148 MB base model and the 574 MB [Large v3 Turbo Q5 model](https://huggingface.co/ggerganov/whisper.cpp/tree/5359861c739e955e79d9a303bcbc70fb988958b1). The source launcher uses the smaller model for English and Mandarin. Other languages and automatic detection use Turbo for original-language speech. Translation uses the base model because [Turbo is designed for transcription](https://github.com/openai/whisper#command-line-usage). This brings the combined download to about 3.2 GB.

The launcher uses a loopback server, a per-launch key and no web interface. Exiting the launcher normally stops both processes. For the development desktop host, run `npm run desktop:assistant`. These optional binaries and weights are excluded from releases.

For a separately managed OpenAI-compatible server, set the launch environment instead. The direct endpoint must use HTTP, a literal loopback address, an explicit port and the path below. It must accept a JSON schema response format. Use an absolute path to an owner-only key file if authentication is required.

```sh
export APERTURE_VOICE_PLANNER_URL=http://127.0.0.1:8080/v1/chat/completions
export APERTURE_VOICE_PLANNER_MODEL=local-model
export APERTURE_VOICE_PLANNER_KEY_FILE=/absolute/private/planner.key
aperture serve
```

Check **Settings → Windows and voice**. “Configured” means that the settings are valid. Test a request to check that the model is actually ready. If a plan times out, use a direct command. No planner starts by default.

## Use a Freefall provider

Aperture studied [Freefall’s window planning and provider architecture](https://github.com/walidboulanouar/freefall/tree/a77b9499a4286cd9ce2b0c9aadf0e7e2f35309ff). The optional bridge imports the actual `freefall.providers` text adapter from a separately installed Python 3.11+ environment on macOS or Linux. It uses isolated Python mode, so Freefall and the provider dependencies must be installed in that environment. The desktop app alone may not expose such an interpreter.

For a local server that supports streaming chat completions, use the same loopback URL and optional key file as above, then set the provider and interpreter. Replace the model name and path with your installation.

```sh
export APERTURE_FREEFALL_PYTHON=/absolute/path/to/freefall/.venv/bin/python
export APERTURE_VOICE_PLANNER_MODEL=freefall:openai-compatible:local-model
aperture serve
```

The local adapter choices are `openai-compatible`, `ollama`, `lmstudio` and `vllm`. The adapter joins a complete response before review. It rejects interrupted streams, partial output and invalid plans. The model must understand the request language and produce the required JSON.

The optional hosted text adapters are `openai`, `anthropic`, `gemini`, `openrouter`, `deepseek` and `vercel`. These require an explicit `freefall:vendor:model`, a private provider key file, `APERTURE_VOICE_PLANNER_ALLOW_HOSTED=1` and an unset planner URL. Only the provider’s standard destination is used. Check service terms, data handling and charges before enabling one. This path does not inherit account logins or provider keys from the shell. Adapter availability depends on the installed Freefall version. The local compatible adapter has been tested. Hosted accounts have not been qualified.

## Scope and language

Aperture follows [Freefall’s named language registry](https://github.com/walidboulanouar/freefall/blob/a77b9499a4286cd9ce2b0c9aadf0e7e2f35309ff/src/freefall/audio/languages.py). The picker includes English, Mandarin, Spanish, French, German, Portuguese, Arabic, Hindi, Japanese, Korean, Russian, Italian, Dutch, Polish, Turkish and Ukrainian. Use **Other languages and regions** for an additional language tag, such as `es-MX`. Actual transcription and interpretation depend on the recognizer and model. See [speech privacy and setup](windows.md#local-speech).

**Examples** shows commands for the selected language. The named languages have shortcuts for scrolling, collecting articles or links, inspecting controls and managing saved resources. Select an example to put its text in the command box. Check the window numbers and press Enter when ready.

You can combine the short browser commands in each named language. For example, say `Dans toutes les fenêtres, collecte les articles puis collecte les liens`. The review should show two steps for the same windows. All parts must match supported commands in the same language when you use a localized connecting word. If one part does not match, edit the text or choose an example. A saved profile, connection or task always needs its own request.

English and Mandarin include a larger direct command vocabulary. For natural-language goals, the assistant proposes a common English action format. Review names, numbers and labels in the displayed plan.

The integration works inside the trusted Windows view. It does not run Freefall’s desktop executor, continuous screen or microphone stream, system-wide shortcuts, pixel gestures, desktop overlays, live vendor sessions or account login flows. Other apps and browser windows outside Aperture are out of scope. The [agent skills](agents-setup.md) use the controller directly without microphone access.
