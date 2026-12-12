# The student IDE

What a student sees in a workspace exam, how it is built, and how it is tested. The wire it speaks is `relay-protocol.md`; the decisions
are P4-1 to P4-13 in `DECISIONS.md`.

## What the student sees

```
┌ exam toolbar: title, time chip, ● Connected, Saved 12:03:44, Server copy 12:03:00, A− A+ ─────────────────────┐
├ 📖 Instructions ┐ ┌ [Run] [Check] [› Terminal]                                        [Save] [Finish exam…] ┤
│    In front·left │ ├ 📖 Instructions ── A− A+ ⫿ ⋯ ✕ ┤ ┌ list.cpp ● │ main.cpp ─── A− A+ ⫿ ⋯ ✕ ┤
├ TODO 1/3 ▬▬──── ┤ │  the exam's text, read-only     ┊ │  editor (CodeMirror 6, highlighting    │
│ ☑ ☐ ☐           │ │                                 ┊ │  only), or an SVG's picture             │
├ Files  + ▢ ✎ 🗑 ┤ ├ Run ✓ │ Terminal 1 ─────────────────────────────────────────── + ✕ A− A+ ⌄ ┤  only while a
│ ▾ src       R    │ │  terminal (xterm.js), under both panes                                       │  terminal is wanted
└──────────────────┘ └──────────────────────────────────────────────────────────────────────────────┘
```

- **Instructions** (WS-4): the exam's text (sanitized like every exam text) is a read-only tab of the editor, in front across the
  editor when the exam starts. **A file opened from the tree never covers it**: while the instructions are in front of the pane last
  used, the file opens in the other pane (made when there is one). The tab closes like any (its ×, Ctrl+W), and moves like any (⫿);
  **Close all, Close others and Close saved never close it**. The **Instructions** entry at the top of the left column says where
  they are (in front, left or right; behind a file; closed) and brings them to the front, or opens them again; an empty pane offers
  them too. The pane's A− and A+ size their text, which takes the pane's whole width (a wider window gives it and its tables more room), and a
  wide table scrolls in the pane instead of breaking its words. The code in a
  table's cells wraps at its spaces, and a name too long for its column is broken where it must be, so a column of text beside
  code examples keeps its room (in a document too).
- **TODO** (WS-4): under the instructions' entry, its heading (with how many are ticked, and a bar) always in view, the list scrolling
  under it; as tall as it needs, up to a share of the column that the splitter above the files sets (35 %, 10 % to 80 %). A tick is
  the student's own record and is kept by the server.
- **Hiding the left column** (VIEW-1): **Ctrl+B** (Cmd+B on a Mac), with the keyboard in an editor pane or the instructions, hides the
  whole column (instructions' entry, TODO list and files) and gives its width to the panes; the same keys bring it back. The button at the
  start of the toolbar does the same from anywhere; while the column is away it is yellow and shows how many TODO items are ticked. In a
  terminal Ctrl+B is the program's. It is not kept: the workspace opens with the column.
- **Files**: a tree; new file, new folder, rename and delete (which asks first) act on the selected item; the tree follows what the
  terminal and the programs do to the files within about 0.3 s.
- **Editor**: one tab per open file, a dot on a file with unsaved changes, saved as the student types; a tab brought back to the front
  is where it was left (cursor and scroll). A tab closes with its ×, a middle click, Delete on the tab or **Ctrl+W** (Cmd+W on a Mac)
  anywhere but a terminal; the **⋯** menu has **Close all**, **Close others** and **Close saved** (WS-1, WS-2). A file is saved before
  its tab closes, and one that cannot be saved stays open.
- **Dragging tabs** (VIEW-2): a tab dragged with the mouse takes another place among its pane's tabs, or goes to the other pane (at a
  place among its tabs, or last when let go over its editor); with one pane, letting it go over the right half of the editor makes the
  second. A line or a shaded area shows where it would go; Escape, or letting go outside the editors, leaves it where it was. A row with
  more tabs than fit scrolls (also while a tab is held at either end), and the tab in front is always brought into sight. It is the
  pointer's own events, not the browser's drag and drop, which the paste guard would take for something dropped from outside.
- **Two panes** (WS-5): the editor can show two files side by side, each pane with its own tabs, **A−**, **A+**, **⫿** and **⋯**, and
  the terminals under both. Alt+click (or Ctrl+Enter) in the files opens a file on the other side; **⫿** or ⋯ › Move sends the tab in
  front there; a file is in one pane at a time and keeps its text, undo history, cursor and scroll (an SVG its view and zoom) when it
  moves. A file opened from the tree goes to the pane last used (a click or the keyboard in a pane makes it so; its tab in front is
  marked in blue, the other pane's in grey). A pane left with no tab goes. A splitter between the panes (each keeps 16rem) moves with
  the pointer or the keys, Enter or a double click for half and half. The tree marks open files L or R (a dot with one pane) and files
  with unsaved changes. Below 900 px the two panes are one above the other.
- A file that is not text, or over
  1 MiB, is named and not opened, unless it is a picture (below). It has all the room the window leaves, and its own **A−** and **A+** (the size of the code only,
  seven steps from 85 % to 200 %, also Ctrl and + − 0), on top of the toolbar's A− and A+ (which size the whole workspace, files,
  buttons and terminals too).
- **SVG pictures** (SVG-1..SVG-5 in [DECISIONS.md](DECISIONS.md)): an `.svg` file whose text starts as an SVG (what `dot -Tsvg automaton.gv -o
  automaton.svg` writes) opens as the **picture** it draws, with **Picture** and **Source** in the tab row to switch to its XML in the editor
  and back. The tab is the same either way (saved, reloaded and in conflict as any file), and each view keeps its place behind the other
  and while another tab is in front (the picture its zoom and scroll; a tab closed and opened again starts at Fit).
  The picture starts at **Fit** (as large as the room allows, never larger than its own size), and **−**, **+** and **100 %** zoom it in
  steps of its own size (50 % to 400 %; also + − 0 on the picture, and Ctrl and the wheel); a picture larger than the room scrolls, with
  the arrow keys too. It has a white ground, as the exam's pictures do. A file made again in the terminal is drawn again by itself; one
  caught half written says "This file cannot be drawn as a picture yet", with a button to its source, until the next change. Edits made in
  Source show in the picture before they are saved. An SVG the student is typing stays in Source until they ask for the picture. The
  picture is an `<img>` from a `data:` address, so nothing in the file runs or is fetched (a test with a script, handlers, a frame and
  addresses elsewhere holds this). A PNG, a JPEG and the others open as pictures too (**Pictures**, below); a PDF does not.
- **Markdown documents** (MD-1..MD-6 in [DECISIONS.md](DECISIONS.md)): a `.md` or `.markdown` file opens as the **document** it is, with
  **Preview** and **Source** in the tab row, as an SVG has Picture and Source; an empty one opens in Source, to be written. The application
  makes the HTML with the Markdown of the instructions (`RenderMarkdown`, shared/examdoc's `RenderDocument`: tables, code, strikethrough,
  GitHub's heading ids), from the editor's text, so edits not yet saved show; the pane's A− and A+ size it. **Links** to a heading scroll to
  it (the keyboard goes on from the heading), links to another file open it in a tab (a Markdown one scrolled to the heading the link names),
  and a link to a file that is not there, or to a folder, says so in a notice and opens nothing; **a link to the Internet is text** whose
  title says where it pointed, never followed. **Pictures** of the workspace (SVG through `fs.read`; every other kind as one opened from
  the tree, below, at most 10 MiB) are shown from `data:` addresses, and drawn again when a program writes them; one that is missing, too
  large, not a picture or on the Internet leaves a line that says why. An image built before `fs.read_bytes` shows the SVG ones only, and
  says so for the others. The document keeps where it was scrolled while another tab is in front, and holds its place while its pictures
  come in.
- **Pictures** (IMG-1..IMG-8 in [DECISIONS.md](DECISIONS.md)): a **PNG, JPEG, GIF, WebP, BMP or ICO** file, and a **PBM, PGM or PPM**
  (netpbm, P1 to P6), opens from the tree as the **picture** it is, in the SVG's view (Fit, the zoom, the scroll, the white ground), with
  what it is beside the zoom: `PNG · 473 KB · 512 × 512 px`. These are what a program in the container saves, since it cannot open a
  window (`cv2.imwrite`, `plt.savefig`, a PPM a C program writes): **saved again, a picture is drawn again by itself**, at its zoom, the one
  on the page staying until the new one is ready. It is read as bytes, in pieces of 1 MiB (`fs.read_bytes`), **at most 10 MiB**, and a
  large one says how much of it has come. A tab keeps what it read while another is in front or it moves to the other pane, and reads it
  again only if the file changed (or the connection came back). The webview draws the first six (a GIF plays); the page reads a netpbm
  picture itself and draws the same pixels as a BMP, which keeps each value exact (a 16-bit one in 8 bits). A PPM, PGM or PBM written as
  text (P1 to P3) has **Picture** and **Source**, as an SVG does. A picture caught half written says "cannot be drawn yet" until the next
  change; one deleted stays on the page, with a notice; one that is not a picture, is too large, or is in a workspace whose image is older
  than this says why, in words. No TIFF: no webview draws it. Nothing is written to the student's computer.
  **The pixel inspector** (IMG-8): under a picture of pixels (not an SVG) a line says the pixel under the mouse, its column and row from 0
  at the top left (`x 120 · y 45`, as a program reads `img[y, x]`; OpenCV gives its value as B, G, R), and its value: `R 255 · G 128 ·
  B 0`, a swatch, `#FF8000`, and `A 128` when it is not opaque. **A click holds a pixel**: it is marked on the picture and its value stays
  while the mouse is elsewhere (and when the picture is saved again, with its new value); a click on it, or **Escape**, lets it go;
  **Shift and the arrow keys** move the held one (from the middle of the view when none is), scrolling it into view, and a screen reader
  is told it. The zoom of such a picture goes on past 400 % to **3200 %**, and **past 400 % its pixels are sharp squares**, so the one
  the mouse is on is the one that is read. **Sharp pixels**, a checkbox beside the zoom, draws them as squares whenever the picture is
  enlarged (150 % to 400 % too); at its own size or smaller it is smoothed either way. The choice is the IDE's, for every picture and both
  panes, until the IDE closes (it is not stored). The value is what the webview decoded: the file's own for a PNG, a BMP, a netpbm picture (in 8
  bits); a JPEG's may differ by one or two from another decoder's.
- **Terminals**: dark (WS-6): the navy of the text as the ground, the sidebar's light text, and ANSI colors lifted from the palette so
  that each reads at least 4.5:1 on it. Up to four, plus a tab for the last Run and the last Check. Run and Check save every file first. **They take no room
  until one is wanted** (P5-12): Run, Check, or the **Terminal** button (which opens a terminal if there is none) show the panel, about a
  third of the room under the editor; **⌄** in the panel's tab row, or the Terminal button again, hides it, and the terminals go on
  running with what they printed. Closing the last one takes the panel away. F6 skips a hidden panel. The panel has its own **A−** and **A+** in
  its tab row (the same seven steps as the editor's, for the terminal text only; the size is kept when a terminal is closed and another opened,
  P8-15), and a **splitter** between the editor and the panel (drag it, or the arrow keys when it has the focus; Home and End are the largest and
  the smallest terminal, Enter or a double click the usual size; P8-16). Typing `exit` (or Ctrl+D) in a terminal closes its tab; a program that Run
  or Check started, or a shell that was stopped, stays and says how it ended (P8-17).
- **Status**: the connection, the last save and the last copy the server took, told in the exam toolbar next to the time chip
  (P5-13), so that it takes no row of the window. A change in the connection also shows as a banner above the panes. The time left is the
  toolbar's chip alone.

## Keys

| Key | Does |
|---|---|
| Ctrl+S | Save every file (not in a terminal) |
| Ctrl+B (Cmd+B on a Mac) | Hide or show the left column (in an editor pane or the instructions) |
| Ctrl+W (Cmd+W on a Mac) | Close the file in front, saving it first (not in a terminal, where bash deletes a word and nano searches with it) |
| Ctrl+Shift+C, Ctrl+Shift+V | In a terminal: copy what is selected there, and paste. A paste brings only what was copied inside the exam (as Ctrl+V does): anything else is stopped, with the notice, and the proctor's history says *Blocked a paste*. Ctrl+C and Ctrl+V are the program's |
| F6, Shift+F6 | Next, previous pane (instructions, files, each editor pane, terminal; a hidden terminal panel or left column is skipped) |
| Ctrl+1, Ctrl+2 (Cmd on a Mac) | The keyboard to the left, the right editor pane (not in a terminal) |
| Ctrl+Page Down, Ctrl+Page Up | The next, the previous tab of the pane last used (not in a terminal) |
| Ctrl and +, Ctrl and −, Ctrl and 0 | Larger, smaller, normal size of the code text (in the editor) |
| Arrows, Home, End, Enter | Move in the file tree, open a file, open or close a folder |
| Ctrl+Enter, Alt+click | Open the file on the other side of the editor (in the file tree) |
| F2, Delete | Rename, delete the selected file or folder |
| Arrows, Home, End | Move between tabs; Delete closes the file |
| Arrows, Home, End, Enter, Escape | In the ⋯ menu: move, do the action, close the menu |
| Ctrl+C, Ctrl+D, Tab, … | Go to the program when a terminal has the focus |

## How it is built

```
Svelte page                                     Go (apps/student/internal/client)             exam server
 workspace/Workspace.svelte  ──WorkspaceRequest──▶ workspaceLink ──WebSocket /workspace/ws──▶ relay ─▶ agent
   model.js (rules, state)   ◀──workspace:output──  (token, reconnect, ids, batching)          (docs/workspace/relay-protocol.md)
   EditorPane / FileTree / TerminalPane / ...        ◀──workspace:message──
```

- `src/workspace/model.js` is plain JavaScript with no page in it, so the rules are tested alone (`tests/workspace-model.test.js`). It
  takes a transport and a clock, and keeps: the folders it has listed, the open files with their version and whether they are saved, the
  terminals, the TODO ticks, and the connection's state. **An edit is never dropped**: it stays in memory and marks its file as unsaved
  until it is written, and a write always names the version the student last saw.
- `EditorPane.svelte` is one pane: its tabs and one CodeMirror editor, which tells the model when the text changes; the model decides
  when to write, and keeps which files are in which pane (`panes`, `activePane`). What a tab is (its CodeMirror state with the undo
  history and the cursor, its scroll, an SVG's view and zoom, a Markdown file's view and scroll) is in `editor-store.js`, shared by the panes: a pane that shows a tab
  the other pane still shows takes its state from that pane's editor, never an older copy. `TerminalView.svelte` is one xterm.js terminal; what the program prints reaches it through the model,
  which keeps output that comes before the view exists.
- `paste-guard.js` is the paste control (P4-7). `terminal-clipboard.js` is the terminal's Ctrl+Shift+C and Ctrl+Shift+V (TERM-1): the keys, and the clipboard as the guard sees it. `transport.js` is the page's side of the three calls and the output encoding.
- The picture viewer is shared with the proctor's review (IMG-9): `shared/theme/picture/` has `PictureView.svelte` (the view, its zoom and the pixel
  inspector), `picture.js` (SVG files and the zoom's and the inspector's rules), `bytes.js` (a picture's kind from its bytes, base64, its `data:`
  address) and `netpbm.js`. What only the IDE does, reading a picture from the workspace in pieces, is `src/workspace/image.js`. The tests of the shared
  files are the student's (`tests/workspace-picture.test.js`, `image.test.js`, `netpbm.test.js`).
- `Workspace.svelte` stays mounted while the exam is locked (hidden behind the lock screen), so unsaved text survives the lock.
- The Go side (`workspace.go`) is a transport, not a second model: it dials, reconnects with backoff (`RetryMin` to `RetryMax`), matches
  answers to requests by id, fails the requests that were waiting when a connection drops (their result is unknown, and the page
  reads the file again to find out), and refuses to keep two windows fighting for one workspace.

## Nothing is written to the student's computer

The page uses no `localStorage`, `sessionStorage`, IndexedDB, cookies, Cache API or file picker, and the Go side writes no file for the
workspace. Two tests hold this: a UI test that watches the page's storage calls while a student works, and `tests/workspace-no-storage.test.js`,
which reads the code for any of those APIs.

## Tests

| Where | What |
|---|---|
| `apps/student/frontend/tests/workspace-*.test.js`, `paste-guard.test.js` | The model (45, a picture's tab and a PPM that turns text, bytes and text again among them), paths, the tree's rows, the paste guard, the no-storage check. Run with the others by `npm test`. |
| `apps/student/frontend/tests/workspace-picture.test.js` | Which files are pictures, whether a text starts as an SVG, the `data:` address (a `#`, a `%`, accents, 1 MiB), Fit and the zoom steps (an SVG's to 400 %, a picture of pixels' to 3200 %, sharp past 400 %, or whenever enlarged with Sharp pixels), the pixel under a point and a held pixel's moves, a pixel's value in words, and that the picture is an `<img>` and never the SVG put into the page. |
| `tests/ui/workspace-picture.spec.js` (Playwright, 16) | SVG files: the picture and its source, each keeping its place behind the other and while another tab is in front, a file made again in the terminal, a half-written one (a notice, no error), **that nothing in an SVG runs or is fetched**, Fit, the zoom (to 400 %, with no pixel inspector and no Sharp pixels) and the scroll (buttons, keys, Ctrl and the wheel), a picture in the other pane beside the code (drawn again there; its zoom kept when it moves), the window's size, the white ground, other files as before, unsaved edits in the picture, an SVG being typed, the connection lost, that ticks, Run and other files do not draw the picture again or move it, the keyboard, axe, no storage. Run in Chromium and in WebKit. |
| `apps/student/frontend/tests/markdown.test.js` | Which files are Markdown, and where an address leads (relative, from `/work`, a heading, a folder, the Internet, above `/work`, percent-encoded). |
| `apps/student/frontend/tests/image.test.js`, `netpbm.test.js` | Which files are pictures, a picture's kind from its bytes (PNG, JPEG, GIF, WebP, BMP, ICO, netpbm), base64 of any size, the `data:` address and what a picture that cannot be read says; the reading in pieces (all of one version, read again from the start when the file changes, too large, missing, an old agent, the workspace starting or away); PBM, PGM and PPM as text and in bytes (comments, 16 bits, rows of a PBM, files cut short, values over the largest) and the BMP each becomes, read back by rules of the test's own. |
| `tests/ui/workspace-image.spec.js` (Playwright, 12) | Pictures from the tree: a PNG (what it is, its zoom, no editor, one read as bytes), JPEG, GIF, WebP, BMP, ICO, PPM, PGM and PBM (their pixels read back), a PPM written as text and its source (edits drawn), saved again at its zoom, half written, deleted, a picture in pieces with its progress and one over 10 MiB, two panes and a tab that comes back without a second read, a file that is not a picture, an old agent, a Markdown document's PPM, BMP and large PNG, **the pixel inspector** (the column, row and value under the mouse, alpha, a held pixel marked, moved by Shift and the arrows and let go, its new value when the picture is saved again, a PPM written as text, a tab that comes back with it; 3200 %; sharp squares past 400 % read back from the screen; Sharp pixels from 150 %, shared by every picture, not stored; a held pixel scrolled into view), axe, no storage. Run in Chromium and in WebKit. |
| `tests/ui/workspace-markdown.spec.js` (Playwright, 11) | Markdown files: the document and its source (unsaved edits shown, A− and A+), links to a heading, to another document's heading, to a code file (and with Enter), to a missing file and to a folder, the scroll kept while another tab is in front (with pictures still coming in), SVG, PNG and JPEG pictures, a missing one and one on the Internet, a picture drawn again, an agent without `fs.read_bytes`, **that nothing in a document runs, loads or takes an id of the page** (raw HTML through the stand-in renderer), an empty file, a renderer that refuses, code copied into a file, a table of code examples that fits its pane with its column of text readable (one pane and two, in a document and in the instructions), a document and the instructions as wide as their pane when the window grows, axe, no storage. Run in Chromium and in WebKit (the clipboard test in Chromium only). |
| `shared/examdoc/document_test.go`, `apps/student/internal/client/markdown_test.go` | The renderer: the instructions' Markdown, links and pictures kept as written, raw HTML and `javascript:` addresses never written, GitHub's heading ids, UTF-8 and the 1 MiB limit. |
| `tests/ui/workspace.spec.js` (Playwright, 58) | The whole page against the in-memory stand-in (`tests/fake-workspace-server.js` and the workspace part of `tests/fake-api.js`): editing and autosave, the instructions' tab (in front at the start, a file beside them, closed and opened again, never closed by Close all, axe with them and with an empty pane), the TODO list in the column (its heading in view, its splitter), closing tabs (Ctrl+W, and not in a terminal; a middle click; the ⋯ menu with the mouse and the keyboard), two panes (opening on the other side, the pane last used, the tree's marks, a moved tab's unsaved text, undo, cursor and scroll, a file changed in the terminal in the right pane, Ctrl+1, Ctrl+2, Ctrl+Page Down and Up, F6, the splitter), a tab's cursor and scroll after a trip to another tab, Ctrl+S, Run and Check, terminals, the tree's operations, conflicts, TODO, Save, the drop and the return of the connection (also with a 30-second drop on a fake clock), pastes, keyboard, no terminal, lock and unlock, no storage, accessibility (axe), sizes, text size (the toolbar's and the editor's), the terminal panel's showing and hiding, F6, that an autosave (or a tick, a Run, a file changed elsewhere) does not draw the editor again, move its scroll or move what is around it, and that the arrow keys and a click land on the right line after any change of the text size. Run in Chromium (`npm run test:ui`) and in WebKit. |
| `apps/student/cmd/student/menu_test.go` | The macOS menu bar has no key that closes, reloads or zooms the window, and keeps the Edit keys (WS-3). |
| `apps/student/internal/client/workspace_test.go` | The connection: token, requests and ids, output batching and order, input frames, a dropped connection and the requests waiting on it, 423, 401, the end of the exam, another window, the exam's lock, and the service's own way of telling a workspace from a question exam. |
| `apps/student/internal/client/real_workspace_test.go` | A student finishing the example package through the real client, run against the real server and a container by phase D of `deploy/workspace/test-server.sh`. |

## What it does not do (v1)

No search across files, no more than two editor panes and no file in both, no dragging of tabs, no drag-and-drop in the tree, no language server or autocompletion (highlighting only, as in the
exam's code answers), no binary or very large files in the editor (a PNG or a PDF opened from the tree is not shown; a Markdown document's pictures are), no graphical programs, no
installing packages.
