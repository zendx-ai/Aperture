export interface TaskLocator {
  frames?: string[];
  shadow?: "open";
  selector: string;
}

export interface PickPoint {
  x: number;
  y: number;
  pageId: string;
  docKey: string;
  previewFrameId: string;
}

export interface PickCandidate {
  locator: TaskLocator;
  kind: string;
  label: string;
  description?: string;
  matchCount: number;
  frameStepsCount?: number[];
  framesUnique: boolean;
  sensitive?: boolean;
}

export interface PickFieldSuggestion {
  name: string;
  locator: TaskLocator;
  read: "text" | "value" | "attribute";
  attribute?: string;
  matchCount: number;
  sample?: string;
}

export interface PickRowSuggestion {
  locator: TaskLocator;
  count: number;
  previews: string[];
  fields: PickFieldSuggestion[];
  frameUnique: boolean;
}

export interface PickResult {
  sessionId: string;
  pageId: string;
  docKey: string;
  previewFrameId?: string;
  origin: string;
  tag: string;
  role?: string;
  accessibleName?: string;
  inShadow?: boolean;
  frames?: string[];
  sensitive?: boolean;
  candidates: PickCandidate[];
  rowSuggestions: PickRowSuggestion[];
}

export interface ScreencastFrame {
  type: "frame";
  pageId: string;
  docKey: string;
  frameId: string;
  origin: string;
  width: number;
  height: number;
  deviceScaleFactor: number;
  pageScaleFactor: number;
  offsetTop: number;
  scrollX: number;
  scrollY: number;
  mimeType: string;
  data: string;
}

export interface ScreencastInput {
  type:
    | "mouseDown"
    | "mouseMove"
    | "mouseUp"
    | "wheel"
    | "keyDown"
    | "keyUp"
    | "imeSetComposition"
    | "imeCommit"
    | "imeCancel";
  pageId: string;
  docKey: string;
  frameId: string;
  width: number;
  height: number;
  x?: number;
  y?: number;
  button?: "left" | "middle" | "right" | "none";
  buttons?: number;
  clickCount?: number;
  deltaX?: number;
  deltaY?: number;
  key?: string;
  code?: string;
  text?: string;
  modifiers?: number;
  keyCode?: number;
  selectionStart?: number;
  selectionEnd?: number;
}

export interface RetentionKindPreview {
  eligibleCount: number;
  oldestAt?: string;
  newestAt?: string;
  cutoffAt: string;
}

export interface RetentionProtectedBucket {
  kind: string;
  reason: string;
  count: number;
}

export interface RetentionPreview {
  previewId: string;
  cutoffAt: string;
  policyRevision: number;
  policy: import("./wave3.types").RetentionSettings;
  operations: RetentionKindPreview;
  runs: RetentionKindPreview;
  artifacts: RetentionKindPreview;
  protected: RetentionProtectedBucket[];
}

export interface RetentionCounts {
  operations: number;
  runs: number;
  artifacts: number;
}

export interface RetentionSkippedItem {
  kind: string;
  id: string;
  reason: string;
}

export interface RetentionPrune {
  previewId?: string;
  operationId: string;
  cutoffAt: string;
  policyRevision: number;
  deleted: RetentionCounts;
  skipped?: RetentionSkippedItem[];
  tombstonesKept: number;
}
