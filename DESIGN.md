# Design

A mid-90s desktop, used because its vocabulary fits: windows contain things, title bars say what they are, and a sealed box looks sealed. It is a working system, not a costume. Every signature element below shows real state.

## Principles
1. **Containment is meaning.** A window inside a window means "encrypted by". Never nest windows for decoration.
2. **Blocks are secrets.** One block in the health map is one real secret.
3. **Symmetry by default.** Pages are centred on one axis; paired columns are equal in width and height, and gutters are always 8px. The one deliberate asymmetry is the audit log's list and inspector, 2:1, because one side drives the other.
4. **Motion shows a change of state.** Sealing, unsealing, re-encrypting, running out of time. Nothing loops and nothing moves on scroll alone.
5. **Plain words for security.** The frame can be playful. Text about risk never is.

## Colour (HSL tokens in apps/web/src/index.css)
| Token | Value | Use |
|---|---|---|
| `--desktop` | `180 100% 25%` | Teal behind windows on signed-out pages |
| `--background` | `0 0% 75%` | Window and control face |
| `--input` | `0 0% 100%` | Wells: fields, tables, the map |
| `--win-title-active` | `240 100% 25%` | Title bars, selection, links |
| `--success` / `--warning` | dark green / dark red | Text states, 4.5:1 on silver |
| `--health-expired` | `0 100% 27%` | Map: expired |
| `--health-overdue` | `22 90% 38%` | Map: rotation overdue |
| `--health-soon` | `45 95% 55%` | Map: due or expiring soon |
| `--health-ok` | `180 100% 25%` | Map: on schedule |
| `--health-none` | `0 0% 100%` | Map: no schedule |

Health is never colour alone: each state also has its own pattern (cross, diagonal, dot, solid, empty) and its name in the legend, the tooltip and the accessible label.

## Type
- Console: the system face (`system-ui`, Segoe UI, Tahoma) at 12px, headings 14 and 16. On touch screens controls grow, text goes to 13.
- Public headline: **Pixelify Sans** (OFL, self-hosted), only at 28px and above.
- Public body: the system face at 15 to 16px, at most 70 characters a line.
- Monospace only for key names, values and commands.

## Edges and depth
Two-step bevels: raised for things you press, sunken for things that hold data, groove for grouping. Radius 0. No soft shadows and no gradients except title bars.

## Signature elements
- **Nested seals** (public page, signed-out pages): master key window > vault key window > secret. Equal inset on all four sides.
- **Health map** (dashboard): the disk-defragmenter view. Blocks grouped by vault, one legend that is also the filter, arrow keys to move, Enter to open.
- **Re-encryption sweep** (vault key rotation): the same blocks, filling in order while the server works.
- **Draining title bar** (reveal): the blue of the title bar empties from right to left as the value's 30 seconds run out.
- **Taskbar** (console): Start menu for navigation, Run (Ctrl+K) to go to any page, vault or secret name, clock.

## Layout
8px gutter; 4, 8, 12, 16 inside. Stat tiles in one row of six, then three, then two: never an orphan. Below 640px the taskbar carries the navigation, tables scroll inside their own well, and the page never scrolls sideways. Touch targets are at least 24px with spacing, and 40px on coarse pointers for primary controls.

## References and the one thing taken from each
- Disk Defragmenter-era utilities: a whole system's condition as countable blocks.
- Flighty (iOS): one glance answers "is anything wrong?", and colour is reserved for that.
- Warp: real commands as the hero material, not illustrations of commands.
- Swiss timetable design: equal modules and one axis make dense data calm.

## Do not
Microsoft logos, icons, sounds or fonts. Fake error dialogs, boot screens that delay content, emoji as icons, a second accent colour, cards inside cards.
