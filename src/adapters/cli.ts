import { ApertureClient, compactState, publicCommandResult } from './client.js';
import { parseCommand } from '../server/validation.js';
import type { BrowserAction, Command } from '../shared/types.js';

const [verb, first, second] = process.argv.slice(2);
const client = new ApertureClient({ persistLeases: true });
const usage = 'Aperture CLI\n\n  state\n  create <name>\n  start <profile-id>\n  quick [url]\n  acquire <session-id>\n  release <session-id>\n  observe <session-id>\n  act <session-id> <action-json>\n  collect <session-id> [selector]\n  stop <session-id>\n  command <command-json>\n\nOpen the Aperture workspace first. APERTURE_URL, APERTURE_DATA_DIR and APERTURE_CLIENT select the connection. Declared submissions use proposal.create; review pending proposals in the app.\n';

try {
  if (!verb || verb === 'help' || verb === '--help') console.log(usage);
  else if (verb === 'state') console.log(JSON.stringify(compactState(await client.state()),null,2));
  else {
    let command: Command;
    switch (verb) {
      case 'create': command={type:'profile.create',input:{name:first??'New profile'}}; break;
      case 'start': command={type:'session.start',profileId:first??''}; break;
      case 'quick': command={type:'session.quick',url:first}; break;
      case 'acquire': command={type:'session.acquire',sessionId:first??'',owner:client.owner}; break;
      case 'release': command={type:'session.release',sessionId:first??''}; break;
      case 'observe': command={type:'session.observe',sessionId:first??''}; break;
      case 'act': command={type:'session.act',sessionId:first??'',action:JSON.parse(second??'{}') as BrowserAction}; break;
      case 'collect': command={type:'session.extract',sessionId:first??'',input:{selector:second??'article',name:'CLI collection'}}; break;
      case 'stop': command={type:'session.stop',sessionId:first??''}; break;
      case 'command': command=parseCommand(JSON.parse(first??'{}')); break;
      default: throw new Error('Unknown command. Run with --help.');
    }
    console.log(JSON.stringify(publicCommandResult(await client.send(parseCommand(command))),null,2));
  }
} catch(error) { console.error(error instanceof Error ? error.message : String(error)); process.exitCode=1; }
