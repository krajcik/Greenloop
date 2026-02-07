package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v5"

	"greenloop/internal/runners"
)

type plannerSession struct {
	goal string

	// transcript keeps JSON lines for the planner to see context of the conversation.
	// It contains both planner outputs and user ANSWER messages.
	transcript []string

	lastQuestion *PlannerQuestion
	plan         *Plan
	planMD       string

	schemaOnce bool
	schema     *jsonschema.Schema
}

type PlannerMessage struct {
	Type string `json:"type"`

	// QUESTION
	Question         string   `json:"question,omitempty"`
	SuggestedAnswers []string `json:"suggested_answers,omitempty"`
	AllowFreeText    bool     `json:"allow_free_text,omitempty"`

	// PLAN
	Plan   json.RawMessage `json:"plan,omitempty"`
	PlanMD string          `json:"plan_md,omitempty"`
}

type PlannerQuestion struct {
	Question         string
	SuggestedAnswers []string
	AllowFreeText    bool
}

type Plan struct {
	PlanVersion      int        `json:"plan_version"`
	Goal             string     `json:"goal"`
	Constraints      []string   `json:"constraints,omitempty"`
	DefinitionOfDone []string   `json:"definition_of_done"`
	Tasks            []PlanTask `json:"tasks"`
}

type PlanTask struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Instructions []string `json:"instructions"`
	FilesHint    []string `json:"files_hint,omitempty"`
	Gates        []string `json:"gates"`
}

func (e *Engine) PlanningGoal() string {
	if e.planner == nil {
		return ""
	}
	return e.planner.goal
}

func (e *Engine) PlanningQuestion() *PlannerQuestion {
	if e.planner == nil {
		return nil
	}
	return e.planner.lastQuestion
}

func (e *Engine) PlanningPlan() (*Plan, string) {
	if e.planner == nil {
		return nil, ""
	}
	return e.planner.plan, e.planner.planMD
}

func (e *Engine) PlanningAppendAnswer(answer string) error {
	if e.planner == nil {
		return errors.New("planning run not started")
	}

	msg := map[string]any{
		"type":   "ANSWER",
		"answer": answer,
	}
	b, _ := json.Marshal(msg)
	e.planner.transcript = append(e.planner.transcript, string(b))
	_ = e.events.Append(Event{
		TS:   time.Now().Format(time.RFC3339Nano),
		Kind: "planner_answer",
		Data: map[string]any{"answer": answer},
	})
	return nil
}

func (e *Engine) PlanningNext(ctx context.Context) (PlannerMessage, string, error) {
	if e.planner == nil {
		return PlannerMessage{}, "", errors.New("planning run not started")
	}

	promptPath := filepath.Join(e.RepoRoot, e.Config.Planning.PromptFile)
	basePrompt, err := os.ReadFile(promptPath)
	if err != nil {
		return PlannerMessage{}, "", err
	}

	var b strings.Builder
	b.Write(basePrompt)
	b.WriteString("\n\n")
	b.WriteString("CONTEXT:\n")
	b.WriteString("user_goal: ")
	b.WriteString(e.planner.goal)
	b.WriteString("\n")
	b.WriteString("conversation_jsonl:\n")
	for _, line := range e.planner.transcript {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteString("\nReturn the next JSON message now.\n")
	prompt := b.String()

	agentCfg := e.Config.Agents[e.Config.Planning.PlannerAgent]

	var stdout, stderr []byte
	switch agentCfg.Cmd {
	case "internal:fake-planner":
		stdout, stderr, err = runners.FakePlanner(prompt)
	default:
		stdout, stderr, err = runners.RunOneShot(ctx, agentCfg.Cmd, prompt)
	}
	if err != nil {
		_ = e.events.Append(Event{
			TS:   time.Now().Format(time.RFC3339Nano),
			Kind: "planner_error",
			Data: map[string]any{"error": err.Error()},
		})
		return PlannerMessage{}, string(append(stdout, stderr...)), err
	}

	out := string(stdout)
	if strings.TrimSpace(out) == "" {
		out = string(stderr)
	}

	rawObj, err := extractJSONObject(out)
	if err != nil {
		_ = e.events.Append(Event{
			TS:   time.Now().Format(time.RFC3339Nano),
			Kind: "planner_parse_error",
			Data: map[string]any{"error": err.Error(), "raw": out},
		})
		return PlannerMessage{}, out, err
	}

	rawLine := strings.TrimSpace(string(rawObj))
	e.planner.transcript = append(e.planner.transcript, rawLine)
	_ = e.events.Append(Event{
		TS:   time.Now().Format(time.RFC3339Nano),
		Kind: "planner_output",
		Data: json.RawMessage(rawObj),
	})

	var msg PlannerMessage
	if err := json.Unmarshal(rawObj, &msg); err != nil {
		return PlannerMessage{}, rawLine, err
	}
	msg.Type = strings.ToUpper(strings.TrimSpace(msg.Type))

	switch msg.Type {
	case "QUESTION":
		if strings.TrimSpace(msg.Question) == "" {
			return PlannerMessage{}, rawLine, errors.New("planner QUESTION missing question field")
		}
		if !msg.AllowFreeText && len(msg.SuggestedAnswers) == 0 {
			return PlannerMessage{}, rawLine, errors.New("planner QUESTION must include suggested_answers when allow_free_text=false")
		}

		e.planner.lastQuestion = &PlannerQuestion{
			Question:         msg.Question,
			SuggestedAnswers: msg.SuggestedAnswers,
			AllowFreeText:    msg.AllowFreeText,
		}
		return msg, rawLine, nil
	case "PLAN":
		if len(msg.Plan) == 0 {
			return PlannerMessage{}, rawLine, errors.New("planner PLAN missing plan field")
		}
		if err := e.validatePlan(msg.Plan); err != nil {
			return PlannerMessage{}, rawLine, err
		}
		plan, err := parsePlan(msg.Plan)
		if err != nil {
			return PlannerMessage{}, rawLine, err
		}
		if err := e.applyPlanConstraints(plan); err != nil {
			return PlannerMessage{}, rawLine, err
		}

		planMD := msg.PlanMD
		if strings.TrimSpace(planMD) == "" {
			planMD = renderPlanMarkdown(plan)
		}

		if err := e.savePlanArtifacts(msg.Plan, planMD); err != nil {
			return PlannerMessage{}, rawLine, err
		}

		e.planner.plan = plan
		e.planner.planMD = planMD
		e.planner.lastQuestion = nil

		return msg, rawLine, nil
	default:
		return PlannerMessage{}, rawLine, fmt.Errorf("unknown planner message type: %q", msg.Type)
	}
}

func extractJSONObject(s string) ([]byte, error) {
	for i := 0; i < len(s); i++ {
		if s[i] != '{' {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(s[i:]))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			continue
		}
		if _, ok := v.(map[string]any); !ok {
			continue
		}
		n := int(dec.InputOffset())
		if n <= 0 {
			continue
		}
		return []byte(s[i : i+n]), nil
	}
	return nil, errors.New("no JSON object found in output")
}

func (e *Engine) validatePlan(planRaw []byte) error {
	if e.planner.schemaOnce && e.planner.schema == nil {
		return errors.New("plan schema compile previously failed")
	}
	if !e.planner.schemaOnce {
		e.planner.schemaOnce = true

		schemaPath := filepath.Join(e.RepoRoot, e.Config.Planning.PlanOutput.Schema)
		compiler := jsonschema.NewCompiler()
		schema, err := compiler.Compile(schemaPath)
		if err != nil {
			return err
		}
		e.planner.schema = schema
	}

	var doc any
	dec := json.NewDecoder(bytes.NewReader(planRaw))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return err
	}
	return e.planner.schema.Validate(doc)
}

func parsePlan(planRaw []byte) (*Plan, error) {
	var plan Plan
	if err := json.Unmarshal(planRaw, &plan); err != nil {
		return nil, err
	}
	return &plan, nil
}

func (e *Engine) applyPlanConstraints(plan *Plan) error {
	if max := e.Config.Planning.Constraints.MaxTasks; max > 0 && len(plan.Tasks) > max {
		return fmt.Errorf("plan has too many tasks: %d > %d", len(plan.Tasks), max)
	}

	seen := make(map[string]struct{}, len(plan.Tasks))
	for _, t := range plan.Tasks {
		if _, ok := seen[t.ID]; ok {
			return fmt.Errorf("duplicate task id: %s", t.ID)
		}
		seen[t.ID] = struct{}{}
		if e.Config.Planning.Constraints.RequireGates && len(t.Gates) == 0 {
			return fmt.Errorf("task %s has no gates", t.ID)
		}
	}
	return nil
}

func renderPlanMarkdown(plan *Plan) string {
	var b strings.Builder
	b.WriteString("# Plan\n\n")
	b.WriteString("## Goal\n")
	b.WriteString(plan.Goal)
	b.WriteString("\n\n")

	if len(plan.Constraints) > 0 {
		b.WriteString("## Constraints\n")
		for _, c := range plan.Constraints {
			b.WriteString("- ")
			b.WriteString(c)
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}

	b.WriteString("## Definition of Done\n")
	for _, d := range plan.DefinitionOfDone {
		b.WriteString("- ")
		b.WriteString(d)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')

	b.WriteString("## Tasks\n")
	for _, t := range plan.Tasks {
		b.WriteString("### ")
		b.WriteString(t.ID)
		b.WriteString(": ")
		b.WriteString(t.Title)
		b.WriteByte('\n')
		for _, ins := range t.Instructions {
			b.WriteString("- ")
			b.WriteString(ins)
			b.WriteByte('\n')
		}
		if len(t.FilesHint) > 0 {
			b.WriteString("- files_hint: ")
			b.WriteString(strings.Join(t.FilesHint, ", "))
			b.WriteByte('\n')
		}
		b.WriteString("- gates: ")
		b.WriteString(strings.Join(t.Gates, ", "))
		b.WriteString("\n\n")
	}
	return b.String()
}

func (e *Engine) savePlanArtifacts(planRaw []byte, planMD string) error {
	latestJSON := filepath.Join(e.RepoRoot, e.Config.Planning.PlanOutput.JSON)
	latestMD := filepath.Join(e.RepoRoot, e.Config.Planning.PlanOutput.MD)

	runJSON := filepath.Join(e.RunArtDir, "plan.json")
	runMD := filepath.Join(e.RunArtDir, "plan.md")

	if err := os.MkdirAll(filepath.Dir(latestJSON), 0o755); err != nil {
		return err
	}

	pretty, err := prettyJSON(planRaw)
	if err != nil {
		return err
	}

	if err := os.WriteFile(runJSON, pretty, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(runMD, []byte(planMD), 0o644); err != nil {
		return err
	}

	if err := os.WriteFile(latestJSON, pretty, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(latestMD, []byte(planMD), 0o644); err != nil {
		return err
	}

	_ = e.events.Append(Event{
		TS:   time.Now().Format(time.RFC3339Nano),
		Kind: "plan_saved",
		Data: map[string]any{"run_plan_json": runJSON, "run_plan_md": runMD, "latest_plan_json": latestJSON, "latest_plan_md": latestMD},
	})
	return nil
}

func prettyJSON(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	if err := json.Indent(&buf, b, "", "  "); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}
