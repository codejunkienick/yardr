# Page kinds: a page that is a slide deck or a design board, and is shown as one

Design yardr-mpps, proposed 2026-12-14. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

## 1. The question

mckean, 13 Dec 2026: "will need a nice way to create presentation slides and also think of design boards on pages. like with artifacts in claude." Today every page is one self-contained HTML file, and every view shows it the same way: as a document. The phones show it full screen under a bar, with the page's scripts off. Decks for people are made outside the yard meanwhile. The bead asks how a page says what kind it is (document, deck, board) while staying one self-contained file, with every page that exists now staying a document. It asks what a slide is in the file, how the web and the phones step through slides, what a present mode is, and how a deck is exported to PDF. It asks what a board's file holds: a wide canvas of frames (screens, variants, notes) that a person pans and zooms. It asks how a comment points at one frame, how a board feeds a picture card, and how agents are told to make each kind so that decks from different builders look alike. Three later notes on the bead widen it. mckean said "we can introduce scripts", so running a page's own scripts in the page views is now a choice to weigh, and it stays his. He said "we can go further and have more capabilities than artifacts, like forms", which adds a page that hands something back to the yard. And he asked "Ideas for something like https://workerd.dev/ with yardr?", which adds a small server side for a page. The yardmaster set the order: kinds and decks first, then boards, with forms and a page's server side last and not part of the first step.

## 2. What exists today

### 2.1. A page in the store

- A kept page is a bead of type `kept-page` (`TypePage`, `internal/store/beads.go`) with one stage, `page`. Each version is a plain note with files (`IsPageVersion`, `internal/store/keptpage.go`), and a page holds at most `MaxPageVersions` (100) versions. Its metadata carries `page_from`, written once at creation by `PublishPage` (`keptpage.go`), and its label `page:shared` is written only by `SharePage`. A comment is a plain note on the page with no files. `pageCommentPointer` tells the publishing bead's session that a comment arrived.
- A page file is a blob whose type, read from its bytes, is `text/html; charset=utf-8` (`blobPage`, `internal/store/blobs.go`). `BlobRef` carries the hash, the type, the size and the name. `BlobRef.Kind()` answers `page`, `image` or `file` from the type alone. Nothing in the store or the bytes says anything more about a page.
- A page made through a frame carries a `FramedPage` record on its `BlobRef` (`internal/store/framedpage.go`): the fragment's hash, the title, and the pack, path and SHA-256 of the frame that dressed it. A page sent whole with `--file` has none.

### 2.2. Frames: how agents are told what a page looks like

- A line (or a frame-only import) names one frame file with the `frame:` key, from pack API 4 (`docs/pack-api.md`, "API 4"; `internal/pack/frame.go`, `MaxFrame` 256 KiB). The design that brought it is `docs/design/2026-11-02-yardr-7434-page-frame.md`. Its decision 1 chose one frame per pack and left a `frames:` map of name to file for a later API: "Nothing asks for a second template yet, and the map can join a later API without disturbing this decision's packs."
- `pack.FrameFor` (`internal/pack/framefor.go`) resolves the frame for a depot: the depot's active frame, then the yard's, then the embedded default `packs/pageframe/frames/page.html`. `pack.Dress` (`internal/pack/dress.go`) puts the title and the fragment at the frame's two markers, `<!--yardr:title-->` and `<!--yardr:content-->`.
- An agent makes a framed page with `yardr bead note <id> --page <fragment> --title <title>` (`internal/cli/bead_note.go`) or `yardr page publish --page <fragment> --title <title>` (`internal/cli/pagekept.go`). It learns the frame's classes and tokens from `yardr page show` (`internal/cli/page.go`), which prints the comment the frame opens with, marked as the pack's words. Mail does not dress pages yet, and `yardr page rebuild` has not landed: both are held beads of the frame design.
- The default frame (`packs/pageframe/frames/page.html`, 139 lines) is a document: one 1120 px column, tiles, tables, charts and tabs. It is written to read whole with scripts off. Its one inline script, which runs only under Run, marks the page scripted, switches tabs and highlights chart rows. It has no `@media print` rule.

### 2.3. How each view shows a page

- **Web** (`internal/web`). `/pages` and `/pages/<id>` (`keptpages.go`, `templates/page.html`) list a page's current files, its versions and its comments, with a comment box (`POST /pages/<id>`). A page file has two buttons. **Open** goes to `/blobs/<hash>` on the view, top level, under `pagePolicy` (`internal/web/beads.go`): sandboxed, `script-src 'none'`, no network, inline styles and `data:` images only, `frame-ancestors 'none'`. **Run** opens the same blob on the separate sandbox origin under `scriptedPolicy` (`PagesHandler`, `internal/web/server.go`): `sandbox allow-scripts` without `allow-same-origin`, inline scripts, `connect-src`, frames, workers and form posts all `'none'`, plus a `Connection-Allowlist` header. Run is offered only on the yard's own machine. Through the edge there is no Run link (`docs/web.md`, "Through the edge"). The comments of `scriptedPolicy` name what it cannot stop: a script navigating its own page away with data in the address, a preconnect, and WebRTC where the browser does not honour the header.
- **Desktop** (footplate, `src/window/pages.rs`). footplate draws no page itself and has no web view. The page pane shows title, versions, comments with a send box, and the version's pictures. **Open** opens `/blobs/<hash>` on the yard's web view in the browser (`page_open_url`; `Address::page_url`, `src/api.rs`), and only where the view acts as the window's own user (`open_gate`). So the desktop page is the web page.
- **Android** (footplate-android, `ui/PageView.kt`, `ui/PagesScreen.kt`). The page is an `android.webkit.WebView` loaded from bytes with `loadDataWithBaseURL(null, …)`. The settings turn JavaScript off (`javaScriptEnabled = false`), block network loads and images, and turn off file access and DOM storage. `withPolicy` injects a CSP `<meta>` carrying the yard's page policy, `shouldInterceptRequest` answers 403 to anything not `data:`, and `PageNetwork` points a process-wide proxy at a dead port. `shouldOverrideUrlLoading` hands only a tapped http(s) link to the outside browser. Zoom is not enabled. `PageFull` (from footplate-android-gayb, landed) shows the page under a bar with back, title, a comments count and a Versions menu, each opening a sheet. The full-screen media viewer uses a `HorizontalPager` (`ui/MediaScreen.kt`).
- **iOS** (footplate-ios, `UI/PageWebView.swift`, `UI/PagesScreen.swift`). The page is a `WKWebView` loaded from bytes with `loadHTMLString(…, baseURL: nil)`. `allowsContentJavaScript = false`, the data store is non-persistent, a `WKContentRuleList` blocks every URL but `data:`, the same CSP meta is injected, and it needs iOS 18.6 or later. `decidePolicyFor` hands only a tapped http(s) link out. `PageView` (from footplate-ios-hfev, landed) shows it full screen under the navigation title, with Comments, Versions and Information in sheets. The media viewer pages with `TabView` in `.page` style (`UI/MediaScreen.swift`).
- None of the four has a page kind, slides, a present mode, zoom for pages, print or PDF export, or a way to point a comment at a part of a page.

### 2.4. Asks with pictures

`yardr bead ask --option-file <n>=<path>` gives an option a file, and `--file <path>` gives the whole question one (`internal/cli/bead_askfiles.go`, `internal/store/askfiles.go`, `docs/flows.md`). An image or plain text is shown on the card. Any other file, a page included, is a link. footplate draws picture options as tiles (`ask_options`, `src/window/asks.rs`), Android as a grid (`Options`, `ui/DecisionScreen.kt`), iOS in `AskOptionsView` (`UI/AskCard.swift`). The files stay in the yard that asks.

### 2.5. Beads this design names and does not absorb

- yardr-212y, "a page that acts in the yard, first a form whose answer becomes a bead in a flow": a design in backlog. It owns where a form's answer goes, who may set that, and the limits.
- yardr-7hqe, "a link that shows one published page to someone outside the yard": in backlog, waiting on mckean's answer about pages over the edge (yardr-0tkn, section 4).

## 3. The proposal

The smallest version is: the kind is a line in the page's own head, written by the frame; a line brings one frame per kind; and each view reads the kind and adds what that kind needs around the page (stepping, present, print, zoom), natively, with the page's scripts off as they are today. No new serving policy, no new origin, no new page store. The store change is one field read from the bytes, as the type already is.

### 3.1. How a page declares its kind (bead question 1)

A page says its kind with one element in its head:

```html
<meta name="yardr:kind" content="deck">
```

The values are `deck` and `board`. A page with no such element, or with a value the reader does not know, is a document. Every page that exists today has none, so every page stays a document, and a page written for a later kind reads as a document on an older app.

The kind is in the bytes because the bytes are what travels. A page crosses to a peer yard as a blob, goes on an ask as an option file, goes in mail, and is opened by the phones from its bytes. A kind kept on the page's bead (a metadata field beside `page_from`) would be lost on every one of those paths, and it could disagree with a version written later. A kind in the bytes is always the kind of the version being shown.

The yard reads it as it reads the type: from the bytes, where it builds the file's `BlobRef`. `BlobRef` gains `PageKind string` (`page_kind`, omitted when empty), set only for a page, and only to a value the yard knows. A list, the desktop pane and the MCP then know a deck without fetching it, and a receiving yard reads the kind from the bytes itself, as `takeFile` reads the type. The scan is of the head alone, and only the first `<meta name="yardr:kind">` counts.

A page that claims to be a deck and holds no slides costs nothing: the viewer shows it as a deck of one long slide, and the reader can open it as a document. The marker gives no permission and opens nothing, so no check of it guards anything. That holds in every option of section 5, question 1: the kind is page bytes, which anyone who can hand the yard a page can write, so no view may run a page's scripts because the page says it is a deck or a board.

### 3.2. Decks (bead question 2)

**What a slide is in the file.** A deck's body is a sequence of slides, each one element:

```html
<section class="slide" id="s1">
  <h2>Where the week went</h2>
  <ul><li>…</li></ul>
  <aside class="notes">What to say while this slide shows.</aside>
</section>
```

The deck frame draws each slide as a 16:9 box, letterboxed inside one viewport-high band, with type sized in container units so a slide reads the same at any width. The bands use CSS scroll snapping: `scroll-snap-type: y mandatory` on the root, and `scroll-snap-align: start` with `scroll-snap-stop: always` on each band. Snapping alone is not enough: with the default `scroll-snap-stop: normal` a fast wheel turn or fling may pass several snap points and land slides later. `always` makes the browser stop at the next band whatever the gesture's speed, so a swipe, a wheel turn, Space or Page Down moves exactly one slide with no script. Chromium, Safari and Firefox (from 103) honour it, and so do the phones' web views, which are those engines. A browser that ignores it still snaps, and only a fast gesture can then skip a slide. Speaker notes (`.notes`) are hidden on screen and printed under their slide. The frame's layouts are classes on the slide: a title slide, a section divider, bullets, two columns, a big figure, a quote, a full picture. They reuse the document frame's tokens and its chart and table classes, so a deck's chart looks like a report's.

**On the web.** Open shows the deck as it is under `pagePolicy` today: the slides stacked, snapping one at a time. `/pages/<id>` shows `deck` beside the file and adds a **Present** link to the same blob at `#s1`. Present is the browser's own full screen (F11, or the window's full-screen control) over the snapping slides, which Space, the arrows and Page Down step. Under Run, the deck frame's script adds what only a script can: a slide counter, the arrow keys mapped to whole slides on every browser, and a notes view. Nothing a reader needs depends on it, as the document frame's contract already says of its script.

**Export to PDF.** The deck frame carries `@page { size: 1280px 720px; margin: 0 }` and a page break after each slide, so the browser's own Print → Save as PDF writes one slide per page. That is all the web and the desktop need. One thing must be probed in the deck frame's bead: whether a top-level document sandboxed without `allow-modals` still lets the reader print from the browser's menu. If it does not, the print instruction goes through Run, or the sandbox gains `allow-modals`. That is a policy change and goes to mckean on a card.

**On the phones.** The page is still loaded from bytes with scripts off. The app adds a native bar for a deck: previous, next, `3 / 12`, and Present. It steps by scrolling its own web view by one band (`WebView.scrollTo` on Android, `scrollView.setContentOffset` on iOS). These are native calls that need no page script. It counts slides from the content's height over one band's height, so it reads no slide count from the file. Present is landscape with the bar and the system bars hidden, with taps on the left and right thirds stepping back and forward. PDF is native too, from the same print CSS: Android's `WebView.createPrintDocumentAdapter` through the `PrintManager` (which offers Save as PDF), and iOS's `WKWebView.createPDF` handed to the share sheet. Neither runs a page script.

The other way to step natively would be to cut the file into one document per slide and page through them with the media viewers' pager (`HorizontalPager`, `TabView` `.page`). It is not proposed. The app would parse HTML in Kotlin and Swift and re-dress each slide with the head's styles, which breaks on any deck the frame did not write, and it would duplicate in two apps what CSS scroll snapping already does in the web view. Scrolling one web view keeps the deck one document, so a slide's styles and the reader's position need no rebuilding.

**On the desktop.** footplate opens pages in the browser, so a deck there is the web deck. Its page pane shows `deck` from `page_kind` and adds a Present button that opens the blob at `#s1`.

### 3.3. Boards (bead question 3)

**What the file holds.** A board's body is lanes of frames:

```html
<section class="lane" id="signup">
  <h2>Sign-up, three variants</h2>
  <section class="frame phone" id="signup-a"><h3>A: one field</h3>…</section>
  <section class="frame phone" id="signup-b"><h3>B: two steps</h3>…</section>
  <aside class="frame note" id="signup-why"><h3>Why</h3><p>…</p></aside>
</section>
```

A lane is a row and a frame is a box of a named size: `phone` (390 by 844), `tablet`, `desktop` (1280 by 800), `note`, or free. Its contents are HTML drawn with the frame's tokens, or a `data:` picture. The board frame lays the lanes out with CSS grid, so the author places nothing by coordinates. Agents place boxes badly by number, and a layout the frame computes looks alike from one builder to the next. The canvas is as wide as its widest lane.

**What the viewer adds.** Pan and zoom, natively. The web view and the desktop's browser already pan a wide page and zoom it with the browser's own zoom. Under Run, the board frame's script adds a fit-to-screen overview and a drag to pan. On Android the app turns on zoom for a board alone (`setSupportZoom`, `builtInZoomControls` with `displayZoomControls` off, `useWideViewPort` and `loadWithOverviewMode`, so it opens zoomed out to the whole board). On iOS the web view's scroll view zooms (`maximumZoomScale`, and opening at the scale that fits the board's width). Whether either app opens a board fitted to its width without help from the page is to be probed in the board beads. If one does not, the frame's viewport line is the lever.

**How a comment points at a frame.** A comment note gains an optional anchor, `at`, of two parts: the hash of the page file the reader was looking at, and the `id` of a slide or a frame in it (`at=<hash>#signup-b`). The hash ties the anchor to one version's bytes. A page is revised and the phones can show an older version, and the same `id` may name another frame, or none, in a later version, so an `id` alone could not say what was commented on. The yard keeps a page's anchors on its `BlobRef`, read from the bytes with the kind: each slide's or frame's `id` with its first heading, at most 200. A view offers "Comment on" with that list, so the phones need no access to the page's layout. Decks get the same anchor for free: the current slide, which the app knows from its scroll position. A comment with an anchor shows the anchor's heading as it was in that version ("on B: two steps, version 3"), and opening it opens that version's file and marks the frame or slide there. A view showing another version does not mark the `id` in it, even where it matches, and offers that version instead. The phones mark it with a style rule for that `id`, added to the bytes as they add the policy meta today (`withPolicy`), and scroll a deck to that slide. The yard refuses an `at` whose hash is not a file of one of the page's versions, or whose `id` that file's anchors do not hold. The frame contract asks for an `id` on every slide and frame, and `yardr bead note --page` refuses a deck or board fragment where one is missing, so the anchors are always there to point at.

**How a board feeds a picture card.** A person picks between variants on an ask card, which shows pictures and not pages. So the board goes on the ask as its context (`--file board.html`), and each variant goes on its option as a picture (`--option-file 1=signup-a.png`), shot from the board by the agent as builders already shoot pages for their notes. The card is the decision and the board is the explanation. Nothing new is needed for that. An option that names a frame of a page directly (`--option-file 1=board.html#signup-a`, drawn by each app as that frame alone) would save the shots, but it needs every app to render a page inside a card. It is left for later (section 4).

### 3.4. How agents are told to make each kind (bead question 4)

The mechanism that exists is the frame. A frame is the template an agent writes into, `yardr page show` prints its contract, and a line or the yard chooses it. Decks and boards are a frame each. The only thing new is that a line may name a frame per kind:

```yaml
api: 5
frames:
  page:  frames/page.html
  deck:  frames/deck.html
  board: frames/board.html
```

`frame: <file>` stays valid and means `frames: {page: <file>}`. A line gives one or the other, not both. Each kind resolves on its own, by the three steps of the frame design: the depot's active line's frame for that kind, then the yard's, then the default line's. A brand line that brings only a document frame still gets the default deck. The frame for a kind must say that kind in its own head (`<meta name="yardr:kind" content="deck">`), and `pack check` refuses a deck frame that does not, so a page made in it always carries its kind. The document frame says none. The embedded `pageframe` line carries all three.

The author names the kind when it makes the page:

```
yardr page show --kind deck                 # prints the deck frame's contract
yardr page publish --kind deck --page deck.html --title "The week, 14 Dec"
yardr bead note yardr-xxxx --kind board --page board.html --title "Sign-up variants"
```

`--kind` defaults to `page`, so every command typed today means what it did. `FramedPage` gains `Kind`, so a later rebuild dresses a deck in a deck frame. A page sent whole with `--file` may be a deck too, if its author writes the meta line. It looks like whatever its author made.

This reopens the frame design's decision 1, one frame per pack, in the way that decision left open. A new frame key instead of the map (a `deck_frame:` key, a separate frame-only line per kind) was weighed. It costs a key per kind forever, and two frame-only lines cannot both be a scope's active frame, so separate lines would need the selection rule of section 3.2 of the frame design to grow a kind anyway. The map is the smaller change.

### 3.5. Scripts in the page views (note of 13 Dec, "we can introduce scripts")

Nothing above needs a page's script in any view. Decks step and print by CSS and native calls, boards pan and zoom natively, and anchors come from the yard's read of the bytes. Under Run on the web, the frames' scripts improve them, as the document frame's does today. So this design does not ask for the script rule to move, and turning scripts on stays a separate choice, mckean's (section 5, question 1).

What that choice would mean, view by view, if it is ever taken:

- **Web and desktop.** Nothing new. "Scripts" is which pages open under `scriptedPolicy` on the sandbox origin, which exists. The origin is local only, and the edge carries no Run.
- **Android.** Turning `javaScriptEnabled` on in a web view that has no JavaScript interface (`addJavascriptInterface` is not used), no network (`blockNetworkLoads`, the 403 intercept, the dead proxy), no storage, and navigation only by a tapped link. Not checked, and to be probed before any such change: WebRTC, whose UDP to a STUN server does not go through an HTTP proxy, and whether a script can produce a navigation the tap check accepts.
- **iOS.** Turning `allowsContentJavaScript` on behind the `data:`-only content rule list and the non-persistent store. Not checked: what `WKContentRuleList` does to WebRTC.
- **What a page's script must not reach**, in every view: the yard's API and the app's session or pairing, the app's cookies and storage, other pages, and the app's own navigation. Those are held today: on the web by the sandbox's opaque origin and `connect-src 'none'`, on the phones by the web view settings above (not by headers, since the page is loaded from bytes). The network is not fully held, and the design does not claim it is. Under `scriptedPolicy` on the web a script can still navigate its own top-level page away with data in the address, a `<link rel="preconnect">` opens a connection, and WebRTC sends one STUN request; `Connection-Allowlist` closes the first two on Chromium 152 and later and only narrows the third, and no other browser honours it (`docs/web.md`, the sandbox origin's section; the comment on `scriptedPolicy` in `internal/web/beads.go`). Run accepts those residuals today because it is offered only on the yard's own machine and only on the reader's click. Turning scripts on in a phone view would accept the same residuals, or whatever the probes above find, for every page it covers.
- **Which pages, if any, would run scripts.** Not by kind. The kind is a line any author writes, and a page crosses from peer yards, rides on asks and arrives in mail as bytes alone, so a script gate on the kind is a gate anyone opens. A gate, if mckean wants one, is a separate trust decision on where the bytes came from, which the yard knows and the bytes cannot forge: a page version published in this yard, by a member of this yard, through its own commands. A file taken from a peer (`takeFile`), a file on a peer's ask, a page in mail from outside the yard, and a page sent whole with `--file` by someone who is not a member, always open with scripts off, in every option but 5.1(c). Even inside that gate the operator accepts script execution from bytes an agent wrote: a fragment dressed in a trusted frame may carry its own `<script>`, so a trusted frame does not make a page's scripts trusted. Section 5, question 1 puts these as the options.

### 3.6. A page that gives something back: forms (note of 13 Dec)

A form is yardr-212y's to design: where an answer goes, who may set that, and the limits. This design fixes only the shape that keeps it inside the page views as they are. The page declares a form in its markup (`<form data-yardr-form="…">` with named fields). The view reads that declaration from the bytes and draws its own native form, or its own HTML form on the web view's origin. The page's script, where it runs at all, never submits: `form-action 'none'` stays on both policies, and the phones keep scripts off. The view shows the reader what is sent and to whom, and sends it under the reader's name on the reader's tap. The smallest target is the comment path that exists: a comment note on the page with the fields as text, which already wakes the publishing bead's session (`pageCommentPointer`).

A form differs from an ask. An ask is the yard asking one named person one question, with options whose answer moves a bead. A form is the page's author collecting fields from whoever reads the page, perhaps many people. A card is still the right thing when the answer is one person's decision about a bead.

### 3.7. A page's small server side (note of 13 Dec, workerd)

Not now. Read on 14 Dec from workerd's README (github.com/cloudflare/workerd): "`workerd` is not a hardened sandbox," and it says to run possibly malicious code "inside a virtual machine or another secure sandbox". A page's code is written by an agent and read by people who did not write it, so on the yard's machine it would need a VM around a second runtime. That runtime is a C++ binary shipped through npm or Docker, versioned by date, and it would have to be shipped and kept current beside one Go binary. Each Durable Object keeps its state in SQLite on local disk. "Distributed" in the README is an experimental cluster over an object-store bucket, with peer traffic "authenticated with the cluster key but unencrypted". One yard on one machine has no use for that. Who may reach a page object, and as whom, would have to be answered through the edge's identity, which pages do not cross today (yardr-7hqe). The workerd.dev page itself renders by script and gave only its title, so who runs it was not confirmed.

What exists carries the first uses. Shared state for a poll or a sign-up list is the yard's store, reached through the form channel: each submission a comment note, which the view can count. Anything with real logic is an app or a preview, a process started from a depot, which the yard already supervises with caps and logs.

## 4. Left out

- Live co-editing, an in-app slide editor, and import from PowerPoint or Figma: the bead leaves them out.
- Cutting a deck into one document per slide for a native pager (section 3.2): two parsers in two apps for what scroll snapping does.
- Coordinates on a board (frames placed at x and y): agents place badly by number, and grid lanes look alike across builders. A later board frame can add an absolute layer if people ask for one.
- An option file that names a frame of a page (section 3.3): it needs a page rendered inside each app's card. Pictures carry the pick today.
- PDF made by the yard (a headless browser on the server): every view already has a print path from the page's own CSS.
- Slide transitions, animation and embedded video: they need scripts or media the policies refuse.
- Turning scripts on in any view, forms' targets and limits (yardr-212y), and a page's server side (section 3.7).
- A slide count kept in the file or the store: the phones count from the layout, and the anchors list gives the web its number.

## 5. Open questions

These are mckean's. Each lists its options, what each costs, and the one I would take.

1. **Scripts in the phones' page views.** The kind is never the gate in any option (section 3.5), since any page can declare it. (a) Keep them off everywhere, with scripts only under Run on the web, as today. Costs nothing, and decks and boards need nothing more. (b) Turn them on only for page versions published in this yard by its own members, and keep them off for every file from a peer, on a peer's ask, in mail from outside, or sent whole by a non-member, after a probe bead per app on WebRTC and script navigation. Costs two probe beads, a provenance check on every page the apps open, a standing duty to re-check with each OS release, and accepting the residuals of `scriptedPolicy` (self-navigation, preconnect, a STUN request) or what the probes find, for agent-written script, on the phones as well as under Run. (c) Turn them on for every page. Same probes, and the operator accepts script execution from any bytes that reach the yard, pages from peer yards and outside authors included, with the same residuals. I would take (a), and come back to (b) only for a need that CSS and native calls cannot meet; (c) I would not take.
2. **Reopen "one frame per pack" as a `frames:` map at API 5** (section 3.4). (a) The map, with `frame:` kept as its `page` entry. Costs an API rise and a resolution per kind. (b) Decks and boards only as whole files with no frame. Costs nothing in the yard, but every builder's deck looks different, which is the thing the bead asks to avoid. I would take (a).
3. **The kind in the bytes, read by the yard into `page_kind`** (section 3.1), against a field on the page's bead. The bead field costs nothing to read, but is lost on peers, asks and mail and can disagree with a version. I would take the bytes.
4. **The order.** The yardmaster's guess was deck first with native stepping on the phones, board second. I agree, with one change: the deck frame and the web view land first and are usable alone (open, present in the browser, print to PDF), and the phones' native bars follow. Native stepping is not needed to read a deck on a phone, since a swipe snaps to the next slide. The alternative is all four views in one step, which holds every deck back until the slowest app ships.
5. **Printing from a sandboxed page** (section 3.2). If the probe finds that the browser will not print a page sandboxed without `allow-modals`: (a) add `allow-modals` to `pagePolicy`, which also allows `alert` and `confirm` but no script runs under that policy to call them; or (b) print only under Run. I would take (a), on a card naming the policy.
6. **Forms go to yardr-212y** with the shape of section 3.6, rather than growing here. I would take that.
7. **workerd: not now**, for the reasons of section 3.7.

## 6. The beads it would become

In landing order. Beads 1 to 7 are the deck step, and beads 8 to 12 the board step, which waits until decks have been used.

1. **yardr: read a page's kind from its bytes.** Goal: `BlobRef.PageKind` (`page_kind`) set from the head's `<meta name="yardr:kind">` for `deck` and `board`, wherever the yard builds a page's ref (`noteFiles`) and where a peer's file is taken (`takeFile`). Where to look: `internal/store/blobs.go`, `internal/store/peerfiles.go`; run `sh .yardr/test sizes internal/store` first. Done when a page with the line reads as its kind in `yardr bead files`, `/pages/<id>`'s JSON and the socket's page calls, and a page without it, or with an unknown value, reads as before.
2. **yardr: a frame per kind (`frames:`, pack API 5) and `--kind`.** Goal: section 3.4. `frames:` beside `frame:`, the kind's meta line checked in each frame, resolution per kind in `pack.FrameFor`, `--kind` on `yardr page show`, `yardr page publish` and `yardr bead note`, and `Kind` on `FramedPage`. Where to look: `internal/pack/frame.go`, `framefor.go`, `dress.go`, `internal/cli/page.go`, `pagekept.go`, `bead_note.go`, `docs/pack-api.md`. Depends on 1. Done when an API 4 line works unchanged, a line with only `frame:` gets the default deck for `--kind deck`, and `pack check` refuses a deck frame without its meta line.
3. **yardr: the default deck frame.** Goal: `packs/pageframe/frames/deck.html` (section 3.2): slides, layouts, notes, scroll snapping with `scroll-snap-stop: always`, print CSS, a Run-only script for the counter and keys, and the contract comment `yardr page show --kind deck` prints. Dress refuses a slide with no `id`. Includes the print probe of question 5. Depends on 2. Done when a deck made with it steps by Space and swipe with scripts off, a fast wheel turn or a fling from slide 1 lands on slide 2 and not later (checked in Chrome and Safari), prints one slide per page, and is shot at 1280 by 800 and at phone width.
4. **yardr: decks on the web view.** Goal: `/pages/<id>` shows `deck` and a Present link (`#s1`), and `docs/web.md` says how to present and print. Where to look: `internal/web/keptpages.go`, `templates/page.html`. Depends on 1 and 3. Done when the page's JSON and HTML carry the kind and the link, and a shot shows them.
5. **footplate-android: decks in the page view.** Goal: for `page_kind` deck, a native bar (previous, next, `n / N`), stepping by `scrollTo`, a landscape present mode, and Save as PDF through `createPrintDocumentAdapter`, all with JavaScript off. Where to look: `ui/PageView.kt`, `ui/PagesScreen.kt`, `api/Wire.kt`. Depends on 1 and 3. Done when the default deck steps, presents and exports on a device or emulator with the page's settings unchanged.
6. **footplate-ios: decks in the page view.** Goal: as bead 5, with `setContentOffset` and `createPDF` through the share sheet. Where to look: `UI/PageWebView.swift`, `UI/PagesScreen.swift`. Depends on 1 and 3. Done as bead 5.
7. **footplate (desktop): decks in the page pane.** Goal: the page pane shows `deck` from `page_kind` and a Present button that opens the blob at `#s1` in the browser, through the same `open_gate` as Open. Where to look: `src/window/pages.rs`, `src/api.rs` (`Address::page_url`). Depends on 1, and on 3 for a deck to try it on. Done when a deck's pane shows the kind and Present, a document's pane shows neither, and Present opens the first slide.
8. **yardr: the default board frame.** Goal: `packs/pageframe/frames/board.html` (section 3.3): lanes, sized frames, notes, a Run-only overview and drag, and its contract. Dress refuses a frame with no `id`. Depends on 2. Done when a board made with it reads by scrolling and browser zoom with scripts off, and is shot.
9. **yardr: comments that point at a slide or a frame.** Goal: a page's anchors (`id` and first heading, at most 200) on its `BlobRef`, an optional `at` on a comment of the file's hash and the `id` (section 3.3), refused when the hash is not a file of one of the page's versions or that file does not hold the `id`, shown on `/pages/<id>` with the version it was written on and a "Comment on" choice, and carried by the socket's page calls. Where to look: `internal/store/keptpage.go`, `blobs.go`, `internal/rpc/userpages.go`, `internal/web/keptpages.go`. Depends on 1. Done when a comment on `signup-b` of version 1 reads as "on B: two steps, version 1" on the web and in `yardr page show <id>`; after a version 2 that drops or renames `signup-b`, the comment still names version 1 and opens it, and version 2 is shown with no mark; and an `at` with another page's hash, or an `id` its file lacks, is refused.
10. **footplate-android: boards and anchored comments.** Goal: zoom on for boards, opening fitted, "Comment on" from the anchors, a deck's comment on the current slide, and an anchored comment that marks its frame. Depends on 8 and 9. Done when a board pans and zooms and an anchored comment round-trips with scripts off, marking its frame only in the version it was written on.
11. **footplate-ios: boards and anchored comments.** As bead 10. Depends on 8 and 9.
12. **footplate (desktop): anchored comments in the page pane.** The anchor's heading and version on each comment, and "Comment on" from the anchors of the version shown. Depends on 9.

No bead is proposed for scripts in the phones, forms or a page's server side. Those wait on questions 1, 6 and 7.
