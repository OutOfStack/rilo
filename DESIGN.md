---
name: Rilo
description: A compact desktop database workspace for developers.
colors:
  bg: "#ffffff"
  bg-dark: "#1b1f2a"
  pale: "#f5f6fa"
  pale-dark: "#151922"
  raised: "#ffffff"
  raised-dark: "#232836"
  hover: "#23335b0e"
  hover-dark: "#c8d6ff17"
  selected: "#e2e9fa"
  selected-dark: "#2c385a"
  ink: "#202635"
  ink-dark: "#dde2ec"
  sub: "#566176"
  sub-dark: "#9da8bd"
  line: "#dce1ea"
  line-dark: "#2e3545"
  edge: "#cfd5e0"
  edge-dark: "#434d62"
  accent: "#293b68"
  accent-dark: "#b3c4f8"
  focus: "#506abc"
  focus-dark: "#7d97ea"
  keyword: "#3e5198"
  keyword-dark: "#9db2f5"
  literal: "#914361"
  literal-dark: "#e8a0ba"
  number: "#985519"
  number-dark: "#e2ab70"
  danger: "#942c35"
  danger-dark: "#f6a6ab"
  primary: "#293b68"
  primary-dark: "#425aa3"
  primary-hover: "#1e2c51"
  primary-hover-dark: "#5670be"
  primary-disabled: "#8490aa"
  primary-disabled-dark: "#3b4560"
  danger-bg: "#fff0f0"
  danger-bg-dark: "#46242b"
  tag-bg: "#fff2db"
  tag-bg-dark: "#43321c"
  tag-ink: "#854e09"
  tag-ink-dark: "#f0c180"
  outline-hover: "#f0f3f9"
  outline-hover-dark: "#2d3446"
  live: "#336791"
  on-primary: "#ffffff"
typography:
  body:
    fontFamily: "'Segoe UI', -apple-system, BlinkMacSystemFont, sans-serif"
    fontSize: "13px"
    fontWeight: 400
    lineHeight: 1.45
  button:
    fontFamily: "'Segoe UI', -apple-system, BlinkMacSystemFont, sans-serif"
    fontSize: "13px"
    fontWeight: 500
    lineHeight: 1.45
  primary:
    fontFamily: "'Segoe UI', -apple-system, BlinkMacSystemFont, sans-serif"
    fontSize: "13px"
    fontWeight: 600
    lineHeight: 1.45
  label:
    fontFamily: "'Segoe UI', -apple-system, BlinkMacSystemFont, sans-serif"
    fontSize: "12px"
    fontWeight: 650
    lineHeight: 1.45
    letterSpacing: "0.1px"
  title:
    fontFamily: "'Segoe UI', -apple-system, BlinkMacSystemFont, sans-serif"
    fontSize: "19px"
    fontWeight: 700
    lineHeight: 1.45
    letterSpacing: "-0.45px"
  subheading:
    fontFamily: "'Segoe UI', -apple-system, BlinkMacSystemFont, sans-serif"
    fontSize: "14px"
    fontWeight: 700
    lineHeight: 1.45
  input:
    fontFamily: "'Segoe UI', -apple-system, BlinkMacSystemFont, sans-serif"
    fontSize: "14px"
    fontWeight: 500
    lineHeight: 1.45
  tag:
    fontFamily: "'Segoe UI', -apple-system, BlinkMacSystemFont, sans-serif"
    fontSize: "11px"
    fontWeight: 700
    lineHeight: 1.45
    letterSpacing: "0.55px"
  editor:
    fontFamily: "'SFMono-Regular', Consolas, 'Liberation Mono', monospace"
    fontSize: "14px"
    fontWeight: 400
    lineHeight: "21px"
  source:
    fontFamily: "'SFMono-Regular', Consolas, 'Liberation Mono', monospace"
    fontSize: "12px"
    fontWeight: 400
    lineHeight: "normal"
  code:
    fontFamily: "'SFMono-Regular', Consolas, 'Liberation Mono', monospace"
    fontSize: "13px"
    fontWeight: 400
    lineHeight: 1.65
rounded:
  compact: "3px"
  control: "4px"
  menu: "5px"
  dialog: "8px"
spacing:
  toolbar: "4px"
  button: "7px"
  row: "8px"
  form: "12px"
  pair: "14px"
  dialog: "16px"
components:
  button:
    typography: "{typography.button}"
    rounded: "{rounded.control}"
    padding: "7px 10px"
  button-hover:
    backgroundColor: "{colors.hover}"
  button-primary:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.on-primary}"
    typography: "{typography.primary}"
    rounded: "{rounded.control}"
    padding: "8px 14px"
  button-primary-hover:
    backgroundColor: "{colors.primary-hover}"
  button-primary-disabled:
    backgroundColor: "{colors.primary-disabled}"
  button-outline:
    backgroundColor: "{colors.raised}"
    rounded: "{rounded.control}"
    padding: "7px 10px"
  button-outline-hover:
    backgroundColor: "{colors.outline-hover}"
  button-danger:
    textColor: "{colors.danger}"
    padding: "7px 10px"
  button-cancel:
    textColor: "{colors.danger}"
    backgroundColor: "{colors.danger-bg}"
    padding: "7px 10px"
  run:
    height: "28px"
    backgroundColor: "{colors.primary}"
    textColor: "{colors.on-primary}"
    padding: "0 11px"
  input:
    typography: "{typography.input}"
    backgroundColor: "{colors.bg}"
    rounded: "{rounded.control}"
    padding: "{spacing.row}"
  database-current:
    backgroundColor: "{colors.selected}"
    textColor: "{colors.accent}"
    padding: "5px 7px"
  environment:
    backgroundColor: "{colors.tag-bg}"
    textColor: "{colors.tag-ink}"
    typography: "{typography.tag}"
    rounded: "{rounded.control}"
    padding: "2px 6px"
  source:
    textColor: "{colors.keyword}"
    typography: "{typography.source}"
    padding: "5px 6px"
  menu:
    backgroundColor: "{colors.raised}"
    rounded: "{rounded.menu}"
    width: "210px"
    padding: "4px"
  dialog:
    backgroundColor: "{colors.raised}"
    rounded: "{rounded.dialog}"
    width: "min(560px, 92vw)"
  cell:
    typography: "{typography.body}"
    padding: "4px 12px"
---

# Design System: Rilo

## Overview

**Creative North Star: "The Developer’s Workbench"**

The object browser, query, and results share one work surface. A developer can follow the active database from the left rail to the query tab, then follow a line reference from the results back to the editor.

Small changes in tone separate adjacent panes. A thin blue line identifies the current database, active tab, and lines about to run. The filled Run button carries more weight than the surrounding commands. Menus and dialogs cast shadows over the work they temporarily cover.

**Key Characteristics:**

- Compact controls around an open editing area.
- A consistent blue mark for the current context.
- Text and symbols that explain what color indicates.
- A visible path from a result to the query that produced it.

## Colors

The workspace pairs cool neutrals with blue controls. Warm colors distinguish environment labels, syntax, and errors.

In the frontmatter, unsuffixed pairs give the light value and `-dark` gives the dark value. Use the paired properties in [workspace.css](frontend/src/workspace.css) for implementation. The system theme applies unless Settings overrides it.

### Primary

- **Accent** marks selected names, the editor caret, and focused result cells. **Primary** fills Run and confirmation buttons. They share a blue in light mode. In dark mode the accent becomes pale and the button stays dark enough for white text.
- **Focus** draws the keyboard outline and inset marks. **Selected** fills current rows and selections. **Hover** is translucent so the pane beneath still shows.

**The Current Context Rule.** Trace the 2px mark down the left edge of the current database, across the top of the active tab, and beside the lines in scope. A connected database can be idle in the background, so the filled engine badge alone cannot identify the target.

### Secondary

- **Keyword** marks SQL keywords, booleans, nulls, the Local tag, and the Results source link. **Literal** distinguishes strings and **Number** distinguishes numeric literals. Comments use italic **Sub**.
- **Danger** identifies errors, destructive actions, Cancel, and Prod. Prod, Cancel, and error messages use **Danger BG** behind the text. Other environments default to amber, with Local in blue. Keep the environment name visible.

### Neutral

- **BG** holds the editor and results. **Pale** groups the sidebar, tab strip, and footer. **Raised** holds menus, dialogs, and outlined actions.
- **Ink** carries primary text. **Sub** carries counts, notes, and inactive labels. Use **Line** between panes and **Edge** around inputs and overlays.

## Typography

Segoe UI leads the system font stack. SFMono-Regular, Consolas, and Liberation Mono cover queries and source references. The grid keeps the interface font and uses tabular figures to align values.

### Hierarchy

- **Title and subheading.** Dialog titles use 19px bold with tight tracking. Section headings step down to 14px bold. Main workspace sections use small labels.
- **Body and action.** The 13px body has a 1.45 line height. Regular text carries data, 500 marks commands, and 600 emphasizes primary actions and column headers.
- **Label and tag.** Sidebar labels use 12px at 650. Engine and environment identifiers use 11px bold. Environment tags add 0.55px tracking.
- **Code.** The editor uses 14px text on 21px lines. Dialog code wraps at 13px. The 12px source link has an underline offset of 3px.

## Layout

The desktop grid fills the window. A 42px header and 26px footer span both columns. The sidebar starts at 240px and resizes from 198px to 350px. Saved databases automatically take up to 36% of its height. Drag the 9px divider between Databases and Objects for a custom split. Each list scrolls independently. Keep at least 36px for databases and 54px for the tree. Double-click restores automatic sizing.

The right column stacks a 34px tab strip, 40px toolbar, editor, 7px divider, Results bar at least 35px tall, and grid. The editor and grid divide the remaining height 40/60. Results can take 20–80%. Hiding the grid leaves its bar visible. The divider has a centered 32 × 2px grip.

At 980px and below, keep Database info and Activity as labeled icons, hide the Run shortcut hint, reduce the header gap to 2px, use 9px horizontal padding in toolbars and cells, and set both horizontal toolbar gaps to 4px. Let the Results actions wrap together before allowing the workspace to scroll. Keep the two columns down to the desktop window minimum of 820 × 620. On Windows, reserve 144px at the right of the draggable header for the window controls.

Use the spacing tokens by context. Closely related toolbar actions sit 4px apart, ordinary rows use 8px, forms use 12px between fields, paired columns use 14px, and dialog sections use 16px.

## Elevation & Depth

Panes meet at 1px rules. Inset shadows indicate state or a drop position. Only floating menus and dialogs use outward shadows in the workspace stylesheet.

### Shadow Vocabulary

- **Menu** — `0 4px 14px light-dark(#19213b22, #00000080)` for context menus and the tab list.
- **Dialog** — `0 25px 100px light-dark(#1a233e29, #00000099)` over a `light-dark(#15214238, #00000080)` backdrop.

Pressing a regular button moves it down 1px immediately. Window controls stay still. The workspace stylesheet defines no timed transitions.

## Shapes

The workspace has square pane edges. Current object rows and the outside corners of Run use 3px radii. Buttons, badges, tags, and inputs use 4px. Menus use 5px and dialogs use 8px. The 6px connection dot is circular.

[Interface icons](frontend/src/ui.ts) use a 24-unit viewBox, rounded stroke ends and joins, and a 1.75-unit stroke in the current text color. The default box is 17px square. The Run triangle is filled.

## Components

### Buttons and Run

Ordinary commands start transparent and gain a hover tint. Outlined actions such as Test connection have a raised fill and a fine edge. Dialog confirmations use a solid primary fill. Use a white inset focus ring on primary buttons. Disabled buttons retain their labels at 60% opacity, with a separate muted fill for primary buttons.

Run joins two 28px-high buttons with a translucent white seam. The main action shows the scope and line range, with 11px horizontal padding. Script… opens the preview with the full target, environment when set, and access mode. Keep the shortcut in Run’s tooltip at compact widths. Only the outer corners curve. During execution the label changes to Running… and Cancel appears beside it. Show Cancelling… and disable Cancel while the request is pending.

### Databases, objects, and tabs

The 23 × 17px engine badge is outlined when disconnected and filled when connected. A lock indicates read-only access and a pencil indicates writes are enabled. Preserve distinguishing suffixes. For segmented aliases with an environment, keep the original segment order on separate lines and omit a trailing environment only when its badge repeats it. The current database row adds a selection tint, accent text, and a left inset mark. Keyboard focus reveals the full database name and target without moving adjacent rows. Objects use 27px rows and reveal their additional actions on hover, focus within, or selection.

The active tab shares the editor background and has a top inset mark. Expose the current state on the query button and include the query and database names in its close action. Offline tabs use italics. When space runs out, shorten the database and host before the query title. Place the hidden tab count beside the visible tabs, followed by “more”. The button opens a 280px list.

### Editor and results

The active line has a faint wash. A separate inset mark spans every line in execution scope. Invalid syntax has a wavy danger underline. The Results bar links to the executed range or shows **Earlier SQL** after edits.

Pin the headers and row-number gutter. Expose interactive results as a multiselectable grid and keep informational tables static. The corner button selects all displayed rows and reports the selection state. Right-align numeric cells. Selected rows gain a fill and the focused cell keeps an inset accent outline. Ordinary cells truncate at 500px. Document cells wrap. Keep selection, keyboard position and scroll position with each loaded result. During selection, show the count on a Copy button and label the separate file action Export displayed. Explain Row limit above the full toolbar on focus and hover. Report corrections, successful copies and the count and filename of saved displayed results in the footer. Retry copy preserves the original selection and format. The paging arrows show a rerun reminder. Keep paging errors in the Results bar, visible above the retained page or collapsed grid. Muted italic nulls remain distinguishable from ordinary text.

### Fields, menus, and dialogs

Search combines the icon, input, and shortcut within one border that changes to the accent on focus. Dialog fields use full-width inputs, 8px padding, and a 5px label gap. Use Sub for placeholder text. Disabled inputs use the pale surface. Pair Username and Password. At window heights up to 740px, use 8px gaps and 6px vertical input padding in the connection fields. Scroll overflowing fields above the safety controls, feedback, and actions. Use the danger color for Writes enabled in the connection confirmation. Errors wrap inside a tinted message.

The Connections picker keeps New connection and Close in its header. Its rows share columns for the engine, name, environment, session action, and Duplicate. Open the picker from the header or sidebar search button. Keep the filter fixed. Only the list scrolls. Put alias matches first, reveal matching paths, and show empty results directly below the search field. Use the danger color for disabled TLS and enabled writes, including the active header’s write indicator. Show server endpoints in each row, reveal the full target on focus, and restore the filter and scroll position on Back. Show the filename above editable file paths. A pending connection shows timeout guidance and a Cancel action. If saving succeeded but connecting failed, report both outcomes and offer Retry connection.

Menus use 4px internal padding and full-width actions. Hover and keyboard focus apply the selection fill. Dialog bodies use 20px top padding and 24px on the other sides. Dialogs cap their height at 90vh. A wide table expands the dialog to the lesser of 920px and 94vw and scrolls inside it.

## Do's and Don'ts

### Do:

- **Do** keep the 2px focus outline inset by 2px so adjoining controls stay aligned.
- **Do** show the environment name beside the connection and use explicit Read-only or Writes enabled text.
- **Do** preserve the Results bar and its source link when the grid collapses.

### Don't:

- **Don't** use the connected badge as the only indication of the active database.
- **Don't** substitute the dark theme’s pale accent for the primary button fill.
- **Don't** add a menu shadow to an ordinary pane or round the inner seam of Run.
