# Product

**Vault Console** is a self-hosted secrets manager for small teams: a web console, a REST API and a single-binary CLI.

## Who it is for
A developer on a team of 2 to 15 who has been put in charge of "the keys", next to their real job. They open the console for a minute at a time: find a value, add a value, check what is about to expire, take someone off a vault.

## What it must do well
1. Find and reveal the right value quickly, and make the reveal feel like the logged, serious act it is.
2. Show which secrets need attention next without reading a table.
3. Let CI read exactly one environment and nothing else.
4. Be understandable enough that one person can run it and trust it.

## Voice
Plain and specific. Name the thing and what happens to it. Say what is not protected as clearly as what is. No superlatives, no urgency, no invented numbers.

## Facts the interface must never blur
- The API server holds the master key and can decrypt everything. This is not zero-knowledge.
- Not independently audited. One maintainer.
- The audit log records access and can be checked for tampering with `keys verify-audit`. It does not prevent tampering, and it cannot notice an older copy of the database unless the head was noted outside it.
- Names, descriptions and labels are not encrypted.
- Two-factor login is off until the person turns it on for their account. An organization can require it. There is no single sign-on.
- That requirement covers people, not service tokens. A service token keeps working even if the person who made it is blocked.

## When a team requires two-factor login
"Team" here is an organization.
- **The owner** decides. Only an owner can turn the requirement on or off, and can turn it on only while their own account uses two-factor login. It is off by default, and both changes are in the audit log.
- **A blocked member** is someone in that team without two-factor login, whatever their role, including an owner who later turns their own off. They cannot read or change anything that belongs to the team, and lists that cover several teams leave it out. They keep their role and their other teams. They can still log in, see which team requires it, accept invitations, change their password and log out.
- **The way back** is Settings, Turn On Two-Factor Login. Access returns as soon as it is on, without a new login. If the server's operator turns two-factor login off for someone who lost their authenticator, that person is blocked until they set it up again.
- **Service tokens** are the exception, and the console says so beside the setting: requiring two-factor login does not protect against a leaked token.

## Modes
- Console: operate. Density, scanning and keyboard come first.
- Public page: persuade, by letting people check.
