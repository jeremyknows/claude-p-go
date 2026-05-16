# Atlas JSON Flags Validation

This fork is for no-live validation of whether `claude-p-go` can support the subset of `claude -p` semantics that Atlas bridge depends on.

## What Atlas needs from the current print path

Atlas bridge does not merely need a single prompt/answer wrapper. The current `SessionPool.spawnSession()` path depends on:

- child argv construction for model, prompt file, MCP config, permissions, session identity, and verbose output;
- parseable `json` / `stream-json` result envelopes;
- stable finality (`result`) and session id;
- usage fields when available;
- a testable child boundary that can run against a fake provider before any live Claude/provider spend.

## Important distinction

`claude-p-go` avoids `--print` by driving interactive Claude in a PTY. Therefore:

- `--output-format json|stream-json` is a **wrapper output flag** and is validated by tests here.
- `--model`, `--max-turns`, `--allowedTools`, `--dangerously-skip-permissions`, `--session-id`, `--resume`, `--continue`, `--verbose`, and unknown/passthrough flags are forwarded to the child Claude process.
- Atlas-style child flags such as `--append-system-prompt-file`, `--strict-mcp-config`, and `--mcp-config` are currently validated through passthrough forwarding.
- `--input-format stream-json` is **not validated as supported** here. That flag belongs to Claude print-mode stdin protocol; a PTY adapter needs its own turn-injection protocol instead of assuming interactive Claude accepts print-mode stdin.

## Added fork-only validation hooks

- `--claude-path <path>`: testing-only CLI flag to run a fake `claude` binary without touching real Claude/provider auth.
- `FAKE_CLAUDE_ARGV_PATH`: fake Claude writes the argv it received as JSON so tests can verify forwarding.

## No-live tests to run

```bash
go test ./internal/args ./cmd/claude-p ./internal/driver ./internal/emit ./internal/transcript
```

The key Atlas-oriented tests are:

- `TestRealMainAtlasJSONFlagsWithFakeClaude`
  - runs the CLI against fake Claude;
  - requests `--output-format json`;
  - validates the JSON result envelope;
  - validates forwarding of model, max turns, allowed tools, skip permissions, session id, verbose, prompt-file, strict MCP, and MCP config flags.
- `TestRealMainAtlasStreamJSONWithFakeClaude`
  - runs the CLI against fake Claude;
  - requests `--output-format=stream-json`;
  - validates replay lines plus final `result` JSON line.

## Decision ladder

1. Keep this fork no-live until fake tests prove the Atlas contract shape.
2. Add more fake tests for error result, missing transcript, usage fields, resume, and passthrough edge cases.
3. Only after no-live pass: run one explicitly authorized scratch live CLI comparison against real `claude -p` and `claude-p-go` for output-shape parity.
4. Only after scratch live pass: decide whether to build an Atlas `RuntimeAdapter` spike.

## Current known gaps

- No true token streaming: stream-json is replay after turn completion, not live token delta.
- No multi-turn fleet semantics: Atlas still needs `SessionPool`/adapter logic for per-route queueing, interrupt, rotate, health, bus events, and cross-thread isolation.
- No validated support for `--input-format stream-json` in interactive mode.
