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
- Two-factor login is optional and cannot be required. There is no single sign-on.

## Modes
- Console: operate. Density, scanning and keyboard come first.
- Public page: persuade, by letting people check.
