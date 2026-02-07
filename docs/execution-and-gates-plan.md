# Loop TUI Orchestrator - Execution & Gates Plan

Date: 2026-02-07
Scope: All parts beyond planner (execution, gates, runtime patches, persistence, UI panels).

## 1. Execution Engine Plan
### 1.1 Task Iteration
- Input: `.loop/artifacts/plan.json`.
- Iterate tasks in order: T1..Tn.
- For each task, run inner loop up to `max_iters`.

### 1.2 Inner Loop
1. Build task context (task fields + optional hints + last report + git diff).
2. Run executor CLI (one-shot).
3. Run gates (parallel where allowed).
4. If PASS: mark task done.
5. If FAIL: generate feedback report and retry.

### 1.3 Reports
- Save `.loop/run/<id>/report.md` per iteration.
- Include gate failures and actionable hints.

## 2. Gates System Plan
### 2.1 Registry
- Parse `gates.registry` from config.
- Gate types:
  - shell
  - llm_gate

### 2.2 Parallelism
- Only read-only gates are parallelizable.
- Respect `parallel_checks_max`.

### 2.3 LLM Gate Contract
- Input: DIFF + optional file contents.
- Output: JSON `{ result: PASS|FAIL, must_fix: [], notes: "..." }`.
- pass/fail determined by regex in config.

### 2.4 Timeouts
- Each gate has timeout; default from config.

## 3. Runtime Intervention Plan
### 3.1 Patch Model
- Base config + runtime patches.
- Patches persisted to `.loop/run/<id>/patches.jsonl`.

### 3.2 Editable Fields
- Step command
- Prompt file path
- Timeout

### 3.3 Commit Patch
- Optional: apply patch into `.loop/config.yml`.

## 4. Persistence & Resume Plan
### 4.1 Events
- Persist all engine events to `.loop/run/<id>/events.jsonl`.
- On startup, detect incomplete runs and offer resume.

### 4.2 Logs
- Per-step logs: `.loop/run/<id>/logs/<step>.log`.
- UI tails logs in a panel.

## 5. UI Plan (Execution Screen)
- Pipeline view: stages/tasks/gates with status.
- Tabs: Task / Executor / Checks / Logs.
- Hotkeys:
  - `P` pause/resume
  - `E` edit step
  - `R` rerun step
  - `S` skip step
  - `A` answer
  - `C` commit patch
  - `Q` quit

## 6. Testing Strategy
- Unit tests for plan schema validation.
- Unit tests for gate parsing and execution scheduling.
- Integration: fake runner for executor + gates.

