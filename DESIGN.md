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

## Do's and Don'ts
### Do:
- **Do** use one definition of "needs attention": expired, overdue or due soon, as the health map counts it.
- **Do** say what is not protected as clearly as what is.
- **Do** name the secret, person or vault in every icon button's label.

### Don't:
- **Don't** use Microsoft logos, icons, sounds or fonts.
- **Don't** show fake errors, fake progress, or boot screens that delay content.
- **Don't** use emoji as icons, a second accent colour, or cards inside cards.
