# Incoming-request triage

These role strings apply to raw requests received from outside the current implementation flow. Record them as `Triage:` in the local ticket.

| Role | Meaning |
| --- | --- |
| `needs-triage` | The maintainer must assess the incoming request. |
| `needs-info` | Required information is missing. |
| `ready-for-agent` | Scope, decisions and acceptance are sufficient for agent work. |
| `ready-for-human` | The remaining action requires a person. |
| `wontfix` | The request was considered and will not be implemented; record why. |

Implementation progress uses the separate `Status:` field described in the [local tracker](issue-tracker.md). Tickets created by the spec-to-tickets flow are already agent-ready and bypass incoming-request triage.
