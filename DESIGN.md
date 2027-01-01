---
name: Vault Console
description: A mid-90s desktop where containment means encryption
colors:
  desktop-teal: "hsl(180 100% 25%)"
  title-navy: "hsl(240 100% 25%)"
  window-silver: "hsl(0 0% 75%)"
  strip-silver: "hsl(0 0% 83%)"
  well-white: "hsl(0 0% 100%)"
  ink: "hsl(0 0% 0%)"
  ink-muted: "hsl(0 0% 27%)"
  breach-red: "hsl(0 100% 27%)"
  success-green: "hsl(120 100% 16%)"
  health-overdue: "hsl(22 90% 38%)"
  health-soon: "hsl(45 95% 55%)"
typography:
  display:
    fontFamily: "Pixelify Sans, system-ui, sans-serif"
    fontSize: "clamp(2.1rem, 5.2vw, 3.5rem)"
    fontWeight: 600
    lineHeight: 1.05
  headline:
    fontFamily: "Pixelify Sans, system-ui, sans-serif"
    fontSize: "clamp(1.75rem, 4.5vw, 2.5rem)"
    fontWeight: 600
    lineHeight: 1.1
  title:
    fontFamily: "system-ui, Segoe UI, Tahoma, Arial, sans-serif"
    fontSize: "14px"
    fontWeight: 600
    lineHeight: 1.2
  body:
    fontFamily: "system-ui, Segoe UI, Tahoma, Arial, sans-serif"
    fontSize: "12px"
    lineHeight: 1.3
  body-public:
    fontFamily: "system-ui, Segoe UI, Tahoma, Arial, sans-serif"
    fontSize: "15px"
    lineHeight: 1.55
rounded:
  none: "0px"
spacing:
  win-xs: "4px"
  win-sm: "8px"
  win-md: "12px"
  win-lg: "16px"
components:
  button:
    backgroundColor: "{colors.window-silver}"
    textColor: "{colors.ink}"
    rounded: "{rounded.none}"
    padding: "4px 12px"
  input:
    backgroundColor: "{colors.well-white}"
    textColor: "{colors.ink}"
    rounded: "{rounded.none}"
    padding: "2px 4px"
  title-bar:
    backgroundColor: "{colors.title-navy}"
    textColor: "{colors.well-white}"
    padding: "2px 4px"
  seal-open:
    backgroundColor: "{colors.breach-red}"
    textColor: "{colors.well-white}"
    padding: "5px 8px"
---

# Design System: Vault Console

## Overview
A mid-90s desktop, used because its vocabulary fits: windows contain things, title bars say what they are, and a sealed box looks sealed. It is a working system, not a costume. Every signature element shows real state.

**The Containment Rule.** A window inside a window means "encrypted by". Never nest windows for decoration. Each console page is therefore exactly one window on the desktop, and groups inside it are grooves.

**The Block Rule.** One block is one real secret, everywhere blocks appear.

**The Symmetry Rule.** Pages are centred on one axis; paired columns are equal in width and height, and gutters are always 8px. The one deliberate asymmetry is the audit log's list and inspector, 2:1, because one side drives the other.

**The State Rule.** Motion shows a change of state: sealing, unsealing, re-encrypting, running out of time. Nothing loops and nothing moves on scroll alone.

**The Plain Words Rule.** The frame can be playful. Text about risk never is.

References, and the one thing taken from each:
- Disk Defragmenter-era utilities: a whole system's condition as countable blocks.
- Flighty (iOS): one glance answers "is anything wrong?", and colour is reserved for that.
- Warp: real commands as the hero material, not illustrations of commands.
- Swiss timetable design: equal modules and one axis make dense data calm.

## Colors
HSL tokens in `apps/web/src/index.css`.

| Token | Value | Use |
|---|---|---|
| `--desktop` | `180 100% 25%` | Teal behind every window |
| `--background` | `0 0% 75%` | Window and control face |
| `--input` | `0 0% 100%` | Wells: fields, tables, the map |
| `--win-title-active` | `240 100% 25%` | Title bars, selection, links |
| `--success` / `--warning` | dark green / dark red | Text states, 4.5:1 on silver; red is also an open seal |
| `--health-expired` | `0 100% 27%` | Expired |
| `--health-overdue` | `22 90% 38%` | Rotation overdue |
| `--health-soon` | `45 95% 55%` | Expires within 14 days or rotates within 7 |
| `--health-ok` | `180 100% 25%` | On schedule |
| `--health-none` | `0 0% 100%` | No schedule |

**The Pattern Rule.** Health is never colour alone: each state also has its own pattern (cross, diagonal, dot, solid, empty) and its name in words.

## Typography
- Console: the system face at 12px; section headings 14px.
- Public headlines: Pixelify Sans (OFL, self-hosted), only at 28px and above. A fallback face with matching width stops the page moving while it loads.
- Public body: the system face at 15 to 17px, at most 70 characters a line.
- Monospace only for key names, values and commands.

## Layout
8px gutter; 4, 8, 12, 16 inside. The page window is at most 1360px wide with the desktop visible around it. Totals sit in one strip of equal cells, two across on a phone, never an orphan. Below 640px the taskbar carries the navigation. Below 768px a secret's row becomes two lines, so its actions are never off screen. The page never scrolls sideways. Touch targets are at least 24px, and 40px on coarse pointers.

## Elevation & Depth
Two-step bevels: raised for things you press, sunken for things that hold data, groove for grouping. No soft shadows and no gradients except title bars.

## Shapes
Radius 0. Hatching at 45 degrees means sealed. A dashed cell means something is missing.

## Components
- **Buttons**: raised, sunken while pressed. Disabled text is etched: grey with a white edge.
- **Dialogs**: `DialogTitle` on top with a close button. The action comes first and Cancel or Close last, aligned right.
- **Title bars**: text on the left names a page or dialog. Centred text between two padlocks is a seal.
- **Seal** (public page, signed-out pages, reveal): navy and hatched while shut, red and clear while open. Equal inset on all four sides. Seals open from the outside in, 120ms apart. Something that gets past a seal without opening it is drawn as a slot through the hatching.
- **Reveal**: the seals open once the server has answered. The title bar then empties from right to left as the value's 30 seconds run out.
- **Health map** (dashboard, and live with example data on the public page): blocks grouped by vault, the most urgent vault first. One legend that is also the filter, arrow keys to move, Enter to open.
- **Keys by environment** (vault): one row per environment and one column per key. A dashed gap is a key that is missing there, and choosing it starts adding it.
- **Re-encryption** (vault key rotation): the vault's own blocks, hatched while the server works because it reports no progress, then changed over in one sweep.
- **Taskbar** (console): Start menu for navigation, recent vaults, clock. Run (Ctrl+K) goes to any page, vault or secret name.

### Required two-factor login
Two surfaces, built only from parts that exist: `Panel`, `Button`, `ConfirmDialog`, toast, the page window. No new tokens.

**Owner setting** (Organization page, a groove of its own below the name and above Members)
- Heading "Two-Factor Login" in `win-section` with the `ShieldCheck` icon, then one native checkbox, "Require two-factor login for everyone in {team}", as a label at least 24px high, 40px on coarse pointers.
- Always visible under it, in `win-body`: "Service tokens are not people. They keep working without it."
- Only owners get the checkbox. Everyone else reads "Required" or "Not required".
- *Owner without their own two-factor login*: the checkbox is disabled and its label etched. Under it, tied by `aria-describedby`: "Turn on two-factor login for your own account first." with a link to Settings in `--info`.
- *Turning on* opens `ConfirmDialog`: title "Require Two-Factor Login?", text "Anyone in {team} without two-factor login loses access to its vaults until they set it up. Service tokens keep working.", action "Require It". Cancel returns focus to the checkbox. *Turning off* asks nothing.
- *Saving*: the old value stays and the checkbox is disabled, with "Saving..." as `role="status"`. The new value shows only once the server has confirmed it, with a toast.
- *Failed*: the old value stays. The server's reason appears under the checkbox as `role="alert"`, `AlertTriangle` and `--warning`, until the next try. The checkbox is enabled again and keeps focus.

**Blocked view** (any page that belongs to a team the person cannot open yet)
- It replaces the content of the page's own window. Navigation, organization switcher, Logout and taskbar stay and work.
- One sunken well on `--input`, laid out like `EmptyState`: `ShieldCheck` in `--muted-foreground`, heading "{team} requires two-factor login", text "Set it up for your account to open this team again. Your role has not changed, and your other teams are not affected.", and one button-styled link, "Set Up Two-Factor Login", to `/settings`.
- No seal, padlock or hatching: those mean encryption. No red: nothing has failed.
- It shows the team's name and nothing else about it. Counts, names and values loaded earlier are dropped, not dimmed.
- Blocked teams stay in the switcher under their own name. A direct link into one shows this view with that team's name, whichever team is selected.
- Focus moves to the heading when an open page becomes blocked. When the person used the switcher, focus stays there and the heading is announced as `role="status"`.
- Once two-factor login is on, the pages open without logging in again.
- Settings, accepting an invitation and logging out never show this view.

**Widths.** 375px: the well fills the window, and the action and the switcher take the full width. 768px and 1280px: centred text at the `EmptyState` measure, action at its natural width. No sideways scroll at any of them. Order of focus: navigation, switcher, action, taskbar.

## Do's and Don'ts
### Do:
- **Do** use one definition of "needs attention": expired, overdue or due soon, as the health map counts it.
- **Do** say what is not protected as clearly as what is.
- **Do** name the secret, person or vault in every icon button's label.

### Don't:
- **Don't** use Microsoft logos, icons, sounds or fonts.
- **Don't** show fake errors, fake progress, or boot screens that delay content.
- **Don't** use emoji as icons, a second accent colour, or cards inside cards.
