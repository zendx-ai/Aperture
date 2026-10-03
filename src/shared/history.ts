import type { Operation, Proposal, Session } from './types';

/** Inputs are newest first. Current work never consumes the terminal-history budget. */
function retainHistory<T>(items: T[], terminalLimit: number, current: (item: T) => boolean): T[] {
  let completed = 0;
  return items.filter(item => current(item) || completed++ < terminalLimit);
}

export function retainSessionHistory(sessions: Session[], terminalLimit: number): Session[] {
  return retainHistory(sessions, terminalLimit, session =>
    session.status === 'starting' || session.status === 'running' || session.cleanupPending === true);
}

export function retainProposalHistory(proposals: Proposal[], terminalLimit: number): Proposal[] {
  return retainHistory(proposals, terminalLimit, proposal =>
    proposal.status === 'pending' || proposal.status === 'executing' || proposal.status === 'uncertain');
}

/** Compact clients may budget uncertain outcomes only when they disclose the omitted count. */
export function retainOperationHistory(operations: Operation[], terminalLimit: number, uncertainLimit = Infinity): Operation[] {
  let uncertain = 0;
  return retainHistory(operations.filter(operation =>
    operation.status !== 'uncertain' || uncertain++ < uncertainLimit), terminalLimit, operation =>
    operation.status === 'running' || operation.status === 'waiting' || operation.status === 'uncertain');
}
