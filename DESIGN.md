---
name: Aperture
description: A precise local browser workspace for people and agents.
colors:
  primary: "#2d3730"
  primary-hover: "#17251c"
  ink: "#28332d"
  muted: "#596956"
  canvas: "#f7f8f6"
  surface: "#ffffff"
  surface-soft: "#f6f8f4"
  rail: "#f0f3ed"
  selection: "#e1e8da"
  selection-ink: "#2b442c"
  rule: "#e0e5de"
  control-border: "#cbd3c9"
  live: "#287969"
  live-soft: "#e6f1ec"
  positive: "#21614f"
  positive-soft: "#e1f0e7"
  warning: "#825b24"
  warning-soft: "#fcf0d9"
  danger: "#a43f34"
typography:
  headline:
    fontFamily: "-apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "20px"
    fontWeight: 650
    lineHeight: 1.35
    letterSpacing: "-0.025em"
  title:
    fontFamily: "-apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "16px"
    fontWeight: 630
    lineHeight: 1.4
    letterSpacing: "-0.015em"
  body:
    fontFamily: "-apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "14px"
    fontWeight: 400
    lineHeight: 1.6
  label:
    fontFamily: "-apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "12px"
    fontWeight: 550
    lineHeight: 1.4
  code:
    fontFamily: "SFMono-Regular, Consolas, Liberation Mono, monospace"
    fontSize: "11px"
    fontWeight: 400
    lineHeight: 1.65
rounded:
  compact: "5px"
  row: "6px"
  control: "7px"
  notification: "5px"
  dialog: "12px"
spacing:
  compact: "8px"
  control: "12px"
  section: "16px"
  comfortable: "24px"
  page: "30px"
components:
  button-primary:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.surface}"
    rounded: "{rounded.control}"
    padding: "8px 12px"
  button-primary-hover:
    backgroundColor: "{colors.primary-hover}"
    textColor: "{colors.surface}"
  button-secondary:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    rounded: "{rounded.control}"
    padding: "8px 12px"
  text-input:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    rounded: "{rounded.control}"
    padding: "8px 10px"
  badge-positive:
    backgroundColor: "{colors.positive-soft}"
    textColor: "{colors.positive}"
    rounded: "{rounded.compact}"
    padding: "2px 7px"
  nav-active:
    backgroundColor: "{colors.selection}"
    textColor: "{colors.selection-ink}"
    rounded: "{rounded.row}"
    padding: "9px 10px"
---

# Design System: Aperture

## Overview

**Creative North Star: "The browser editing desk"**

Aperture uses familiar desktop controls, light mineral surfaces and precise rules to keep attention on browser work. Graphite actions establish hierarchy; muted teal identifies control and live state. Density supports sustained use at a desk.

The visual system is implemented in [styles.css](src/ui/styles.css). Its first workspace composition is recorded separately in the [surface brief](.impeccable/surfaces/src-ui-app-tsx.md). This document describes the shipped interface, rather than a new visual direction.

**Key Characteristics:**

- Stable rows and clear selection.
- Compact, readable controls.
- Real page content and evidence lead the interface.
- State changes remain visible in place.

## Colors

Graphite and warm mineral neutrals carry the interface. Muted teal supports active control; semantic green, amber and red distinguish outcomes.

### Primary

Graphite is used for primary actions. The darker hover state gives direct feedback. Muted teal marks takeover, links and keyboard focus.

### Neutral

White is the working surface. The mineral rail and soft surfaces distinguish navigation, toolbars and inspection areas without repeated floating cards. Rules divide adjacent work areas. Muted text remains legible on selected rows as well as white surfaces.

**The State Evidence Rule.** A status color accompanies an actual status label; color never supplies the only explanation.

## Typography

The platform system sans is used throughout. The compact scale keeps navigation, controls and research records consistent with desktop applications. Monospace is reserved for code, references and version data.

The base size is defined by the body token. Workspace headings use the headline token, section headings the title token, and controls the label token. Compact metadata ranges from 9–11px in the shipped interface. Paragraphs are bounded to approximately 40–70 characters where the surrounding task permits. Counts, timestamps and resource measurements use tabular numerals.

## Layout

The desktop shell has a 184px rail. The browser workspace uses a 246px profile list, a flexible viewer and a 292px inspector. At widths above 1600px these fixed columns widen modestly. Tables prioritize record text and expose horizontal scrolling when needed.

At 1180px and below, the inspector moves beneath the viewer. At 900px the navigation rail becomes an icon rail. At 620px navigation becomes a compact top strip and profiles, viewer and inspector stack vertically. Form controls and key actions remain available in the narrow layout.

The profile editor is a focused side drawer. Collection deletion uses inline confirmation. Native details elements reveal technical configuration and evidence progressively.

The input pacing toolbar wraps its choice, effective result and website-saving action as width narrows. Website rule editors remain in flow, with flexible hostname and mode columns, wrapping hostnames and wrapping action rows. Keep the effective source and Save/Cancel controls visible when the workspace stacks.

Tasks uses a 260px saved-task list and a flexible detail area, with a 220px list at 1180px and below. At 620px and below, the selected task replaces the list and All tasks returns to it. Configuration fields become a single column at 900px. Run records scroll inside their table boundary; essential actions and status remain in the surrounding flow.

## Elevation & Depth

Adjacent workspace regions use borders and tonal surfaces. Soft offset shadows are reserved for the actual browser preview, menus and dialogs. They explain layering rather than decorate every container. Pending commands keep the workspace in place. Routine browser input does not add a progress row.

The preview uses a small downward shadow; the profile drawer casts a lateral shadow into its backdrop. Exact shadow and motion definitions live in the design sidecar.

## Shapes

Controls use the control radius. Compact badges and references use the compact radius; notifications and focused dialogs use the larger radii. Circles indicate small live or recording states, alongside explanatory text. Lucide line icons provide the common icon vocabulary.

## Components

- **Primary and secondary buttons:** consistent spacing, visible hover and focus states, and disabled states reflecting actual availability.
- **Profile rows:** saved identity, selected engine, running state and a separate launch action. Saved profiles are persistent; display mode belongs to launching a session. Avoid nested interactive elements.
- **Live viewer:** real page imagery stays separate from the trusted interface. Takeover changes the controller label and reveals manual input controls only after acknowledgment.
- **Inspector:** Details, Inspect, Collect and Write use the same field vocabulary. Verification language describes what is actually checked.
- **Evidence rows:** collections carry source, capture time and completeness; operations show pending, confirmed or uncertain outcomes without invented success.
- **Forms:** visible labels, associated supporting descriptions, native select controls and explicit validation. Secret values remain absent from public summaries.
- **Feedback:** local loading skeletons, specific errors and dismissible notifications in an in-flow feedback strip below the app header. Browser lifecycle controls state Starting browser or Stopping browser within their existing layout while awaiting acknowledgement. Ordinary clicks and typing need no generic Working strip. Feedback never overlays manual input or browser controls. No fabricated profiles, metrics, progress or result counts.

The manual-control reveal is the principal authored transition, at 180ms. Button state feedback uses 160ms transitions. Reduced-motion preferences suppress nonessential motion.

There are no decorative shipping raster assets. Browser previews, screenshots and recordings are generated from actual sessions. Lucide icons are package-provided vectors; no generated illustrations or stock imagery are used.

### Input pacing and website rules

One native Input pacing select above the live viewer offers Use website rules, Fast and Natural. The controls reuse the established fields, buttons, mineral surfaces and compact type; the [surface brief](.impeccable/surfaces/input-pacing.md) records their placement and scope.

**The Pacing Source Rule.** Keep the effective mode and its source beside the choice. Emphasize the mode with ink and weight; show temporary override, website rule or profile default in muted text. Announce result changes politely.

**The Deliberate Persistence Rule.** Temporary pacing and saved website rules use separate actions. Reveal the current-site editor in flow and require Save website rule to persist it. Explain when a current override remains active after saving. Settings exposes each saved hostname, scope and mode with labeled edit and remove controls.

**The Pinned Draft Rule.** The current-site editor keeps its original hostname visibly fixed until saved or cancelled, even when the browser navigates. Page changes must not retarget the open draft.

Opening the current-site editor focuses Website pacing; opening a Settings editor focuses Website. Successful saving or cancellation restores focus to the current-site action or Add website rule. Use native labels and visible focus, associate the pacing choice and editable hostname with their help and errors, and present local errors as alerts. Disable the pacing choice while a command is pending or human control is unavailable.

### Tasks and saved results

Tasks inherits the same compact buttons, native fields, rules and system type. Task selection leads to configuration, Run history, progress and records. Configuration stays in flow; native details expose advanced configuration and result limitations. The Records, Activity and Compare with baseline tabs support arrow keys, Home and End. Source values preserve whitespace and Unicode; record provenance and missing values remain explicit.

**The Saved Progress Rule.** Keep export available for acknowledged records during active, paused and terminal Runs. Label an in-progress export as a snapshot. Acceptance is a separate review action, with an explicit acknowledgement for partial results.

**The Recovery State Rule.** Offer Resume only for paused or waiting-human Runs. Preserve an uncertain outcome as a terminal result with its limitations and saved records visible; its status never implies a successful write.

### Engine and connection evidence

Settings presents engine descriptions, reported availability, qualification, version and capabilities together. The session inspector shows reported engine family, qualification and keychain mode when supplied by the runtime. These are factual metadata, using ordinary labels rather than promotional badges. Credential creation exposes its scope and lifetime; a newly issued secret appears only after the deliberate action. Diagnostic preview precedes export and keeps errors in flow.

**The Engine Qualification Rule.** Availability and qualification answer separate questions. Show the runtime's qualification beside availability, and preserve testing, legacy and experimental limits in the displayed value.

## Do's and Don'ts

- Do retain familiar desktop affordances and the compact system type scale.
- Do show the active identity, controller and actual outcome in place.
- Do keep evidence and settings readable at narrow widths.
- Do preserve keyboard focus and reduced-motion behavior.
- Don't replace actual page content with a mock browser or invented metrics.
- Don't use color as the only indication of state.
- Don't add decorative cards, gradient text or display typography to operating surfaces.
- Don't imply that a successful click proves a website committed an operation.
