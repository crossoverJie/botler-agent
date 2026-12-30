# AGENTS.md

This file is for AI coding assistants (and any contributors) working in this repo. It explains the project structure, commands, conventions, and the security boundaries that must not be broken.

## Project overview

`botler-agent` is a **general-purpose, lightweight personal agent framework**: it receives messages from Telegram / Feishu / WeChat and uses `@earendil-works/pi-agent-core` + `@earendil-works/pi-ai` (the pi SDK) to autonomously complete short tasks within each data subproject under the data root (`DATA_ROOT`), then sends the results back.

Key design principles (understand before changing, do not break):

1. **The framework only defines boundaries, it does not hardcode business logic**: the operable directories (first-level subdirs of `DATA_ROOT`), the toolset (read/write/edit/run + schedule, where run is limited to existing in-project scripts and schedule only writes the fixed externalized `schedules.json`, neither is an arbitrary shell; memory runs get the explicit long-term `memory` tool, never a path parameter; `HISTORY_SEARCH_ENABLED=1` adds the read-only `history` tool for the bounded derived index; IM sessions additionally get an IM-only `clear_conversation_context` control), the post-write JSON-validity fallback, and automatic git commit. Business schemas and rules are self-described by each data subproject's root `AGENTS.md`, concatenated into the system prompt at runtime.
2. **Each message = a brand-new `Agent` instance**, but IM channels inject the most recent user-visible conversation turns as prompt context (isolated per channel + conversation, never shared across private chats/groups). The agent still has no internal tool-call / thinking memory, so any "retry/fix" must be a **self-contained instruction** (pointing to the file + location + how to change it), not relying on the previous conversation.
3. **App / data separation**: this repo (including `.env`) and the `DATA_ROOT` data directory are two separate locations. The data directory contains only the projects being operated on — no source code or secrets.
4. **Config externalized**: the system prompt, the real `.env`, and `providers.json` (custom model providers) live in `~/.botler-agent/` (overridable via `BOTLER_CONFIG_DIR`), reused across clones / machines. The source-dir `.env` is only a dev fallback.
5. **Path allowlist is a security boundary**: the agent's tools may only read/write first-level subdirs of `DATA_ROOT`. Do not relax `safePath`, do not add `bash`-class tools to the agent unless explicitly requested and the consequences are understood.

> **`main` is the Go implementation** (since v1.0.0). The TypeScript sources (`src/`, `package.json`)
> and the npm commands below are the v1 implementation; they are kept here only as the reference used
> by the parity harness and the Go test suite, and are not part of any release artifact.

## Commands (Go implementation)

```bash
go build -o botler ./cmd/botler   # build the binary (CGO-free, static)
./botler init                     # scaffold ~/.botler-agent/ (templates, never overwrites)
./botler "message"                # CLI mode: one message through the full pipeline (local debugging)
./botler                          # no args: start the persistent channels per .env
./botler wechat-login|wechat-logout   # WeChat iLink session management
./botler --version                # build version (works without DATA_ROOT)

make build-desktop   # dev build of the desktop client (cmd/botler-desktop -> ./botler-desktop)
make package-desktop # packaged desktop app with its icon in dist/<platform>/ (mygo.json drives
                     # it: .app + .dmg on macOS, .desktop entry + icons on Linux;
                     # PLATFORM=<goos>/<goarch> cross-builds another target; Windows does not
                     # compile yet)

gofmt -l .        # formatting (must be empty)
go vet ./...      # static checks
go test ./...     # unit + integration tests (must pass before committing)
go test -race ./...  # CI variant
make cover        # coverage -> coverage.out; must match CI: -coverpkg=./internal/... so the number
                  # covers the whole internal/ tree, not each package's own tests (see below)
make cover-check  # the CI gate: fails if coverage fell below coverage.baseline.json
make cover-update # raise the floor after adding tests (commits the new baseline)
                  # Refresh it from a CI run: a local ~/.botler-agent / .env lets a few
                  # env-dependent tests take extra branches (~0.7pt higher locally).
                  # A PR that adds untested code fails here; keep the baseline current instead of
                  # lowering it. `go run ./scripts/covercheck -min 70` is the ad-hoc variant.

# Process control / packaging helpers (Go programs under scripts/, not shell scripts):
go run ./scripts/botlerctl {restart [main|stable]|start|stop|status|logs}
go run ./scripts/install          # clone + build + init (idempotent)
go run ./scripts/parity           # differential test against v1 (scripted OpenAI-compatible stub)
# botlerctl implementation: detached child + .botler.pid (gitignored), log to botler.log.
# IMPORTANT: it only touches the repo dir — never DATA_ROOT or ~/.botler-agent/.
# Self-restart triggered *from chat* is NOT supported by the agent's toolset (see Common change scenarios).
```

## Commands (v1 reference)

> `src/` + `package.json` are the v1 TypeScript implementation, kept only as the reference used by
> `go run ./scripts/parity` and the Go test suite. The npm `botler` bin entry is gone — the only
> distributed artifacts are the Go binary and the Docker image.

```bash
npm install            # install dependencies
npm run init           # initialize ~/.botler-agent/ (.env template + providers.json template + system-prompt.md template)
npm start              # run: no args starts the persistent channel; a message arg enters CLI mode
npm start -- "message" # CLI mode: process a single message directly (local debugging)
npm run restart        # stop + pull latest code (git main) + npm install + restart in background
npm run typecheck      # tsc --noEmit type check
npm test               # node:test suite (all src/**/*.test.ts)
npm run cover          # c8 coverage of src/ (--all: files no test imports count as 0%, not dropped)
```

> Environment variables are in `.env.example`; the real config goes in `~/.botler-agent/.env`. `.env` is gitignored — do not commit real credentials.

## Module map (Go branch)

| Go package | v1 counterpart | Responsibility |
|---|---|---|
| `cmd/botler` | `src/index.ts` | entry: subcommands, CLI mode, channel service, explicit `paths.Validate()` |
| `internal/config` | `src/config.ts`, `src/providers.ts` | two-level `.env`, `providers.json`, every env key |
| `internal/paths` | `src/tools/paths.ts` | **security boundary**: lazy allowlist, `safePath`, `Validate()` |
| `internal/prompt`, `internal/greeting` | `src/prompts/system-prompt.ts`, `src/greeting.ts` | system prompt + routing prompt, greeting short-circuit |
| `internal/agentrt` (+`/adk`, `/fake`) | `pi-agent-core`/`pi-ai` | Runtime seam, tool loop, adk-go model adapter, deterministic fake |
| `internal/tools` | `src/tools/*` | read/write/edit/run/schedule/clear_conversation_context/memory/history + task context |
| `internal/runner` | `src/runner.ts`, `src/runner/decisions.ts` | two-phase routing, reply extraction, image refs |
| `internal/dispatch` | `src/dispatcher.ts` | dedup, serial queue, validation, self-heal, commit, logging |
| `internal/safety` | `src/safety/*` | post-write JSON validation, git commit/push |
| `internal/scheduler` | `src/scheduler/*` | schedule store, cron/interval/at/once, holidays, engine |
| `internal/logs` | `src/logging/*` | JSONL task logs, query/summary/token-stats/cleanup |
| `internal/identity` | — (new in Go) | sender/conversation Identity → isolated session keys + memory tier ownership |
| `internal/memory` | v2 `memory.rs` reference | explicit long-term memory store, staging/commit, budgets, `/memory` commands, injection |
| `internal/history` | M3 design | global single-user derived SQLite/FTS5 history, task-log import, retention/mount protection, deletion reconciliation and auto recall |
| `internal/filelock` | — (new in Go) | cross-process flock for conversation/memory read-modify-write |
| `internal/conversation` | `src/conversation/store.ts` | per-(channel, conversation) recent-turn window; legacy `im.json` quarantine |
| `internal/push` | `src/push/*` | contacts + deliver with channel fallback |
| `internal/channels/*` | `src/channels/*` | Telegram (stdlib), WeChat iLink (openilink-sdk-go) |
| `internal/monitor`, `internal/webui` | `src/monitor/*`, `src/webui/*` | health/metrics, WebUI API + embedded `index.html` |
| `internal/images`, `internal/initcmd`, `internal/version` | `src/channels/wechat/download.ts`, `src/init.ts` | inbound image persistence, config scaffolding, build version |

## Architecture and data flow (v1 reference)

```
channel (telegram.ts / feishu.ts)
   → dispatcher.ts  dispatch(text, {id, source, sessionKey: "im"})
       ├─ dedup (5-minute window, by id)
       ├─ sequential queue (Promise chain, serializes writes)
       └─ runner.ts  runTask(text)
             ├─ resolveModel() (provider/model resolution + cache)
             ├─ loadRecentTurns() (shared IM recent visible turns; scheduler / CLI skip)
             ├─ loadSystemPrompt() (externalized first, fallback to built-in default; injects __DATA_ROOT__ / __PROJECTS__)
             ├─ new Agent({ systemPrompt, model, tools: fileTools })
             ├─ agent.prompt(text)
             ├─ take the body from the last assistant message in state.messages
             └─ split out markdown image refs (`![](…)`), each validated by safePath
   → write task: validateState() (all data JSON valid) → commitIfChanged() commits
   → return `{ text, images }` to the channel (only the WeChat channel sends images; others use text only)

scheduler (scheduler/engine.ts) → dispatch(schedule.message, {id, source:"scheduler", projectHint})
   → if entry has a recipient: deliver({text, images}, recipient) pushes the result back
       → primary channel first, then fallback telegram → feishu → wechat (configured + recorded contacts only)
```

### Module responsibilities

| File | Responsibility |
|------|----------------|
| `src/index.ts` | Entry: positional args → CLI; otherwise start Telegram / Feishu per `.env` |
| `src/init.ts` | Initialize `~/.botler-agent/` (.env + providers.json + system-prompt.md templates); existing files not overwritten |
| `src/config.ts` | Two-level `.env` loading (user-level > source-level) + providers.json loading + `CONFIG` construction + `USER_CONFIG_DIR` |
| `src/dispatcher.ts` | Dedup, sequential queue, validation retry, commit orchestration (**never rejects**) |
| `src/conversation/store.ts` | Shared `im` session sliding-window store (`~/.botler-agent/conversations/im.json`) + prompt formatting; scheduler / CLI / self-heal do not read or write it |
| `src/runner.ts` | Build Agent, run task, extract final reply, decide whether it mutated; greeting short-circuit (`greeting.ts`) + image-aware routing |
| `src/runner/decisions.ts` | Pure routing/reset and turn-recording decisions extracted from `runner.ts` for unit testing |
| `src/providers.ts` | Build a custom provider config into a pi-ai `Provider` (openai-completions) |
| `src/prompts/system-prompt.ts` | Built-in generic default prompt + `loadSystemPrompt()` (externalized first + placeholder injection) |
| `src/tools/paths.ts` | **Security boundary**: `safePath()` allowlist check + `projectOf()` |
| `src/tools/{read,write,edit,run,schedule}.ts` | Five DATA_ROOT `AgentTool`s; read/write/edit/run checked by `safePath` (run limited to in-project python3/node scripts); `schedule` manages `schedules.json` (fixed file, no path param) |
| `src/tools/clear-conversation.ts` | IM-only conversation-control `AgentTool`; clears the active task's conversation session via `task-context`, never touches `DATA_ROOT`, and takes no path param |
| `src/tools/task-context.ts` | Module-level per-task context; injects the message sender for `schedule` and the active conversation session key for `clear_conversation_context` |
| `src/scheduler/{types,store,engine,cron}.ts` | Schedule config schema + validation/atomic store (`schedules.json`), in-process firing loop (watermark + `nextFireEpoch`), saved-listener so a schedule write wakes the loop immediately |
| `src/push/{types,contacts,deliver}.ts` | Push types; per-channel known-address store (`contacts.json`); `deliver()` primary-channel send + `telegram → feishu → wechat` fallback |
| `src/safety/validate.ts` | Post-write check that all data JSON is valid (catches edit breaking syntax), returns a self-contained `fix` instruction |
| `src/safety/git.ts` | Iterate first-level subdirs of `DATA_ROOT`, commit each independent git repo only if changed, then (GIT_PUSH=1) push any repo with pending commits |
| `src/channels/allowlist.ts` | Shared sender allowlist helper used by Telegram / Feishu (WeChat has its own owner + extra-sender gate) |
| `src/channels/{telegram,feishu}.ts` | Channel adapters: grammy long polling / Feishu webhook |
| `src/channels/wechat/*` | WeChat iLink channel: QR login (`login.ts`), long-poll monitor (`monitor.ts`), media send/upload, context_token persistence (`context.ts`), owner renewal reminder loop (`reminder.ts`), inbound image download + persist (`download.ts`) and per-sender image batching (`image-batch.ts`) |

## Key implementation details (read before changing)

### 1. How to extract the final reply (`runner.ts`)

`agent.prompt()` returns `Promise<void>`; the result is not in the return value. The correct way to get it:

```ts
const state = agent.state;
const last = state.messages[state.messages.length - 1];
// Take only the text block of the last assistant message; do not concatenate all text_delta.
// (The thinking before a tool call is also a text_delta; concatenating it would mix into the reply.)
```

Do not change it to concatenate all deltas. When the LLM fails, the last message is `error`/`aborted` and `content` may be empty — return an error message instead of an empty string.

### 2. Path allowlist (`tools/paths.ts`, security boundary)

The allowlist = first-level (non-hidden) subdirs of `DATA_ROOT`, computed dynamically by `computeAllowed()` at module load — **not hardcoded** to specific project names (e.g. notes/vocab). Rules (several historical bugs were fixed here; understand before changing):

- Relative paths are `resolve`d against `DATA_ROOT`; absolute paths are kept as-is (but still throw if out of bounds).
- Use `root + sep` prefix matching to avoid `/agent2`, `/agent-bak` slipping in.
- **Do not** `realpathSync` the target file directly (a new file would cause ENOENT). Instead, `realpath` the "deepest existing ancestor" then concatenate the remaining path back, preventing symlink escapes.
- Adding a data subproject = just create a directory under `DATA_ROOT`; no change to this file needed.

### 3. Validation and self-healing (`safety/validate.ts` + `dispatcher.ts`)

The framework **does not validate business semantics** (field values, aggregation consistency, etc.) — it only checks "all data JSON is valid JSON". This is the last line of defense against `edit` text replacement breaking JSON syntax (the `write` tool itself guarantees validity). Business rules are guaranteed by each subproject's `AGENTS.md` conventions + the project's own scripts.

Each `runTask` is a brand-new Agent with no internal tool/thinking memory (recent visible turns may be injected as prompt text). On validation failure, the `fix` must be a **self-contained** correction instruction ("read file X, fix the JSON syntax, do not create a new file"). The dispatcher retries at most once; if still failing, it returns an error and does not commit.

### 4. Commit strategy (`safety/git.ts`)

`commitIfChanged(msg)` iterates each first-level subdir of `DATA_ROOT` and only does `add + commit` for those that are **independent git repos** (have `.git`) and have non-empty `git status --porcelain`. Commit message format: `agent: <user message truncated to first 60 chars>`. When `GIT_PUSH=1`, every such repo is then checked with `git rev-list --count @{u}..HEAD` (local objects only) and pushed if it has pending commits — **decoupled from this round's commit result**, so an earlier failed push self-heals on the next write task. The first push for a repo uses `push -u origin HEAD` (establishes tracking; a bare `push origin HEAD` would leave `@{u}` unresolvable and push for nothing on every round); afterwards a bare `git push`. A repo whose `@{u}` cannot be resolved is only pushed with `-u` after confirming that no upstream is configured (`branch.<name>.merge` unset, an `origin` remote exists, the branch has a commit); a configured-but-gone tracking ref, a missing `origin`, a detached HEAD and an unborn branch are skipped with one warning per process. Failures (first stderr line) are only warnings, never blockers, and there is no in-round retry. Container deployment (ssh binary in the image, key/known_hosts/identity via mounts and env) is documented in `docs/docker-git-push.md`.

### 5. Config loading (`config.ts`)

Priority: process env vars > `~/.botler-agent/.env` > source `.env` > built-in defaults. In implementation, `parseDotEnv` only fills in when `process.env[key] === undefined`, loading user-level first then source-level, so user-level is never overridden by source-level. `USER_CONFIG_DIR` can only come from the real process env var `BOTLER_CONFIG_DIR` (not from `.env` itself, to avoid a chicken-and-egg situation).

Custom providers are defined in `~/.botler-agent/providers.json` — the externalized, primary source of truth — with each provider carrying its own `api` (wire protocol: `"openai-completions"` default, or `"anthropic-messages"`), `baseUrl` / `apiKey` / `models`. `loadProvidersFile()` parses it (malformed entries are skipped with a warning); if it is missing or unusable, `buildCustomProviders()` falls back to the legacy `CUSTOM_BASE_URL` / `CUSTOM_API_KEY` env vars + the built-in `CUSTOM_MODELS` list. `runner.ts` registers every resolved custom provider, and `PI_PROVIDER` / `PI_MODEL` select which one is used.

### 6. System prompt and two-phase routing (`prompts/system-prompt.ts` + `runner.ts`)

`runTask` is split into two phases to avoid the system prompt growing linearly with the number of subprojects:

1. **Routing** (`buildRoutePrompt`): a lightweight LLM call that only gets "project name + first 300 chars of AGENTS.md summary" to decide which subproject the message belongs to; a single project skips routing; undetermined returns `UNKNOWN`, and the dispatcher asks the user to clarify and does not execute.
2. **Execution** (`loadSystemPrompt(projectName)`): concatenates only the selected subproject's convention doc (`AGENTS.md` > `CLAUDE.md` > `CODEBUDDY.md`, first one found) in full, replacing the `__DATA_ROOT__`/`__PROJECTS__`/`__PROJECT_CONTEXT__`/`__TODAY__` placeholders.

Externalized prompt takes priority (`~/.botler-agent/system-prompt.md`), falling back to the built-in default; re-read on every call, so changes need no restart.

### 7. The run tool (controlled script execution, `tools/run.ts`)

Not an arbitrary shell. Constraints:
- Can only execute **existing** scripts inside allowlisted projects, with a fixed interpreter per extension (`.py`→python3, `.js/.mjs`→node), eliminating arbitrary execution like `python3 -c`.
- `execFileSync` passes args as an array, **not through a shell** (no `;`/`&&`/pipe injection).
- `cwd` is locked to the subproject root of the script, timeout 60s, maxBuffer 1MB.
- Script failure (non-zero exit) does not throw and interrupt; stdout/stderr are returned as text so the LLM can decide whether to fix and retry.

This is the only relaxation of the "no bash for the agent" red line: the agent can only run scripts the user has placed in the data project (e.g. my-project's build.py), not arbitrary commands. Residual risk: in-project scripts are Turing-complete, so in theory the agent could `write` a new script and then `run` it; the data directory contains no secrets and is self-managed by the user, so this risk is currently accepted.

### 8. Scheduler, the schedule tool, and push delivery (`scheduler/*` + `push/*` + `tools/schedule.ts`)

Scheduled tasks live in `~/.botler-agent/schedules.json` (`schedulesFile`): each entry is one of cron / interval / at / once, plus timezone / message / optional project / retry / silentHours / `holidayMode` / recipient. They are created from chat via the `schedule` tool, from the WebUI, or by hand-editing the file — all the same store, and a save immediately wakes the scheduler loop.

- **`holidayMode: "workday"`** (China legal-workday gating): when set on a cron / interval / at entry, it fires **only on China legal workdays** — skips statutory holidays (法定假日) and **includes 调休 makeup workdays** (补班). The cron's date fields are ignored; only its `hour:minute`(s) matter. `holidayMode: "off"` / absent = normal cron behavior. Cannot be combined with `once`. The calendar is fetched (startup + every 24h) from `BOTLER_HOLIDAY_API_URL` into `BOTLER_HOLIDAYS_FILE`; any outage keeps cached data and degrades to plain Mon–Fri.

- The `schedule` tool is a **narrow, deliberate exception** to the DATA_ROOT allowlist: it takes no file-path parameter, always writes the fixed `schedules.json` through `saveSchedules` (full normalization + 10KB message cap + atomic write + backup), and the push recipient is injected by the framework (task-context), never guessed by the model. `safePath` itself is untouched.
- `saveSchedules` fires a saved listener (`setSchedulesSavedListener`) that the engine registers with `reloadSchedules` — keeping the dependency store → engine one-way avoids the engine → dispatcher → runner → tools → schedule → engine cycle.
- The engine fires due entries into `dispatch` (source `scheduler`, id `schedule:<id>:<epoch>` to bypass dedup). If the entry has a `recipient`, the result is pushed via `deliver()`: primary channel first, then fallback `telegram → feishu → wechat`, only over channels that are configured and have a recorded contact address. WeChat pushes strip markdown (same as the reply path) and are the only ones that also send images.
- **`once` trigger (one-shot)**: a schedule entry may carry `once` — an absolute ISO 8601 datetime (`"2026-08-20T22:00:00+08:00"` or with a `Z`/offset) — instead of `cron`/`interval`/`at`. It fires exactly once at that instant and then becomes inert (`nextFireEpoch` returns `Infinity` after the watermark passes). `silentHours` is intentionally **not** applied to `once` — an explicit, exact instant. `cron.ts` resolves `once` before `compileSchedule()` (which has no `once` case and would otherwise reject the entry).
- **Routing**: messages about creating/managing schedules route to the virtual project `__scheduler__` (aliases: `scheduler`, or containing the Chinese keywords 定时 / 提醒 / 日程 — matched only AFTER real-project matches so data messages are never stolen). `loadSystemPrompt("__scheduler__")` returns the base prompt plus a scheduling-duties section instead of a data subproject's conventions. The `schedule` tool is in `fileTools`, so it works in any execution context (a single-project setup routes schedule messages to the data project but the tool still works).
- **WeChat renewal reminders**: the monitor records each allowed sender's `context_token` (+ `contacts.json` address). `wechat/reminder.ts` checks the owner's quiet time against `WECHAT_REMINDER_HOURS` (0 = off, 1-24, default 23) and nudges them via `deliver()` before the 24h window expires; `lastRemindedAt` prevents repeat nudges per quiet stretch. Re-login (`clearAccount`) drops old tokens and contacts.

### 9. WeChat inbound images (vision input)

The WeChat channel can receive images the user sends and feed them to the model as vision input.

- **Download + persist** (`download.ts`): `downloadInboundImage()` fetches the image bytes and sniffs the MIME to pick an extension; `persistInboundImage(img, project)` writes it under `DATA_ROOT/<project>/photos/<date>-<rand>.<ext>` **through `safePath`** (first-level allowlist) plus an image-extension whitelist, so the file can never escape `DATA_ROOT` or be written with a non-image extension. It returns the relative path so the agent can cite/operate on it. The date uses the agent's local `__TODAY__` timezone so filenames match the records.
- **Batching** (`image-batch.ts` + `monitor.ts`): WeChat delivers a selected photo immediately while the user may still be typing the caption ("选图即发，文字后到"). `ImageBatchCoordinator` holds image-bearing messages for a window (`WECHAT_IMAGE_BATCH_SECONDS` × 1000 ms; `0` disables) so a following text from the same sender joins as ONE task (caption + vision), and multiple photos in the window merge. The coordinator is pure/unit-tested; the monitor owns the flush timer and dispatch. Setting `WECHAT_IMAGE_BATCH_SECONDS=0` dispatches each image immediately.
- **Image-aware routing** (`runner.ts` + `greeting.ts`): `buildRoutePrompt` gets a `hasImages` flag; a message carrying images is **never** treated as a bare greeting (so the image is not swallowed). If routing cannot resolve a project AND the message had images, `fallbackUnknownReply(hasImages=true)` returns a Chinese hint telling the user to add a short text description (since the model may not be able to read the image). Providers must declare image-input support (see `providers.ts` fix) or images never reach the model.

### 10. Greeting short-circuit + Chinese routing fallback (`greeting.ts`)

- `isGreeting(msg)` strips whitespace/punctuation/symbols/combining marks (incl. full-width spaces and trailing emoji like 👋/❤️) and matches a small Chinese/English greeting set (你好/您好/喂/哈喽/嗨/hi/hello/hey/在吗…). A bare greeting has no subproject to route to.
- `runner.ts` short-circuits: when there is no `projectHint`, the source is not `scheduler`, there are no inbound images, and `isGreeting` is true, it returns `greetingReply()` **without** calling the routing LLM — a deterministic, zero-cost Chinese welcome that lists available subprojects (`projectCapabilities()`). This keeps greetings free and avoids the confusing English `UNKNOWN` template.
- `fallbackUnknownReply()` is the Chinese fallback when a (non-greeting) message cannot be routed to any subproject; it lists subprojects and, when `hasImages`, adds the image-specific guidance above. Both functions emit user-facing Chinese chat text (the intentional exception to the English-only rule for code/comments/logs).

### 11. Long-term memory (Phase 1, `docs/design/memory-plan.md`)

- **Identity & session isolation (Step 0)**: channels build `identity.Identity{Channel, ConversationID, PrincipalID}` and pass it through `dispatch.Options` → `runner.LogContext` → `tools.TaskContext`. Telegram non-private chats, including messages with missing `chat.type`, are rejected before dispatch. `identity.SessionKey()` returns `telegram:dm:<id>`, `wechat:dm:<id>`; CLI/scheduler have none. Legacy shared `conversations/im.json` is quarantined to `legacy-im.json` on startup and never injected.
- **Explicit memory CRUD**: a single batch `memory` tool (`scope` + optional `project` + `operations` add/patch/remove/list/read with stable `id`/`version`) plus deterministic `/memory ...` commands (`botler memory ...` CLI shares the layer). Writes are gated by deterministic memory-intent classification: `/memory` and pure memory requests short-circuit to the virtual `__memory__` project BEFORE the single-project short-circuit; mixed requests route normally with writes enabled; ordinary tasks get a read-only memory tool. Scheduler tasks only access project tier 2.
- **Storage**: `BOTLER_CONFIG_DIR/memory/` (0700 dirs / 0600 files, opaque SHA-256 filenames, never under `DATA_ROOT`), atomic write + `.bak`, `flock` across processes, fail-closed on corrupt files, per-scope character budgets, tombstones on delete/patch with explicit re-add override.
- **Consistency**: tool writes are staged per `taskID`; `dispatch` commits only when the runner's explicit `ExecutionOK` is true and (if data mutated) validation passed, otherwise discards and appends a correction to the reply. `self-heal` never exposes the memory tool. `CommitIfChangedResults` reports per-project git outcomes; git failures are warnings appended to the reply.
- **Injection & logs**: runner appends `<memory-context>` (and `<project-lessons>`) at Phase 2 (route phase injects a small tier 3 block); echoed blocks are stripped from replies before conversation history. `logs.CollectTaskLog` hard-redacts injected blocks and `memory` tool payloads before JSONL/WebUI; `/memory` command logs keep only subcommand/op count/ids; optional `MEMORY_STRICT_LOG=1` keeps memory-intent logs minimal and suppresses channel-side message bodies.
- **Phase 1 scope note**: M1 rolling summaries, reflection and approval proposals, and M3 SQLite/FTS5 have since been implemented in later phases. WebUI memory pages remain out of scope.
- **M3 history search (opt-in)**: the rebuildable `memory/history.sqlite` is one global single-user index shared by Telegram, WeChat, CLI and scheduler tasks, derived from committed conversation archives and explicitly imported task logs. Schema v2 has no sender/conversation/project scope or scope key; pagination cursors use an HMAC key stored in the database. Task-log import records one canonical import root plus device/inode in its manifest and applies retention, missing-source and mount-health protection to both source logs and derived copies. Chinese two-or-more-character queries use bigram, single Han uses unigram, non-CJK length >=3 uses FTS5 trigram, and short fragments use a 10,000-candidate bounded `LIKE`. Search never accepts database paths, auto recall is off by default and cannot run for scheduler tasks, and deletions use the shared `DeletionIntent` so unconfirmed rows are hidden even while SQLite is offline. Persistent exclusions and strong forget remain a follow-up batch; see `docs/design/single-user-global-history.md`.

## Conventions

- **Language**: Code (comments, UI text, identifiers), repo docs, config files (`.env`, `.env.example`, `package.json`, etc.), and runtime log/console strings are all in English. The agent-facing system prompt (`src/prompts/system-prompt.ts`) is the one deliberate exception and stays in Chinese so the agent keeps operating in Chinese with the user. Any Chinese that appears in code, config, or log/console strings must be translated into English; do not introduce new Chinese there. Identifiers are in English. **Exception for user-facing chat replies**: the framework's fixed conversational replies to the user (e.g. the greeting / routing-failure templates in `src/greeting.ts`) may be written in the user's language (Chinese) to match the agent's Chinese interaction; only code, comments, and log/console strings stay English.
- **TypeScript**: `strict: true`, `verbatimModuleSyntax: false`, `moduleResolution: Bundler`, `allowImportingTsExtensions` (imports use the `.ts` suffix, e.g. `import { CONFIG } from "./config.ts"`).
- **Modules**: `"type": "module"` (ESM), runs directly via `tsx` with no build artifacts (`noEmit`).
- **Error handling**: channel entry points and `dispatch` always catch exceptions and convert them to readable text — never let a single message crash the whole process.
- **Dependency discipline**: keep dependencies minimal. Core deps are only `pi-agent-core`, `pi-ai`, `grammy`, `https-proxy-agent`; do not introduce new deps for trivial things (follow YAGNI).
- **Before committing**: `npm run typecheck` must pass.

## Common change scenarios

- **Add a data subproject**: create a directory under `DATA_ROOT` and put an `AGENTS.md` describing its data file structure and operating rules (the agent reads it first). Allowlist, validation, and commits are all covered automatically — **no framework source change needed**.
- **Add a model/provider**: add or edit a provider block in `~/.botler-agent/providers.json` (`api` / `baseUrl` / `apiKey` / `models`), then pick it via `PI_PROVIDER` / `PI_MODEL` in `.env` and restart — **no framework source change needed**. `providers.ts` already generically supports both openai-completions and anthropic-messages gateways.
- **Add a channel**: add an adapter under `channels/`, reuse `dispatch(text, { id, source })`, and start it from `index.ts` via the `.env` switch.
- **Add a scheduled task**: just tell the agent "remind me every morning at 8am…" in any channel — it uses the `schedule` tool to write `schedules.json` and reports the next fire time. To have the result pushed back, the entry carries a `recipient` (auto-filled from the sender); you can edit `schedules.json` or the WebUI directly. **No framework source change needed.**

## Things not to do (red lines)

- Do not relax the `safePath` allowlist or add arbitrary `bash`/shell command tools to the agent (the `run`, `schedule`, `memory`, read-only `history`, and IM-only `clear_conversation_context` controls are the only framework exceptions: `run` only executes existing python3/node scripts inside allowlisted projects, no shell, args passed directly, 60s timeout; `schedule` only writes the fixed `schedules.json`, no file-path parameter; `memory` only accesses `BOTLER_CONFIG_DIR/memory/` and takes no file-path parameter; `history` only reads the derived global `BOTLER_CONFIG_DIR/memory/history.sqlite` and takes no database/path/SQL parameter; `clear_conversation_context` only clears the active IM session, no file-path parameter).
- Do not hardcode secrets, paths, or model credentials into source code (always go through `.env`).
- Do not break "app / data separation": do not put app source code / `.env` into `DATA_ROOT`.
- Do not change it to concatenate all `text_delta` as the reply.
- Do not hardcode any specific subproject's business schema in the framework (that belongs in the data project's `AGENTS.md`).
