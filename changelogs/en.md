### 1.0.0-alpha.12

Sheet Info, honest modified times, steadier drawing, and fixes for Linux, Windows and narrow windows.

- **Sheet Info:** Open Sheet Info (`⌘⇧I` / `Ctrl+Shift+I`, from a sheet's menu, File, or the word count at the desk's foot) to see when a sheet was created, edited and last viewed, where it is filed, and its full text counts. Thanks to chumyin.
- **Opening a sheet leaves its edited time alone:** Moving the caret or opening a sheet no longer counts as an edit or updates its modified time. Thanks to chumyin.
- **Readable counts in narrow windows:** When space beside the search pill gets tight, the word count now steps aside whole instead of clipping the numbers and Clear button. Thanks to chumyin.
- **Cleaner pastes from code editors:** Pasting syntax-highlighted HTML from code editors no longer turns inline CSS styles into stray bold or italic marks inside preformatted blocks. Thanks to so1ve.
- **Window redraw crash fix:** Fixed a crash that could occur during incremental redraws after a window's scene shrank and regrew. Thanks to glazec.
- **Linux and Windows rendering fixes:** Nested context submenus now stay anchored beside their parent menu on Wayland, and glyph outlines are extracted properly on Linux and Windows. Thanks to so1ve.

### 1.0.0-alpha.11

Upright photos, smoother selection across wide blocks, steadier CJK typing, and tidier Settings and platform details.

- **Photos stand upright:** Images with camera rotation metadata now display right-side up in the editor, keep their proportions, and export upright in PNGs. Photos in the editor can also show a bit taller.
- **Selecting across wide blocks:** Dragging a selection past the edge of a wide code block or table now scrolls sideways to follow the pointer, and moving the selection inside a scrolled block keeps the highlight and selection tools aligned with the text.
- **Steadier CJK and punctuation typing:** Automatic spacing and smart punctuation now keep the caret where it belongs, preserve spaces before punctuation, follow the surrounding script, and hold off on spacing after leading digits until you finish typing a list marker or number.
- **Clearer flipped ribbons in Settings:** When option ribbons flip above the bottom pill in Settings, they now sit over a solid backdrop instead of letting rows show through. Thanks to chumyin.
- **Platform details and Settings layout:** Notebook storage and backups now have their own Notebook category in Settings, and shortcut hints and file-manager reveal labels now use each platform's native names. Thanks to so1ve.
- **Popovers that open the right way:** Popovers that flip above their trigger now animate in the matching direction.

### 1.0.0-alpha.10

Color schemes, an outline rail, code that knows its language, and steadier typing with input methods.

- **Color schemes:** Pick separate color schemes for dark and light appearance in Settings, from fourteen built in, among them Nord, Catppuccin, Rosé Pine, Gruvbox and Everforest, or import your own theme file. Thanks to so1ve for building it.
- **An outline rail:** Headings show as ticks along the page's margin, for jumping between sections. Thanks to so1ve.
- **Code that knows its language:** A Code block with no language named is now highlighted in the language it looks like, which is shown as a hint after its opening backticks. Thanks to so1ve.
- **Keys that follow your system:** Home, End and the word and line shortcuts now move and select the way your system's text fields do, on Windows and Linux as well as macOS. Thanks to so1ve.
- **Input methods in a Code block's opening line:** Composing in the language name after its backticks shows the text where it goes, instead of on the next line. Wherever the caret stands among `**`, `~~`, list and heading markers, the text being composed appears where it will land.
- **Lists from an input method:** `1.` followed at once by Chinese, Japanese or Korean text stays `1.` instead of becoming `1。`, and `1. `, `- `, `## ` or `> ` committed in one go makes the list, heading or quote, just as typing the space does. Thanks to nanami-0713 for the fix and RizzoTho for the report.

### 1.0.0-alpha.9

Faster, wider code blocks.

- **Snappier code blocks:** Moving the caret and typing inside a code block no longer lag. Each keystroke responds at once, even in long blocks.
- **Code lines stay whole:** A line of code wider than its block no longer wraps. The block scrolls sideways instead, with a sideways swipe or wheel over it, and follows the caret when it moves past what is shown.
- **Double-click the language name:** Double-clicking the language name on a code block's opening line selects just that name, ready to retype, instead of selecting the code below. Double-clicking its backticks selects the backticks.

### 1.0.0-alpha.8

Smooth mouse-wheel scrolling, richer code highlighting, and steadier arrow keys in code blocks.

- **Smooth mouse-wheel scrolling:** A mouse wheel's notches no longer jump the page. Each notch moves at once and glides to rest, in the editor, the Field, wide tables and lists alike. A trackpad scrolls as before. Thanks to 4fuu for building it.
- **Richer code highlighting:** Code blocks now color functions, variables, properties, operators, escapes and diff lines as well as keywords, strings and comments, in more languages. Thanks to so1ve for contributing it.
- **Tab in a code block's fence:** Pressing Tab after the language name on a code block's opening line now moves into the code instead of indenting its first line. Thanks to so1ve.
- **Arrow keys in code blocks:** Up and Down at the end of a line in a code block move one line, instead of staying put or skipping a line. End on a wrapped line keeps the caret on that line.
- **A balanced Field:** The Field fills the room below the search field first. Once that is full, sheets go above and below it in turn, with nothing above reaching further than what stands below and nothing running off the top while there is room at the bottom.

### 1.0.0-alpha.7

Fixes for writing in Chinese, Japanese and Korean, and for wide tables.

- **Input methods after `*` and `**`:** Composing with an input method right after `*` or `**` no longer shows broken characters or a flickering underline. The text you're composing appears inside the emphasis, where it will go.
- **Emphasis right after CJK text:** In Chinese, Japanese and Korean, typing `*`, `**` or `~` directly after a character, with no space, now starts emphasis, bold or strikethrough as you type, just as it does after a space.
- **Wide tables scroll whole:** Scrolling a wide table sideways moves its text along with the grid, instead of leaving the text in place.

### 1.0.0-alpha.6

Sharper text on Windows, a steadier typewriter mode, and a handful of fixes from your reports.

- **Sharp text on Windows:** Text that has come to rest is drawn with ClearType again, on cards in the Inbox and Settings, on panels that slide in, and in the editor after it scrolls. Thanks to 4fuu for tracking down the cause and contributing the fix.
- **A steadier typewriter mode:** After moving quickly up or down, the caret now stays on its line while the page settles, instead of lagging behind and jumping back a moment later. The selection tools also move with the text as the page scrolls under them.
- **Quote toggles off:** Pressing Quote on text that is already quoted now takes it out of the quote, instead of nesting another quote inside.
- **Headings from "# ":** Typing # and a space at the start of a paragraph that already has text now makes it a heading.
- **Closing panels that slide in:** Their close buttons take the first click, even while the panel is still sliding into place.
- **Tidier Settings:** Each settings category lists at most six sections in its block.
- **Linux file dialogs:** Opening and saving files now uses your desktop's own file chooser.

### 1.0.0-alpha.5

A calmer Field, crisper motion, and an editor that types what you mean.

- **A steadier Field:** The search field rests nearer the middle of the window, and the Field fills the room below it first instead of stacking sheets above. The layout now depends only on what it shows, so a new sheet that's deleted again puts everything back where it was. Pressing Return while results are still settling opens them right away.
- **Crisp text while things move:** Text no longer shimmers as the search field grows and shrinks.
- **Dollar signs stay dollar signs:** Typing $ now just types a dollar sign. To write a formula, type $ and its first word, then press Tab; the word becomes the formula, and $ or Tab at its end steps out as before. $$ alone followed by Tab opens a math block. While Tab would make a formula, a hint under the text shows it.
- **Inline code keeps what you type:** Inside `code`, $, Markdown marks, smart punctuation and autocorrect no longer change your text, and pasting into code keeps it code.

### 1.0.0-alpha.4

A quick fix for typing in search.

- **Calmer search while typing:** The Field now waits for a short pause in your typing before rearranging, instead of reshuffling with every key.

### 1.0.0-alpha.3

A small follow-up that smooths the Desk and tidies a few rough edges.

- **Smoother Desk animation:** Moving between the Field and the Desk runs smoothly again. Alpha 2 made the Desk's rounded corners redraw slowly on every frame of the animation, which could make it stutter.
- **Formatted release notes:** Release notes in Settings › Updates now display bold, italics, inline code, and numbered lists instead of raw Markdown.
- **Clearer view switch in Settings:** The Field/List switch is dimmed in Settings, where there is nothing to list, and the Trash can be shown as a list from the menu too.

### 1.0.0-alpha.2

A polish release: smoother theme changes, a tidier Desk, and proper window controls on Windows and Linux.

- **Seamless light and dark switching:** Switching between Starfield and Daybreak now blends the whole window as one. The Desk's toolbar, sheet headers and the Desk lane in the Field no longer lag behind or catch up afterwards, and controls change from dark to light halfway through the blend instead of the moment it starts.
- **A more consistent Desk:** The Desk now has the same rounded corners as the Tray and Kept, plus a fine border. As it flies between the Field and full screen, its border fades out early and its corners square off gradually, so no seam shows against the window edge. The Tray's empty hint is now centered.
- **Search suggestions stay in view:** When the search field sits at the bottom of the window, suggestions such as Key move to the side that has room instead of disappearing.
- **Native window controls on Windows and Linux:** The Close button no longer overlaps the system's window controls, and the gap reserved for the macOS traffic lights now appears only on macOS.
- **More reliable updates:** If the main update server can't be reached, updates are downloaded from GitHub Releases instead.

### 1.0.0-alpha.1

Welcome to the first public alpha of Incipit — a quiet, local-first writing workspace built with Go.

#### Writing & Editor

- **Live Markdown shaping:** Format headings, lists, task items, block quotes, tables, and captioned figures cleanly as you type, choosing whether syntax marks stay visible or tuck away.
- **Formulas:** Write inline math and display blocks using either TeX or Typst syntax.
- **Code blocks:** Fenced blocks sit on their own panel with language-aware syntax highlighting from the info string, smart indentation on Enter, and clean fence navigation.
- **Typography & CJK typesetting:** Convert `--` and `...` on the fly, curl quotes, auto-pair brackets and quotes, tune CJK punctuation width and CJK–Latin spacing, see subtle correction pulses, and keep your current line centered in Typewriter mode.
- **Precision editing & navigation:** Act quickly with the floating selection toolbar, keyboard block moves (`↑`/`↓`) and block/list shortcuts, indentation and table-row guides, structural scope expansion, triple-click sentence selection, two-step deletion protection, live in-sheet find, and real-time word and CJK character counts.
- **Smart clipboard:** Paste cleanly from the web with automatic HTML-to-Markdown translation or Paste and Match Style, and copy plain text out as clean Markdown.
- **macOS writing aids:** Check spelling and grammar as you write, auto-correct with click-to-restore, accept inline ghost predictions with Tab, and look up words via Force Click or the context menu.

#### Library, Search & Workspace

- **Field, List, Tray & Desk:** Browse your notebook spatially in Field or linearly in List, organize with nested groups, color swatches, tags, pins, and sheet image previews, stage notes in the Tray, and write across split columns on the Desk.
- **Search, filters & commands:** Search full text and filter with `$tag`, `$in`, `$updated`, `$words`, `$has`, and `$task`, bookmark frequent queries, jump via Go to Sheet, or trigger actions from the Command Palette.
- **Local-first safety & shortcuts:** Keep everything in a local SQLite notebook folder with Trash recovery, automatic verified backups, crash-safe restore, orphaned image cleanup on launch, single-instance window handoff, and customizable shortcuts with live `$key` chord capture.

#### Onboarding, Appearance & Delivery

- **Guided first run:** Choose your notebook folder (with XDG support on Linux) and preview your writing feel and look before starting.
- **Themes, typography & motion:** Switch between Starfield (dark), Daybreak (light), and System with group-tinted accents and reduced-motion-friendly transitions; pick Serif or Sans prose, browse a searchable font picker with live specimens, select inline CJK glyph forms, and download Noto typefaces on demand.
- **Languages & export:** Use Incipit natively in English, Japanese, Simplified Chinese, or Traditional Chinese, and export sheets or groups to Markdown (with optional YAML front matter) and paginated PDF.
- **Cross-platform signed updates:** Install and update cleanly via signed manifests and binary delta patches across macOS (Apple Silicon & Intel), Windows (`amd64` & `arm64`), and Linux (`tar.gz`, `.deb`, `.rpm`, and `install.sh`).
