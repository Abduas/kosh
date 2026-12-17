# Invest module plan

Status: phases 0 to 3 built 2026-12-16; phases 4 to 6 built 2026-12-17.

## Goal

Help one person (the owner of the Kosh account) answer three questions:

1. **How much can I invest this month, and where should it go?** Answered from their real income and spending in Kosh.
2. **Is this stock or fund halal, and why?** Shariah screening with the numbers shown. TASIS by default, AAOIFI alongside.
3. **Is it a good investment?** Fundamental, technical and news research, done by AI agents through Kosh's research system (below) and saved back into Kosh.

Plus **zakat**: Kosh already knows bank balances, cash and money lent, so most of the calculation is automatic.

## Owner's decisions (2026-12-16)

- Shariah method: **TASIS by default**, AAOIFI shown alongside.
- Gold: **physical gold only** (no Sovereign Gold Bonds, digital gold or gold ETFs).
- Broker: **Zerodha** (holdings through Kite Connect's free Personal plan).
- **Zakat in the first release.**
- Main research agent: **Instinct** (MCP, its own computer and browser). Claude and others must work just as well.

## Principles

- **Agents gather, Kosh decides.** Anything a program can compute (ratios, verdicts, indicators, zakat, purification), Kosh's Go code computes. Agents do what only they can: find and read sources, navigate sites with the owner's logins, judge a company's business and the news.
- **Kosh is the memory.** Every finding is saved with its sources, so any agent can pick up where another stopped.
- **Every fact has evidence.** A figure without a source, a period and a unit is refused.
- **Free data first.** Paid sources only where free ones fail.
- **Kosh records and calculates. It never places orders.** Zerodha access is read-only in code.
- **The advice is for the owner only.** Friends, members and share links never see Invest. Offering advice to others would need SEBI registration.
- **"Not a fatwa."** Always show the method and numbers behind a result, and where methods disagree.
- **Dime-simple screens.** Code stays separate (`invest*.go`, `invest_*` tables, `Invest*.tsx`, module `invest`), so it can be split out later.

## Data sources

| Need | Source | Cost | How |
|---|---|---|---|
| Daily prices, every NSE stock | NSE bhavcopy (BSE as fallback) | Free | `invest-prices` job each trading evening |
| Mutual fund and ETF NAVs | AMFI daily NAV file | Free | Same job |
| Gold and silver rates (gold value, nisab) | Published daily rates (IBJA or similar); check which is reachable from the server | Free | Same job; agent or manual as fallback |
| Shariah list | Nifty50 / Nifty500 Shariah constituents (TASIS-screened monthly) | Free | `invest-shariah-list` job, monthly |
| Results, announcements | NSE announcements RSS (public archives host) | Free | `invest-filings` job, hourly, creates research tasks |
| Fundamentals | Agents: Screener (owner's login, in the agent's browser), annual reports, exchange filings | Free | Research system; FinEdge API (₹2,000 a month) only if needed |
| Zerodha holdings | Kite Connect Personal API | Free | "Sync with Zerodha" button (login each time; token lasts a day) |
| Zerodha trade history | Console tradebook export (the API gives only today's trades) | Free | CSV import |
| Other holdings | CDSL/NSDL CAS PDF, manual entry | Free | Parsed on the phone |

**Check first:** NSE often blocks cloud servers. Before Phase 3, fetch one bhavcopy, the AMFI file, a gold-rate page and the Nifty Shariah list from the CraftIt server. Fallbacks: BSE, then an agent or the phone uploads the file.

Prices are stored only for the **universe**: Shariah lists, holdings and watchlist (about 600 instruments, roughly 750k rows over 5 years).

## The research system

This is the part that lets Instinct, Claude or any MCP agent do research at full strength without guessing what Kosh wants.

### 1. Research tasks: work orders, not open-ended chat

Kosh writes the work down as tasks. An agent never has to decide what to do next.

- `invest_tasks`: kind, stock, priority, why it exists ("Q3 results filed 12 Dec"), status, the agent holding it, lease expiry, playbook version, created and finished times.
- **Statuses:** `open → claimed → submitted → accepted` (or `rejected` with reasons, which goes back to `open`), or `expired` when a lease runs out without a submission (also back to `open`).
- **Lease:** a claim lasts 30 minutes and can be renewed. Two agents never work on the same task, and a crashed agent's task comes back by itself.
- **Created by:** the daily `invest-filings` job (new results), the monthly list job (a stock joined or left the Shariah list), fundamentals older than 90 days, a ratio within 2 points of a limit, a new watchlist stock, a TASIS/AAOIFI disagreement, a thesis check after results, and the owner ("research Tata Elxsi").
- **Priority:** holdings, then watchlist, then the rest of the universe; borderline compliance goes first within each group.

Task kinds (each has a playbook):

| Kind | Agent delivers |
|---|---|
| `fundamentals` | One period's figures from the balance sheet, P&L and cash flow, with evidence |
| `business_activity` | Segments and revenue shares, any non-permissible lines, a halal / doubtful / not-halal judgment with reasons |
| `results_review` | What changed this quarter and what it means for the thesis |
| `news_scan` | Material events since the last scan (rated, sourced) |
| `thesis` | Why own it, the risks, and what would make the owner sell |
| `verify` | An independent second reading of figures another agent submitted |

### 2. Playbooks: written instructions for each task kind

Each task kind has a versioned playbook stored in Kosh (Markdown in the repo, embedded in the binary):

- **Where to look, in order:** Screener company page or its Excel export, the annual report on BSE/NSE, the exchange's results filing.
- **Exact field definitions for TASIS.** For example: interest-bearing debt = long-term + short-term borrowings + current maturities of long-term debt (state whether lease liabilities are included), and which line is "interest income".
- **Pitfalls:** consolidated vs standalone (TASIS uses which; record both if possible), ₹ crore vs lakh, fiscal year ends, restated figures, banks' and NBFCs' different layouts.
- **Output schema** with one worked example.
- **What counts as done.**

They're served three ways, so every client gets them:
- **MCP resources:** `kosh://playbooks/fundamentals` and so on. Today `resources/list` returns an empty list.
- **MCP prompts:** `research_session` ("work through Kosh's research queue") and `research_stock`. Today `prompts/list` is empty.
- **Inside the task brief itself**, for clients that only use tools.

A submission records the playbook version, so when a playbook improves, Kosh knows which old findings to recheck.

### 3. The brief: everything for one task in one call

`claim_task` returns a **brief**: the task and why it exists, the stock's identity (NSE symbol, BSE code, ISIN, Screener URL), what Kosh already has (last fundamentals, previous notes, current screens and how close each ratio is to its limit), the playbook, the output schema, and the owner's context as permitted (plan and goals, not transactions).

An agent with a browser can start immediately, with no back-and-forth.

### 4. Evidence on every figure

Each submitted figure is `{value, unit, period_end, basis (consolidated/standalone), source_url, location (page, table or line), quote (the text as printed), retrieved_at}`.

Agents with a computer can also upload the source file itself (the Screener Excel export, an annual-report PDF) through **`get_upload_link`**. This one-time Kosh URL streams the file into the bucket. Kosh never hands out bucket credentials.

### 5. Kosh checks every submission

Deterministic Go checks run before anything is accepted. Each failure comes back as a specific, fixable message:

- **Balance sheet adds up:** assets ≈ liabilities + equity, within 1%.
- **Units sanity:** implied market cap (price × shares) against the figures. "total_assets looks like ₹ lakh, not crore."
- **Continuity:** a jump of more than 3× from the previous period needs a note.
- **Period matches the task;** consolidated or standalone is stated.
- **Schema:** required fields and sources present.
- **Uploaded files are parsed by Kosh, not the agent.** For a Screener export, Kosh reads the figures from the file and compares them with what the agent typed. (The export's layout must be confirmed first.)

Then the **two-source rule:** if a TASIS ratio lands within 2 points of its limit, or the result disagrees with the Nifty Shariah list, Kosh opens a `verify` task. It must come from a different source or a different agent. Kosh accepts the figures only when both agree within tolerance.

### 6. Facts and opinions kept apart

- **Facts** (figures, filings, business segments) are checked, versioned and never overwritten. A correction adds a new version.
- **Opinions** (notes, theses, news reads) are saved as they are, with the agent's name and date, and never feed a verdict directly.
- A **thesis** per holding lists "sell if…" conditions. After each result, a `results_review` task checks them and tells the owner if one is hit.

### 7. Agent profiles and the audit trail

- Each connection can state what it can do (`browser`, `computer`, `login:screener`). Tasks that need them (for example, an export that needs a Screener login) go only to agents that have them. Instinct gets everything; a chat-only client gets reading tasks.
- `invest_task_events` logs every claim, submission, rejection and acceptance. The owner can see "Instinct did 12 tasks last night, 1 rejected: units".
- **Per-agent quality:** acceptance rate, rejections by reason, how often its verdicts disagree with the Nifty list. This shows whether Instinct or Claude does better.
- **Golden set:** 5 stocks with figures checked by hand. A new agent or playbook runs them first, which tests it before its results count.

### 8. Safety

- Agents can write only to Invest research tables, through the research tools. They can't touch Money, People or settings, and they can't delete anything.
- Text from web pages, filings and agents is data, never instructions. Playbooks tell agents the same about the pages they read.
- Screener and Zerodha logins stay in the agent's browser or with the owner. Kosh never stores a Screener password.
- Per-section permissions (Phase 0) limit what each agent can read.

### Research tools (MCP, section `invest`)

| Tool | Kind | |
|---|---|---|
| `research_queue` | read | Open tasks for this agent's capabilities, by priority |
| `claim_task` | write | Lease a task and get its brief |
| `renew_task` | write | Extend the lease |
| `submit_task` | write | Submit the output. Returns accepted, or rejected with fixable reasons |
| `release_task` | write | Give a task back, with a reason ("Screener asked to log in") |
| `get_upload_link` | write | One-time upload URL for a source file |
| `request_research` | write | Ask for a task ("research Tata Elxsi") |
| `get_playbook` | read | A playbook by kind (for tools-only clients) |
| `invest_overview` | read | Plan, surplus, holdings, halal status, drift |
| `get_stock` | read | Everything Kosh knows about one stock |

**A session for Instinct or Claude:** "Use the research_session prompt" → loop: `research_queue` → `claim_task` → do the work → `submit_task` → fix any rejection → next task, until the queue is empty or the budget runs out. The prompt carries the loop and the budget (for example 10 tasks or 30 minutes).

## Phases

### Phase 0 · Agent permissions per section (built 2026-12-16)

- Migration: `sections TEXT` on `agent_connections` (NULL = everything, so existing connections keep working). The `capabilities` column waits for Phase 4.
- Sections: `money` (accounts, transactions, people and loans, budgets, interest), `money_summary`, `vehicles`, `work`, `invest`. Logic lives in `agent_sections.go`.
- Every tool declares its section, and `alsoNeeds` covers arguments that reach another one (`paid_from` on a vehicle log needs Money). `get_overview` and `get_lists` show only allowed parts. `delete` checks per kind. `kosh_api` checks the route, plus links in the body, and refuses `/api/bootstrap` unless the connection sees everything.
- New tool `monthly_totals` (section `money_summary`): income, spending and savings per month with averages, and nothing else.
- Tool lists, the private-link instructions and MCP `initialize` all tell the agent what it can see.
- Settings → AI agents: "Can see" toggles on each connection and when making a link. All on is stored as everything. Turning Money off keeps Monthly totals.
- OAuth connections start with everything. The owner narrows them afterwards (no change to the consent page).
- Tests: `agent_sections_test.go`.

### Phase 1 · Money plan and zakat

- **Monthly surplus:** average income − spending over the last 3–6 months, leaving out transfers and loans.
- **Emergency fund:** a target in months of spending and the account that holds it.
- **Allocation buckets** (percentages) → "this month: invest ₹X, split into…". Goals with a monthly amount needed.
- **Physical gold:** purchases with grams, purity (24K/22K/18K), price paid and making charges. Value comes from the daily rate.
- **Zakat:**
  - The owner sets the zakat date (lunar year) and the nisab basis (silver or gold; silver is common in India and is the more cautious choice).
  - Kosh adds up cash and bank balances, money lent that's expected back (from People), gold (by purity), silver, and investments (stocks by the owner's chosen method: full market value, or the zakatable-assets share), then subtracts debts due now.
  - Each line shows its source. Push reminders go out 30 and 7 days before the date. Payment is recorded as an expense in a "Zakat" category.
- Tables: `invest_plans`, `invest_goals`, `invest_gold`, `invest_zakat_years`.

### Phase 2 · Holdings (built 2026-12-16)

- Tables: `invest_assets` (one row per instrument, shared, keyed by ISIN, else exchange and symbol, else name), `invest_trades` (quantities in thousandths of a unit, amounts in paise), `invest_broker_holdings` (what a synced broker holds), `invest_broker_syncs` and `invest_watch`.
- What's held: for a broker that has been synced, its own snapshot wins and its trades are history. Everything else is worked out from trades at average cost. A price seen in a sync also values the same asset held elsewhere.
- **Zerodha** (`invest_holdings.go`): the owner makes a Kite Connect Personal app with redirect URL `https://<kosh>/api/invest/kite/callback` and sets `KITE_API_KEY` and `KITE_API_SECRET` in CraftIt.
  - "Sync" visits `/api/invest/kite/start`, which needs the Kosh session and sets a single-use state cookie, then goes to Kite's login with `redirect_params=state=…`.
  - The callback checks the session and state, swaps the request token (SHA-256 checksum), and reads `/portfolio/holdings` (quantity + T1) and `/mf/holdings`. It replaces the snapshot, then logs the Kite session out. No Zerodha token is stored, and no order endpoint is called.
- Console tradebook CSV import: equity and mutual fund rows, F&O and the rest skipped, de-duplicated by trade id.
- Manual buys and sells for anything outside Zerodha (selling more than held is refused). A watchlist.
- Zakat counts shares and funds at market value. Ones without a price count at cost, with a note. The "zakatable share" method falls back to full value until Phase 3 brings company figures.
- Agents: `list_holdings` (read), `watch_stock` (write); `invest_overview` carries holdings totals.
- Not yet: CAS PDF import (password-protected PDFs need a pure-Go parser; revisit with Phase 3), and linking a buy to a Money transfer.

### Phase 3 · Prices and Shariah screening (built 2026-12-16)

- **One job, `invest-market`** (weekdays, `CRON_TZ=Asia/Kolkata 30 19 * * 1-5`), instead of three:
  - IBJA gold and silver (999, without GST): used when newer than a rate typed in.
  - AMFI NAVs for funds someone holds or watches.
  - The Nifty 500 list (weekly).
  - NSE's daily file for every share and ETF (series EQ, BE, BZ, SM, ST); BSE's when NSE fails.
  - Then the Shariah check, with push alerts.
- **Sources checked 2026-12-16:** NSE, BSE, AMFI, IBJA and the Nifty 500 CSV all answer a plain `Kosh/1.0` user agent. Not yet checked from the CraftIt server: the first run there will show.
- **History:** missing days are filled in newest first, about 115 a run, back 400 days. Prices for the whole market for 400 days take about 35 MB. Older prices are kept (three years) only for held or watched stocks.
- **The Nifty500 Shariah list has no public CSV.** niftyindices.com has none, and NSE's index API needs a browser session. It comes from an agent (`submit_index_list`) or an upload of NSE's index-page CSV. A Nifty 500 stock not on the list was screened out by TASIS, unless the Nifty 500 changed after the list's date (then "doubtful").
- **Screening (`invest_screen.go`):**
  - TASIS from Nifty's methodology: debt ≤ 25% of total assets; interest income ≤ 2.5% of total income; receivables plus cash ≤ 90% of total assets; annual consolidated figures.
  - AAOIFI: debt and cash plus interest-bearing investments each < 30% of market value (shares × average price over what Kosh has, up to 3 years); income that isn't permissible < 5%.
  - Verdicts are halal, not halal, doubtful or unknown, with the reason in words. Disagreements between the figures, the list and AAOIFI are shown.
  - The purification ratio is shown per stock.
- **Submissions are per person** (agents can't change someone else's verdicts), versioned, never overwritten, and checked before saving:
  - every figure needs a link and a location;
  - the figures must add up;
  - units are checked against market value;
  - a 3× jump needs a note.
- **Indicators in Go:** 50- and 200-day averages, RSI(14), 52-week range, distance from the high, volatility, one-year return.
- **Agent tools:** `get_stock` (with `needs`: what would make the verdict surer), `submit_fundamentals`, `submit_business_review`, `submit_index_list`. `list_holdings` now carries verdicts.
- **Screens:** a verdict badge on holdings and watched stocks; a stock panel (verdict, ratios, price chart, indicators) in a holding's sheet and for watched stocks; a Shariah list card with upload.
- **Moved on:**
  - Dividends and the "to purify" amount: Phase 5, with the stock page.
  - `invest-filings` (results create research tasks): Phase 4, with tasks.

### Phase 4 · Research system (built 2026-12-17)

- **Tables:** `invest_tasks` (one open task per stock and kind), `invest_task_events` (the audit trail), `invest_notes` (opinions), `invest_filings`, `invest_uploads`. New columns: `agent_connections.capabilities`; `invest_fundamentals.connection_id, reading_of, checked, check_note, playbook`; `invest_business.connection_id, playbook`.
- **Playbooks** (`playbooks/*.md`, embedded): fundamentals, verify, business_activity, results_review, news_scan, thesis. Each has front matter (kind, version, title); a submission records `kind@version`.
- **Tasks come from:**
  - the evening `invest-market` run (`planResearch`): a business review when there's none; figures when there are none or they're older than the latest financial year (31 March, due by mid-June); for holdings, a thesis and a news scan every 30 days;
  - **`invest-filings`**, a new hourly job (`CRON_TZ=Asia/Kolkata 5 7-23 * * *`): NSE's public announcements feed (`nsearchives…/RSS/Online_announcements.xml`, about ten hours deep; the old Financial_Results feed is stale). A results filing for a stock someone holds or watches opens a results review, and results to 31 March also open a figures task;
  - the two-source rule (below); news an agent marks as touching the Shariah screen (opens a business review);
  - the owner (Research sheet, the stock panel) or an agent on their behalf (`request_research`), first in line.
- Kosh's own tasks for stocks no longer held or watched are cancelled. A task an agent gives up on isn't asked for again for a while (30 days for figures, 90 for business).
- **Priority:** the owner's requests, then holdings, then the watchlist; within each, verify, business, figures, results, news, thesis.
- **Leases:** 30 minutes, renewable. A lapsed lease is open again and logged as "expired" against its holder when someone else takes it (no job needed).
- **Capabilities:** the agent states them once in `research_queue` (`can`: web, browser, computer, login:screener) and Kosh remembers them on the connection. Figures and second readings need `browser`. An agent that hasn't said is shown everything. (Not a setting in the app: it only routes work, it grants nothing.)
- **The brief** (`claim_task`): the task and why, the stock with Screener and NSE links, what Kosh knows (verdict, ratios, figures, business, notes, holding, needs), recent filings, the playbook and how to submit. A results review or news scan also gets the thesis's `sell_if`, and a news scan gets `since`.
- **Checks:** the Phase 3 figure checks, plus the year the task wants (a year ending another month is fine; older is refused). A rejection lists what to fix, is logged with a reason (units, evidence, missing, period, independence…) and leaves the task with the agent.
- **Two-source rule:** figures with a TASIS ratio within 2 points of its limit, or disagreeing with the Nifty500 Shariah list, are marked `pending` and a verify task opens.
  - The verify brief names the year, basis, figures and the documents the first reading used, **never the values**.
  - A second reading from the same agent must use different documents.
  - Readings agreeing within 1% (or 0.1% of total assets) are both `agreed`. Otherwise the stock shows **doubtful**, and a third reading is asked for. After three readings that don't agree, the owner gets a push.
- **Opinions** (`invest_notes`): results reviews (changes, a check of each sell condition, with a push when one is hit), news scans (dated events with links, impact, Shariah flag) and theses (why, risks, sell_if). They never change a verdict.
- **Uploads:** `get_upload_link` gives a one-time, one-hour URL (`PUT`/`POST /api/invest/uploads/{token}`). The file streams to the bucket (`research/…`) with its SHA-256: PDF, Excel, CSV, HTML, PNG or JPEG, up to 50 MB. The owner opens files from the Research sheet; HTML downloads, and files are served sandboxed.
- **MCP:** `resources/list` and `resources/read` serve `kosh://playbooks/<kind>`. Prompts: `research_session` (tasks argument) and `research_stock` (symbol). The HTTP agent page has a Research section.
- **Screens:**
  - a "Research by your agents" card on Holdings, opening a sheet with: ask by symbol, the queue (cancel any task), each agent's numbers for 90 days (done, rejected by reason, given back, timed out, disagreements with the list), recent activity and files;
  - the stock panel shows the thesis, the latest results review and news, the tasks waiting, and "Ask an agent to research it".
- **Not built:**
  - **Golden set:** needs hand-checked figures first; a new agent's numbers in the Research sheet show its quality meanwhile.
  - **Parsing Screener's export:** the layout is unconfirmed; uploads are kept as evidence only.
  - **Owner context in the brief** (plan and goals): agents with the invest section can already read `invest_overview`.

### Phase 5 · Dividends, purification and the stock page (built 2026-12-17)

- **Dividends** (`invest_dividends`): recorded by hand (optionally adding the income to Money under a "Dividends" category), from an income already in Money (Kosh suggests incomes from the last 400 days whose text says DIV/dividend, or names a held stock alongside ACH/NACH/ECS), or by an agent with `add_dividend`. Each keeps the purification percentage known when it was recorded; ones recorded before the figures came take today's.
- **Purification:** each dividend (amount plus TDS) × its stock's purify %, less what was given; giving is an expense under "Dividend purification" (`POST /api/invest/purify`), as interest given away works. Shown as a "To purify" card on Plan and Holdings and in `invest_overview`.
- **Zakat on the zakatable share:** a new optional `inventories` figure (fundamentals playbook v2). With the plan set to the zakatable share, each stock with inventories and shares outstanding counts at (cash and bank + receivables + inventories + interest-bearing investments) ÷ shares × units; the rest, and funds, at market value, and the zakat line says how many were counted which way.
- **Stock page** `/invest/holdings/{id}`: the holding and trades, the verdict with TASIS and AAOIFI ratios, what the company does with its segments, every figure with its source and page, earlier readings and their checks, research notes, price and indicators, dividends. Holding and watchlist rows open it; the sheet keeps a link to it.
- **Settings → Invest:** plan, zakat, the Shariah method, the Nifty500 list, dividends, research and Zerodha.
- The Plan tab's Shares & funds tile says how many holdings are halal, or how many need a look.

### Phase 6 · Screener's export, the golden set and zakat per holding (built 2026-12-17)

- **Screener's export, read by Kosh.** An `.xlsx` upload is parsed (a small reader in `screener_export.go`, no library): the "Data Sheet" is read by row labels, never cell positions: the balance sheet (Total, Borrowings, Receivables, Inventory, Cash & Bank, No. of Equity Shares) and the yearly P&L (Sales + Other Income as total income), in crore, dates as Excel days. Interest income isn't in the export. On `submit_task` with the upload in `files`, Kosh compares: figures whose source is screener.in must match within 1% (total assets, receivables, inventories, cash, shares; a typo or unit slip is sent back); figures from the annual report, and debt and income (Screener's borrowings include leases), are only compared, and the result is kept beside the reading (`file_check`). Without a bucket, an export can still be sent: Kosh keeps the figures it read, not the file.
- **Golden set.** The owner marks a reading "checked against the annual report" on the stock page (it then counts as agreed). Before figures or second-reading work, each agent does a `trial`: Kosh opens a task for one golden company, claimed by that agent, whose brief names the year and figures but never the values. A match (the usual 1% rule, every figure the owner has) opens figures work for that fundamentals playbook version; a miss gets one more trial on another golden company, and two misses (or none left) close figures work to it on that version. The agent is told which figures were off, never the owner's numbers. A golden reading an agent sent itself can't test it; a cancelled trial doesn't count. The Research sheet lists trials.
- **Zakat per holding:** on a stock's page, "Your plan", "Held long" (the zakatable share) or "Trading" (full value), in `invest_asset_prefs`.
- Fundamentals playbook v3 explains the export and trials.

### Later

FinEdge or another fundamentals API, fund look-through, and other brokers.

## Checks before each phase ships

`go vet ./...`, the tests (`invest_test.go`, `agent_invest_test.go`, playbook schema tests), `cd web && npm run typecheck`, `make build`. Schedule new jobs in CraftIt's Jobs tab.

## Still open

- Which gold-rate source is reachable from the server.
- Screener's export layout is read from public descriptions and a test workbook built to match; confirm it on a real export (upload one through an agent and look at the Research sheet).
