# Loop TUI Orchestrator - Project Plan

Date: 2026-02-07
Scope: Single TUI process, planning layer + execution + gates + persistence.

## 0. Goals
- One TUI process for all interaction (no external CLI control).
- Planning layer produces a structured plan artifact.
- Execution consumes plan tasks with a task-level loop and gates.
- Live intervention via TUI with runtime patches.
- Full persistence and resumable sessions.

## 1. Deliverables
- Go TUI binary: `loop`
- Config format (`.loop/config.yml`)
- Plan schema (`.loop/plan.schema.json`)
- Prompt templates (`.loop/prompts/*.md`)
- Run persistence (`.loop/run/<id>/...`)

## 2. Architecture (High Level)
- Engine: state machine, scheduler, runners, event bus.
- UI: Bubble Tea model, panels for pipeline/logs/prompt editor.
- Runners: shell, llm one-shot, llm interactive.
- Config: yaml + plan schema validation.

## 3. Milestones

### M1: Planning-Only MVP (current target)
- TUI with planner panel and JSON protocol.
- LLM interactive runner.
- Plan validation and persistence.
- Resume planning sessions.

### M2: Execution Core
- Task iterator over plan.json.
- Executor runner (CLI agent).
- Inner loop with max iterations per task.

### M3: Gates & Parallelism
- Gate registry from config.
- Parallel gate execution with max concurrency.
- Timeout handling and gate logs.

### M4: Runtime Intervention
- Edit step cmd/prompt/timeout in TUI.
- Runtime patches (in-memory + persist to patches.jsonl).
- Optional commit patch to config.

### M5: Full Persistence and Resume
- events.jsonl for recovery.
- logs per step.
- resume UI for incomplete runs.

## 4. Package Layout (Target)
- /cmd/loop/main.go
- /internal/config/*
- /internal/engine/*
- /internal/runners/*
- /internal/ui/*

## 5. Risks / Watchouts
- LLM CLI protocols must be strict JSON or parsing will break.
- UI responsiveness with concurrent runners.
- Plan schema evolution.

