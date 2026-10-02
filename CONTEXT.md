# Aperture browser workspace

Aperture coordinates persistent browser identities and browser work shared between a person and their agents.

## Language

**Profile**: A saved browser identity, its configuration and private website state. It survives the end of a session.
_Avoid_: Account (a website account is separate).

**Session**: One running browser instance using a profile or disposable identity.
_Avoid_: Profile when referring to a running process.

**Controller**: The person or agent currently entitled to issue mediated input to a session.

**Lease**: A revocable grant of session control, identified by an owner and generation. Old grants cannot resume input after a takeover.

**Observation**: A dated view of one page, including its address, document identity, text and actionable elements.

**Collection**: Saved research records with their source, capture time and completeness bounds.

**Proposal**: A declared consequential browser action prepared for review before dispatch.

**Receipt**: Evidence about an operation's outcome. Dispatch success alone is not confirmation that a website committed the operation.

**Checkpoint**: An acknowledged saved state with an explicit coverage and restore contract.

**Artifact**: An output of browser work, such as a collection export, screenshot, recording or checkpoint.
