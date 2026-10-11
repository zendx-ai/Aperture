import type { ReactNode } from "react";
import { useClient, type PendingTarget, type CommandDraft } from "./client";

export function PendingLabel({
  target,
  type,
  children,
}: {
  target: PendingTarget;
  type?: CommandDraft["type"];
  children: ReactNode;
}) {
  const { stillWorkingTarget } = useClient();
  return stillWorkingTarget(target, type) ? <span role="status">Still working</span> : children;
}
