# Benchmark: cc-session Cost Savings

Compares the input token cost of two scenarios after the Claude API prompt cache expires:

- **Scenario A**: Stay in the original session. The entire context is re-cached on the first API call.
- **Scenario B**: Open a new session, inject compressed history via cc-session, then continue working.

## Transcript token reduction

The API evaluation counted the transcript text before a selected compaction boundary and the default `cc-session read <id> -max-lines 0` output at that same boundary. Both were counted with the Anthropic token counting API using `claude-opus-5-6` on 2026-12-22; `claude-opus-5-5` and `claude-sonnet-5-6` returned the same count for every file. The totals exclude session setup overhead and any output retrieved later with `expand`.

| Evaluation sample | Original transcript tokens | Reader output tokens | Reduction |
|-------------------|---------------------------:|------------------------:|----------:|
| 13 baseline sessions | 2,802,924 | 834,972 | 70.2% |
| 8 long sessions | 5,284,837 | 1,479,667 | 72.0% |
| 21 sessions combined | 8,087,761 | 2,314,639 | 71.4% |

The combined reduction is calculated from the token totals. Individual sessions ranged from 39.3% to 89.0%. The benchmark command below uses the live context recorded by Claude Code and includes the new session's setup overhead in `NewCtx`.

### Local comparison before and after the output changes

A separate sample covered 43 recent sessions with at least 20,000 original transcript tokens. Each session was measured at its first compaction boundary or at its end if it had never compacted. Both builds read the same frozen inputs and used local `cl100k_base` token counting. The groups below use the share of original transcript tokens in tool inputs and outputs.

| Sample | Sessions | Tokens before | Tokens after | Median transcript reduction before | Median transcript reduction after |
|--------|---------:|--------------:|-------------:|-----------------------------------:|----------------------------------:|
| All sessions | 43 | 3,161,487 | 3,244,747 | 72.4% | 70.4% |
| At least 75% tool I/O | 18 | 414,764 | 460,010 | 84.6% | 83.8% |
| 25% to under 75% tool I/O | 17 | 844,202 | 882,216 | 66.4% | 64.4% |
| Under 25% tool I/O | 8 | 1,902,521 | 1,902,521 | −0.01% | −0.01% |

The output changes added 83,260 tokens across the sample. The eight sessions below 25% had slightly longer output than the original transcript text under either build.

## Quick Start

### 1. Measure your overhead (once)

Open a fresh Claude Code session, type something short (e.g. "hi"), then:

```bash
cc-session stats <session-id>
```

Note the `Last turn context` value. This is your session overhead (system prompt + tool definitions + CLAUDE.md + rules). It varies per user.

### 2. Run the benchmark

The benchmark sends the filtered history to Anthropic's token counting API without an additional redaction step. API counting requires `ANTHROPIC_API_KEY` or `anthropic_api_key_file`. Use `--no-api` to estimate tokens locally.

```bash
cc-session benchmark --overhead <your-number>
```

All other parameters are derived automatically from your real session data.

### Flags

| Flag | Default | Description |
|------|:-------:|-------------|
| `--overhead` | 40000 | Your measured session overhead tokens |
| `--days` | 30 | How far back to scan for sessions |
| `--min-kb` | 100 | Minimum JSONL file size in KB |
| `--n` | 10 | Max successful session results to report |
| `--no-api` | off | Skip the token counting API and estimate tokens from character counts (see [Offline token estimate](#offline-token-estimate---no-api)) |
| `--model` | opus | Pricing and token-counting model: `opus` (`opus-5-6`), `opus-5-5`, `opus-5`, `opus-4-8`, `opus-4-7`, `opus-4-6`, `sonnet` (`sonnet-5-6`), `sonnet-5-5`, `sonnet-5`, `sonnet-4-6`, `haiku` (`haiku-5-5`), `fable` (`fable-5-2`), `fable-5-1`, or `fable-5` |

`cc-session stats <session-id> --overhead <your-number>` prints a Token Savings
section that uses the same definition as the `Saved` column of the compression
table: the saved tokens are the original context minus the new context
(`overhead + C`), not minus `C` alone. Without `--overhead`, `stats` falls back
to the same default as `benchmark`.

### Example output

```
=== Compression ===
Session        Context      NewCtx   Saved
e61060b1       403,129     125,089  69.0%
977b7360       381,032      76,808  79.8%

Median: 74.4%   Mean: 74.4%   Range: 69.0% — 79.8%

=== Cost Savings Per Session (opus) ===
Session        Context      NewCtx      K  1h-write  Break-even   10-turn   100-turn
e61060b1       403,129     125,089    4.5      100%      turn 1       66%        52%
977b7360       381,032      76,808    5.5      100%      turn 1       73%        45%

Median break-even: turn 1 | 10-turn saving: 69% | 100-turn saving: 48%
```

A session that never breaks even (within 200 turns) shows `never` in its row and
counts as infinitely late in the median break-even, so the median lands on
`never` when more than half of the sessions never break even. Whenever at least
one session never breaks even, the summary line adds the count, for example
`Median break-even: turn 1 (1 of 3 sessions never break even)`. The cold-cache and
warm-cache tables follow the same rule.

## Cost Model

### Pricing

From [Anthropic prompt caching docs](https://platform.claude.com/docs/en/build-with-claude/prompt-caching):

| Bucket | API field | Rate (Opus 4.x) | Rate (Opus 5.5, 5.6) |
|--------|-----------|:-----------:|:-----------:|
| Cache read | `cache_read_input_tokens` | $0.50/M (0.1× base) | $0.20/M (0.05× base) |
| Cache write, 5-minute TTL | `cache_creation.ephemeral_5m_input_tokens` | $6.25/M (1.25× base) | $5.00/M (1.25× base) |
| Cache write, 1-hour TTL | `cache_creation.ephemeral_1h_input_tokens` | $10.00/M (2× base) | $8.00/M (2× base) |
| Uncached input | `input_tokens` | $5.00/M (1× base) | $4.00/M (1× base) |
| Output | `output_tokens` | $25/M (excluded — same for both scenarios) | $20/M (excluded) |

### Cache write TTL

A cache write is billed at 1.25× base input with the 5-minute TTL and at 2× base
input with the 1-hour TTL, for every model. Claude Code writes the main
conversation's cache with the 1-hour TTL, and subagents and sessions started
through the SDK with the 5-minute TTL, so the benchmark measures each session
instead of assuming one rate.

For each session, the **1h-write** column is the share of its cache write tokens
that used the 1-hour TTL: `ephemeral_1h_input_tokens` divided by all
`cache_creation_input_tokens`, summed over the session's API calls (a response
logged on several consecutive lines counts once, the same way `stats` counts API
calls). Tokens that `cache_creation_input_tokens` includes but the two TTL
fields do not account for are counted as 5-minute writes, which is how Claude
Code prices them.

Every cache write in both scenarios (growth, tool I/O, new-session setup and
inject pages) is billed at the blend

```
writeRate = (1 - share) × write5m + share × write1h
```

Both scenarios use the same share, because a new session is started by the same
kind of caller as the original. A session whose usage has no TTL breakdown
(an older transcript format, or no cache write at all) is skipped with the
reason `no cache write TTL breakdown in usage`, because its share is unknown
and treating it as either TTL would be a guess. A share of 0 reproduces the
5-minute-only results exactly.

The 1-hour rate makes the new session's one-off setup write dearer, so the
warm-cache break-even comes later and the warm-cache saving is smaller than with
the 5-minute rate. The cold-cache results barely move, because both scenarios
write a similar amount.

### Per-API-call billing

From the [same source](https://platform.claude.com/docs/en/build-with-claude/prompt-caching), "Automatic caching" table:

Each API request's input tokens split into three buckets:
- **cache read**: prefix matching previous cache
- **cache write**: new content written to cache (up to auto-placed breakpoint)
- **uncached**: content after last breakpoint (near zero with auto-caching)

### Multi-turn cache behavior

From the [Automatic caching table](https://platform.claude.com/docs/en/build-with-claude/prompt-caching):

| Request | Cache behavior |
|---------|---------------|
| Request 1 | Everything written to cache |
| Request N | Reads [system..User(N-1)] from cache; writes [Asst(N-1) + User(N)] to cache |

Cross-turn cache write = previous response (R) + new prompt (P).

### Tool call caching

From [tool-use-with-prompt-caching](https://platform.claude.com/docs/en/agents-and-tools/tool-use/tool-use-with-prompt-caching):

- Client-side tools (bash/read/edit) are separate API calls with independent cache accounting
- Server-side tools get automatic breakpoints (not applicable to Claude Code's client tools)

Each user turn with K tool calls = K separate API requests, each paying cache read on the full prefix.
When `K` is fractional, benchmark interpolation uses all full extra calls plus
a proportional fractional next call. It does not round `K` to an integer.

### Formulas

**Scenario A** (cache expired, stay in session):

```
Turn 1:
  Call 1: (X + P) × CacheWrite              ← cache miss, write everything
  Calls 2..K: prefix × CachedRead + s × CacheWrite  ← tool loop

Turn N (N≥2):
  prefixFromPrev = (X + P) + (N-1)×toolIOPerTurn + (N-2)×growth
  Call 1: prefixFromPrev × CachedRead + growth × CacheWrite
  Calls 2..K: (prefixFromPrev + growth + s×(c-2)) × CachedRead + s × CacheWrite
```

In every formula below, `CacheWrite` is the session's blended write rate from
[Cache write TTL](#cache-write-ttl).

**Scenario B** (new session + cc-session):

```
Setup:
  If injectPages <= 1:
    (overhead + C) × CacheWrite

  If injectPages > 1:
    overhead × CacheWrite
    For each inject page i:
      (overhead + tokensFromPriorInjectedPages) × CachedRead
      + pageTokens × CacheWrite

  where pageTokens ≈ C / injectPages

Turn 1:
  Call 1: base × CachedRead + P × CacheWrite
  Calls 2..K: (base + P + s×(c-2)) × CachedRead + s × CacheWrite

Turn N (N≥2): same as A but with smaller base
```

### Parameters

| Parameter | Source | Description |
|-----------|--------|-------------|
| X | `stats.LastContextTokens` | Original session context size |
| C | Anthropic token counting API on `filteredText`, using the selected `--model` family | cc-session compressed history size |
| overhead | `--overhead` flag (user-measured) | System + tools + CLAUDE.md |
| NewCtx | `overhead + C` | New session total context after injecting cc-session output |
| injectPages | `inject.SplitPages(inject.RenderFullOutput(...))` | Number of `cc-session inject` pages needed to load the compressed history |
| K | `APICallCount / UserTurnCount` | API calls per user turn |
| toolIOPerCall (s) | Estimated tokens of `Σ(PerTool.InputChars + ResultChars)`, divided by `Σ(CallCount)` (see [Offline token estimate](#offline-token-estimate---no-api)) | Avg tool I/O per API call |
| avgResponse | `TotalOutputTokens / APICallCount` | Avg output tokens per API call |
| prompt (P) | `(LastContext - overhead) / turns - avgResp - toolIO×(K-1)` | Avg user prompt per turn |
| growth | `avgResponse + prompt` | Cross-turn cache write (R + P) |
| share | `ephemeral_1h_input_tokens / cache_creation_input_tokens` over the session's API calls | Share of cache writes billed at the 1-hour rate (`1h-write` column) |

The compression table compares total context to total context: `X` vs `NewCtx`.
Cost simulation still keeps `C`, `overhead`, and `injectPages` separate because
`NewCtx` is the final context size after injection, not necessarily the cost of
a single request. `cc-session inject` is paginated at ≤20K bytes per page, and
each page is modeled as its own API request: the request reads the prefix loaded
so far and writes the next page. For a one-page injection, the setup model keeps
the historical one-shot `NewCtx × CacheWrite` behavior.

`X` comes from transcript API usage and `C` comes from the Anthropic token
counting API. The `--model` flag controls both pricing and the tokenizer used by
the token counting API. Each alias maps to the model ID of the same version:
`opus` is `opus-5-6` (`claude-opus-5-6`), `sonnet` is `sonnet-5-6`
(`claude-sonnet-5-6`), `haiku` is `haiku-5-5` (`claude-haiku-5-5`), and `fable`
is `fable-5-2` (`claude-fable-5-2`); every
other alias is `claude-` followed by the alias (for example `opus-4-8` maps to
`claude-opus-4-8`).
Opus 5 and Opus 4.6, 4.7, and 4.8 use the same Opus pricing rates; Opus 5.5 and
5.6 have their own, lower rates (see the pricing table above).
Sonnet 5.5 and 5.6 cost $2.00/M input, $0.10/M cache read, $2.50/M 5-minute cache write, $4.00/M 1-hour cache write, $10/M output.

Fallback constants are used only for behavior that cannot be read directly from
transcript usage, such as sparse tool I/O data.

Haiku 5.5 is priced by prompt length, per API request. A request's prompt counts
all of its input tokens, including cache reads and cache writes. A request whose
prompt is over 100,000 tokens pays the higher rates for all of its tokens; a
prompt of exactly 100,000 tokens still pays the standard rates. Each request is
priced on its own, so earlier requests of a growing session keep the standard
rates after a later one crosses the threshold. The cost simulation applies this
to every modeled request: each call of a turn, and each setup request of
`cc-session inject` pagination.

| Prompt size | Uncached input | Cache read | 5-minute cache write | 1-hour cache write |
|-------------|:--------------:|:----------:|:--------------------:|:------------------:|
| up to 100,000 tokens | $0.10/M | $0.01/M | $0.125/M | $0.20/M |
| over 100,000 tokens | $0.50/M | $0.05/M | $0.625/M | $1.00/M |

Source: [Anthropic pricing, long context pricing](https://platform.claude.com/docs/en/about-claude/pricing#long-context-pricing).

Cache read as a percentage of base input differs by model: Fable 5.2 and 5.1 use
2.5%, Opus 5.5, Opus 5.6, Sonnet 5.5 and Sonnet 5.6 use 5%, and every other model, including Haiku 5.5
at both of its price levels, uses 10%. Cost-savings
numbers are only directly comparable across rows using the same ratio.

### Offline token estimate (`--no-api`)

`--no-api` replaces the token counting API with an estimate, for `C` (the
compressed history) and for the tool I/O in `toolIOPerCall`. A single
characters-per-token constant cannot fit Chinese-heavy sessions, so CJK
characters (Han, kana, hangul, CJK punctuation and fullwidth forms) and all
other characters are estimated separately:

```
tokens ≈ 1.4 × (CJK characters) + (other characters) / 2.2
```

The rates were fitted against the token counting API (the 5.5 tokenizer) on the
filtered text of 40 recent sessions whose CJK share ranged from 1% to 44%. The
estimate was within 8.7% of the API count for every session (2.6% on average);
the earlier `characters / 2` was off by 15.7% on average and by up to 40%
low on the Chinese-heavy sessions. When the same fit is made on half of the
sessions and checked on the other half, the held-out error stays within 9.7%.
The rates describe Claude Code transcript text (code, paths, JSON, timestamps);
plain English prose runs near 3.2 characters per token, so a session of mostly
prose is overestimated by tens of percent. Use the API (no `--no-api`) when the
exact number matters.

### Simplifications

- **Uncached input (`input_tokens`) omitted**: with auto-caching the breakpoint sits on the last cacheable block, making the uncached tail near zero. This is an inference from the docs (not an explicit statement). Impact on results: < 2% based on sensitivity analysis.
- **Output tokens excluded**: identical in both scenarios.
- **Compacted sessions skipped**: sessions with `compact_boundary` events are excluded because the comparison is invalid when the original context was already summarized.
- **One write rate per session**: the measured share is applied to every write, including the new session's setup, although the real mix of a future session may differ.

## How It Works Internally

```
┌─────────────────────┐
│  parser.ListAll     │  Scan ~/.claude/projects/*/  and session-meta/
│  Sessions()         │  for JSONL files + metadata
└────────┬────────────┘
         │ filter by --days and --min-kb, sort by size
         ▼
┌─────────────────────┐
│  reader.ReadAll     │  Read JSONL → parse each line into session.Event
│  (path)             │  via claudecodec (handles message types, tool
└────────┬────────────┘  calls, compact boundaries, API usage fields)
         │
         ▼
┌─────────────────────┐
│  analyzer.Compute   │  Walk events, accumulate:
│  Stats(events)      │  - RawText / FilteredText (compression)
└────────┬────────────┘  - LastContextTokens, TotalOutputTokens (from API usage)
         │               - APICallCount, UserTurnCount
         │               - PerTool (InputChars, ResultChars, CallCount)
         │               - CompactCount (for skip detection)
         ▼
┌─────────────────────┐
│  tokens.NewCounter  │  Resolve API key once with the selected token-counting
│  (model)            │  model, then reuse the counter for successful sessions.
└────────┬────────────┘
         │ count FilteredText; skip compacted sessions and sessions without
         │ API usage data until --n successful results have been collected
         ▼
┌─────────────────────┐
│  counter.Count      │  Anthropic token counting API for filteredTokens.
│  (filteredText)     │  LastContextTokens comes from transcript API usage.
└────────┬────────────┘
         │
         ▼
┌─────────────────────┐
│  inject.RenderFull  │  Render the exact text used by `cc-session inject`,
│  + SplitPages       │  then count pages with the same ≤20K byte pagination.
└────────┬────────────┘
         │
         ▼
┌─────────────────────┐
│  Derive per-session │  K, toolIOPerCall, avgResponse, prompt, growth,
│  cost params        │  — all from the stats above
│                     │  plus injectPages from the rendered inject output
└────────┬────────────┘
         │
         ▼
┌─────────────────────┐
│  cumulativeCostA()  │  Simulate N turns × K API calls, sum:
│  costBWithPages()   │  cache_read + cache_write per call
└────────┬────────────┘
         │
         ▼
┌─────────────────────┐
│  Output             │  Compression table + Cost Savings table
└─────────────────────┘
```

### Key data sources

- **Session JSONL** (`~/.claude/projects/<project>/<session-id>.jsonl`): raw transcript of all events (user messages, assistant responses, tool calls, tool results, API usage)
- **Session metadata** (`~/.claude/usage-data/session-meta/<session-id>.json`): lightweight index with project path, timestamps, message counts
- **API usage fields** (embedded in assistant message events in the JSONL): `input_tokens`, `cache_read_input_tokens`, `cache_creation_input_tokens`, `output_tokens` — these give us the real `LastContextTokens` and `TotalOutputTokens`. `cache_creation.ephemeral_5m_input_tokens` and `cache_creation.ephemeral_1h_input_tokens` split the cache writes by TTL and give the `1h-write` share
