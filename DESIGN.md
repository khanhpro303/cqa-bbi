# Design

## Source of truth

Status: Active. Updated: 2026-09-16. Product surfaces: CQA web application and its sign-in page, with current focus on the Service Quality dashboard and insight-detail dialog. Evidence reviewed: `README.md`, `frontend/src/plugins/vuetify.ts`, `frontend/src/App.vue`, `frontend/src/views/ServiceQuality.vue`, `frontend/src/components/InsightWordcloudPanel.vue`, and the supplied mobile screenshot.

## Brand

Professional, clear, and operational. Red is the primary BBI accent and should signal selection or priority without reducing legibility. Avoid decorative styling that competes with customer-service data; the places for play are the scene beside a module's title and the mascot of the in-app chat.

## Product goals

Help service teams scan operational state, understand AI-classified conversations, and reach source conversations quickly. Preserve accurate data presentation at all viewport sizes. Non-goal: introducing a separate visual system outside Vuetify. Success means labels, counts, actions, and states remain unambiguous on desktop and mobile.

## Personas and jobs

Owners and admins configure channels and analysis; managers monitor quality and response queues; agents inspect classified conversations. They need fast scanning, trustworthy counts, and direct navigation to evidence.

## Information architecture

Tenant-scoped navigation leads to dashboards, channels, jobs, messages, CRM, and settings. Service Quality presents filters, summary KPIs, data-source health, content insights, and the conversation queue. Insight details pair a keyword/count list with its matching source conversations.

## Design principles

Keep operational values visually stable; preserve content hierarchy under localization and wrapping; use progressive detail in dialogs; prefer existing Vuetify components and theme tokens; keep controls discoverable and keyboard accessible.

## Visual language

Use the Vuetify light/dark themes and their `primary`, `surface`, `background`, and semantic status colors. Cards use the configured rounded `lg` shape and light elevation or outlined variants. Typography follows Vuetify type classes. The one text font is Google Sans, self-hosted and set through `--cqa-font` (see `frontend/public/assets/fonts/README.md`); components never name a font, except monospace for code. Spacing uses Vuetify utilities and the existing 8px-oriented rhythm. Motion should be functional and brief, except in the scene of a module's title and in the mascot of the in-app chat. Two motions carry meaning: what a bot says and the numbers of scorecards decode into place, and dots run while a bot is at work (both under Components). Use Material Design Icons already shipped with the app.

## Components

Vuetify owns cards, dialogs, buttons, fields, selects, alerts, chips, tables, and layout primitives. Repository components own domain presentation. Pages split into sections (Settings, AI Engines) use `SectionPage.vue`: a grouped, sticky menu beside the content, or one select when the page is narrow. The page passes the groups; the component owns the look, the links and the URL query. A province is always drawn with `components/geo/ProvinceShape.vue` (its border from the shared map, in its own color) next to its name; the color identifies the province and never carries a status. A number per province goes on `components/geo/ProvinceRelief.vue` (the country in 3D blocks, no map library), always with the same numbers as a list beside it. In keyword rows, the label consumes flexible width and may wrap; the numeric count is a non-shrinking, single-line value using tabular numerals.

Every module opens with `components/module-hero/ModuleHero.vue`: its title, description and actions in front of a small 3D scene that melts into the page (no frame, no banner). The scene is day in the light theme and night in the dark one, and only the thing or figure under the pointer answers it: things are pulled to it a little like a magnet and swing back when let go, figures hop. A new module picks two colors in `palettes.ts` and builds its scene in `scenes.ts` from the shapes and chibi figures of `kit.ts`; there are no model or image files. The scene is decoration: it loads after the page in its own chunk (three.js), is hidden from screen readers, rests when off screen, holds still under `prefers-reduced-motion`, and is simply absent where WebGL is. A scene can set `goal` to catch something thrown from its page: a booked Dropship parcel lands on the truck, new chatbot documents fly into the book. Both use `throwInto` in `module-hero/flight.ts`; a page only draws what flies. Pages inside a module (a job, a channel) keep a plain title with a back button.

The home page (`views/Dashboard.vue`) reads from the company to its details: the banner with the switch of every bot beside it (`AgentSwitchCard.vue`), one floating card with the range over the numbers (`HomeFigures.vue`: conversations first, with the share of each kind of channel; messages, jobs and channels do not follow the range), then activity beside cost and services, then charts. Its parts follow the width of the page through the `home` container. A row of activity that opens a conversation is a button; on a phone its words go under who and when.

The Service Quality page (`views/ServiceQuality.vue`) reads from the numbers to the conversations: one floating card with the filters over the figures (the share answered in time first), then sources beside charts, what people write about, the queue, and last the labels put on by hand, which do not follow the filters. `components/service-quality/QualityNav.vue` is the row that stays in view on a long page: it says which part is being read, glides to another, and puts a dot on a part that needs a look. Its cards share `service-quality/quality.css`: `.sq-card`, `.sq-head`, `.sq-table`, `.sq-icon`. A zone inside a card is a soft tint, not a second frame. Its parts follow the width of the page through the `quality` container. No other page may import a style sheet of the home page (`components/dashboard/*.css`): the build then loads it after the home page's own rules and changes its colors.

The pages of a job share one order: title with its actions, the card of job information, notices, four cards with a number, then the results. The debt report (`components/CustomerDebt/`) keeps it and puts one bar between the numbers and the customers: the total receivable split by payment date, from the oldest debt (dark red) over today (amber) to what is not due yet (blue). The groups under the bar carry the names and amounts and filter the customers; the thin bar of a customer uses the same parts and colors, which live in `debt.css`.

The in-app chat (`components/app-chat/`) is a panel docked at the right: it pushes the page, folds the side menu to its rail, and gives its place to an open artifact and to the guide. So a page must read well 720px wide on a large screen: size its parts by container queries, not by the viewport. What floats in the bottom right corner keeps clear of the panel with `--cqa-side`. The assistant wears the mascot the person picked as avatar (`mascotOf`). Each of the forty has a body in `mascot/zoo/` built from the shapes of `module-hero/kit.ts`, with its own way to walk in, greet, rest, work, be glad and be petted; there are no model files. One canvas serves them all and draws only while somebody can see it. The mascot steps out only when the mouse rests on its button, never by itself, and stays a picture under `prefers-reduced-motion`, without WebGL, or when the person turns it off. Whatever the assistant would change is a card with a button that names the act; nothing happens before it is pressed.

The test chat (`components/test-chat/`, `stores/testChat.ts`) is the one place to try a bot: a Sales agent, the documents, a team. It is docked like the in-app chat, one of the two at a time. The way in is one small robot above the mascot (`TestLauncher.vue`; in the top bar on a phone), the same for everybody, with a badge that tells it from a mascot that is a robot too. Under the mouse it calls out in a box whose words decode into place. It opens the panel on the bot the page is about (`testChat.openOn`). A page adds no button for it, unless the button starts the test of one certain thing, as on the card of a team (`testChat.open(mode, team)`); a page does not build a test chat of its own. Its chats are drawn by `ChatThread.vue` in the look of Zalo or Messenger, which changes nothing else. What sets up a test folds into one line above the chat. When the bot asks the person in charge, their chat opens by itself beside the panel and the message travels there; with no room for it, a push message on top of the chat leads there. The bot's messages decode into place and the dots of `BotWaiting.vue` run while it writes, in the color of the app. With reduced motion the messages come at once.

What a bot says comes in with `v-ascii-reveal` (`utils/asciiReveal.ts`, over the `ascii-reveal` package): the letters decode into place in under half a second, and again when the bound value changes. Put it on the element that holds the words, with `.chat` in a list of messages so that scrolling back plays nothing. The same directive on a group of scorecards takes its cards from `data-ascii="surface"` and its numbers from `data-ascii-value`; a number that changes later decodes alone, and cards further down play when they are scrolled to. Bind `!loading` where the numbers come later. It adds a child at the end of its element while it plays, so that element's styles must not ask for `:last-child`. Before the answer, `BotWaiting.vue` shows a small field of dots with light running through it, with the words of the state in its slot; `large` is for an empty dialog. A new bot surface or a new scorecard uses both. The real text is always in the page for screen readers and copying, and under `prefers-reduced-motion` the text simply appears and the dots hold still.

The pages before signing in (`layouts/AuthLayout.vue`) use the same scene, `login`, larger and beside the form: `alone` in its toy box puts it in the middle with everything in view. The layout owns the card, the brand and the switches for language and colors; a page in it gives an `h1` and a form. On a phone the form is one screen, with the scene in the room that is left above it. A field whose `autocomplete` ends in `password` makes the figures look away while it has the focus. Light or dark is remembered on the device (`useColorMode`).

A CRM tab is one floating card, read from top to bottom: `StatusTiles.vue` (counts that are also the filters), `.cqa-tools` (search first, then actions; `.cqa-tool-icon` leaves only the icon on a phone), the content, then `.cqa-empty` or a sticky `.cqa-foot`. The parts and the small pieces (`.cqa-pill` for a state in words, `.cqa-glow` for light under the pointer) live in `styles/surfaces.css`. Two or more views of the same data switch with `ViewModeToggle.vue`, not with tabs inside tabs. A value people paste elsewhere uses `CopyText.vue`; a search that asks the server waits with `useAfterTyping`. Files are sent with `KnowledgeFileDrop.vue`: one box to drop or pick, checked at once, with the state of each file in the list. A dialog gives the focus back to what opened it with `useFocusBack` in `utils/focusBack.ts`. A list of settings that each need a small form (`ProfileDialog.vue`) folds every one to a line with `<details class="cqa-panel cqa-fold">`: icon, name and state in the summary, the form below it. When a list has long details, show the list and one detail side by side instead of unfolding every card. Charts take their axis, grid and tooltip from `components/dashboard/chartLook.ts`; one count over time is `CountBars.vue`, with `groupDays` turning long ranges into weeks or months. A chart the assistant draws in the chat is `components/app-chat/ChatChart.vue`: its eight colors keep one order, are checked for color-blind readers in both themes (`app-chat/chart.ts`), and the numbers are always one press away as a table.

Work given to AI agents reads the same on every page (`components/agent-tasks`): the page starts with the box to write a task, then what the agents ask, beside a list that puts what waits for the person first. There, an agent is an `AgentTile.vue`: its letters in its own color, a light around it while it works, an amber ring while it waits for a person. `.cqa-ask` holds a question to the person, `.cqa-state` a state in small words.

The Messages page (`views/Messages.vue`) is one floating card where every channel is read and answered. It holds up to three panes that scroll on their own: the list (`InboxPane.vue`), the conversation (`ConversationPane.vue`), and the lane of CQA (`WorkLane.vue`) with the threads of agents, the evaluations and the classification. The width of the card decides how they share it (`room` in the view): the list folds to its faces when the lane needs the room and comes back under the pointer, a lane without room lies over the conversation, a phone shows one pane at a time. The title folds away while a conversation is open.

Two looks tell apart who sees what. In the colors of the chat app is what the customer sees; on the plain surface with the red of the app is what stays inside: the lane, the chip under a message (`WorkChip.vue`), and the reply box from the moment an agent is tagged with "@" (`ReplyBox.vue`), when its line, button and border change together. A box that turned internal turns back only when the person says so. The red thread (`RedThread.vue`) is the one ornament of the page: it leads from the message work began at to the thread that does it, light runs along it while the agent works, and it is amber while the agent waits for the person. Words that change place are seen going there (`motion.ts`): a task into its thread, an agent's answer into the reply box. What a channel takes (`send` of the API) comes from the server; the page never decides by the kind of a channel. What floats in the corner stands clear of the lane (`--cqa-lane`) and above the reply box (`--cqa-lift`).

Messages are drawn by `components/messages/ChatThread.vue` in the look of the app they come from. The colors of an app are one block of `--thread-*`, `--bubble-*` and `--head-*` variables in `styles/chat-skins.css`, for light and for dark, and what differs in shape is an `.is-<app>` rule in the thread. A new channel adds a block and, if it needs one, a rule. The look follows the app's colors, bubbles and order of things; logos, icons and artwork of the app itself are not copied.

People who depend on each other are drawn as a tree with `components/users/org`: `chart.ts` turns the settings into a forest and gives each card its place, `OrgCanvas.vue` draws it and glides the cards when it changes. Cards wear the shared avatar and the color of their department. Dropping a card only shows the change; a bar below says in words what it does and saves it. Everything a drag does can also be done in the dialog, which phones and keyboards use. A choice between none, view and edit is one three-step switch (`PermissionEditor.vue`).

A field that picks a person of the workspace is `components/users/UserSelect.vue` (one or `multiple`), and a person in any other menu is `UserListItem.vue`, so the avatar is always there. A kind of people in the same menu (customers, a department) sets `icon` instead.

The system log (`views/ActivityLogs.vue`) never shows an event code or a raw detail in its list. `components/activity-logs/events.ts` gives each code its area, icon and color, `story.ts` turns the detail the backend wrote into a sentence, and the names are `al_ev_<code>` in `i18n/activity-logs-*.ts`. A new event needs a name there; until it has one, the page falls back to a general name and shows the detail as it is. A sentence only says what the entry says. The original text stays in the details of the row, for support.

## Accessibility

Retain semantic buttons and links, visible `:focus-visible` outlines, meaningful labels, and keyboard navigation. Text and status colors must use theme tokens with adequate contrast. Wrapped content must not overlap, clip, or reorder its associated value.

## Responsive behavior

Desktop insight details use two columns; at 600px and below they stack into one column with a bounded keyword list. Long labels may wrap naturally. Associated numeric counts remain aligned at the row end and never wrap between digits.

## Interaction states

Support loading skeletons/progress, empty reports and keyword lists, recoverable errors, selected and hover states, disabled controls, and refreshed data that may remove the current selection. Slow refreshes should preserve the last valid report where possible.

## Content voice

Vietnamese is the default operational language, with English localization supported. Copy is concise, factual, and action-oriented. Reuse domain terms consistently, including “keyword”, “hội thoại”, “kênh”, and “chất lượng”.

## Implementation constraints

Frontend stack: Vue 3, TypeScript, Vuetify 4, Vite, and scoped component styles. Reuse theme variables and existing breakpoints. UI changes require focused component tests plus the full frontend test/build checks; responsive defects should be validated against the narrow mobile layout supplied by the user.

## Open questions

- [ ] Product owner: confirm the long-term minimum supported viewport width; this affects future density and truncation choices below 320px.
