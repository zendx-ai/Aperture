import type {
  BrowserAction,
  CommandResult,
  EngineStatus,
  PageInfo,
  Profile,
  Session,
} from "../shared/types";
export interface Selection {
  profile?: Profile;
  session?: Session;
  live: boolean;
  reserved: boolean;
  human: boolean;
  page?: PageInfo;
  engine?: EngineStatus;
  engineVersion?: string | null;
}
export type Act = (action: BrowserAction) => Promise<CommandResult | null | undefined>;
