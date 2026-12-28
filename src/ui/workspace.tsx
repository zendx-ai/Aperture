import { useClient } from "./client";
import { occupied } from "./common";
import { useCallback, useState } from "react";
import type { BrowserAction, Profile, WorkspaceState } from "../shared/types";
import { resolveProfileEngine } from "./profile-engine";
import type { Selection } from "./workspace.types";
import { ProfilePane } from "./workspace.profiles";
import { BrowserDesk } from "./workspace.desk";
import { WorkspaceInspector } from "./workspace.inspector";
import { DetailsPanel } from "./workspace.details";
import { InspectPanel } from "./workspace.inspect";
import { CollectPanel } from "./workspace.collect";
import { WritePanel } from "./workspace.write";
interface Props {
  state: WorkspaceState;
  selectedProfileId: string | null;
  revealAccountsFor?: string;
  selectedSessionId: string | null;
  onSelectProfile: (id: string) => void;
  onSelectSession: (id: string, profileId: string) => void;
  onEdit: (profile: Profile) => void;
  onDelete: (profile: Profile) => void;
  onCreate: () => void;
  onStart: (profile: Profile) => Promise<void>;
  onPractice: () => Promise<void>;
  practiceStarting: boolean;
  onManageRules: () => void;
  openCollection: (id: string) => void;
}
export function Workspace({
  state,
  selectedProfileId,
  revealAccountsFor,
  selectedSessionId,
  onSelectProfile,
  onSelectSession,
  onEdit,
  onDelete,
  onCreate,
  onStart,
  onPractice,
  practiceStarting,
  onManageRules,
  openCollection,
}: Props) {
  const { execute, pendingTarget } = useClient();
  const busy = pendingTarget({
    profileId: selectedProfileId ?? undefined,
    sessionId: selectedSessionId ?? undefined,
  });
  const profile = state.profiles.find((item) => item.id === selectedProfileId);
  const revealAccounts = !!profile && profile.id === revealAccountsFor;
  const matchingSessions = state.sessions
    .filter((item) => item.profileId === selectedProfileId)
    .sort((a, b) => b.startedAt.localeCompare(a.startedAt));
  const session =
    state.sessions.find(
      (item) => item.id === selectedSessionId && item.profileId === selectedProfileId,
    ) ??
    matchingSessions.find(occupied) ??
    matchingSessions[0];
  const live = session?.status === "running" && !session.cleanupPending;
  const reserved = !!session && occupied(session);
  const human = live && session.control === "human";
  const page = session?.pages.find((item) => item.id === session.activePageId);
  const engine = profile
    ? resolveProfileEngine(state.engines, profile, state.profileEngines)
    : state.engines.find((item) => item.id === session?.engine);
  const reportedVersion = session?.engine === engine?.id ? session?.engineVersion : null;
  const engineVersion = live ? reportedVersion : (engine?.version ?? reportedVersion);
  const selection: Selection = {
    profile,
    session,
    live,
    reserved,
    human,
    page,
    engine,
    engineVersion,
  };
  const [actCount, setActCount] = useState(0);
  const [previewRevision, setPreviewRevision] = useState(0);
  const onPreview = useCallback(() => setPreviewRevision((value) => value + 1), []);
  const onAction = useCallback(() => {
    setActCount((value) => value + 1);
    onPreview();
  }, [onPreview]);
  async function act(action: BrowserAction) {
    if (!session || !human || busy) return;
    const expectedTarget =
      page && (action.type === "pointer" || action.type === "type" || action.type === "press")
        ? { generation: session.generation, pageId: page.id, revision: page.revision ?? 0 }
        : undefined;
    const result = await execute({
      type: "session.act",
      sessionId: session.id,
      expectedTarget,
      action,
    });
    if (result) onAction();
    return result;
  }
  const welcome = !profile && !session;
  const profiles = (
    <ProfilePane
      key="profiles"
      welcome={welcome}
      state={state}
      selectedProfileId={selectedProfileId}
      selectedSessionId={session?.id}
      onSelectProfile={onSelectProfile}
      onSelectSession={onSelectSession}
      onCreate={onCreate}
      onStart={onStart}
    />
  );
  return (
    <div className={welcome ? "browser-welcome" : "browser-workspace"}>
      {!welcome && profiles}
      <BrowserDesk
        state={state}
        selection={selection}
        onEdit={onEdit}
        onStart={onStart}
        onCreate={onCreate}
        onPractice={onPractice}
        practiceStarting={practiceStarting}
        onManageRules={onManageRules}
        act={act}
        previewRevision={previewRevision}
        onAction={onAction}
        onSelectSession={onSelectSession}
      />
      {welcome ? (
        profiles
      ) : (
        <WorkspaceInspector
          revealDetails={revealAccounts}
          details={
            <DetailsPanel
              revealAccounts={revealAccounts}
              selection={selection}
              proxies={state.proxies}
              onEdit={onEdit}
              onDelete={onDelete}
              onSelectProfile={onSelectProfile}
            />
          }
          inspect={<InspectPanel selection={selection} act={act} actCount={actCount} />}
          collect={
            <CollectPanel state={state} selection={selection} openCollection={openCollection} />
          }
          write={
            <WritePanel
              key={session?.id}
              state={state}
              selection={selection}
              onPreview={onPreview}
            />
          }
        />
      )}
    </div>
  );
}
