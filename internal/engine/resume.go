package engine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type ResumeResult struct {
	Resumed bool
	RunID   string

	Goal string

	Question   *PlannerQuestion
	NeedsNext  bool
	HasPlan    bool
	Plan       *Plan
	PlanMD     string
	ParseError error
}

func (e *Engine) TryResumeLatestPlanningRun() (ResumeResult, error) {
	runRoot := filepath.Join(e.RepoRoot, ".loop", "run")
	ents, err := os.ReadDir(runRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ResumeResult{Resumed: false}, nil
		}
		return ResumeResult{}, err
	}

	var runIDs []string
	for _, ent := range ents {
		if !ent.IsDir() {
			continue
		}
		runIDs = append(runIDs, ent.Name())
	}
	if len(runIDs) == 0 {
		return ResumeResult{Resumed: false}, nil
	}
	sort.Slice(runIDs, func(i, j int) bool { return runIDs[i] > runIDs[j] })

	// Resume the newest run (planning-only MVP).
	return e.ResumePlanningRun(runIDs[0])
}

func (e *Engine) ResumePlanningRun(runID string) (ResumeResult, error) {
	if e.events != nil {
		_ = e.events.Close()
		e.events = nil
	}

	runDir := filepath.Join(e.RepoRoot, ".loop", "run", runID)
	eventsPath := filepath.Join(runDir, "events.jsonl")
	events, err := openEventLog(eventsPath)
	if err != nil {
		return ResumeResult{}, err
	}

	e.RunID = runID
	e.RunDir = runDir
	e.RunLogsDir = filepath.Join(runDir, "logs")
	e.RunArtDir = filepath.Join(runDir, "artifacts")
	e.LatestArtDir = filepath.Join(e.RepoRoot, ".loop", "artifacts")
	e.events = events

	res := ResumeResult{Resumed: true, RunID: runID}

	goal, transcript, lastMsgType, lastQuestion, parseErr := loadTranscript(eventsPath)
	res.Goal = goal
	res.Question = lastQuestion
	res.ParseError = parseErr

	e.planner = &plannerSession{
		goal:       goal,
		transcript: transcript,
	}

	// If artifacts already exist, show plan view.
	runPlanJSON := filepath.Join(e.RunArtDir, "plan.json")
	runPlanMD := filepath.Join(e.RunArtDir, "plan.md")
	if b, err := os.ReadFile(runPlanJSON); err == nil {
		plan, perr := parsePlan(b)
		if perr != nil {
			res.ParseError = perr
		} else {
			res.HasPlan = true
			res.Plan = plan
			e.planner.plan = plan
		}
		if md, err := os.ReadFile(runPlanMD); err == nil {
			res.PlanMD = string(md)
			e.planner.planMD = res.PlanMD
		}
		return res, nil
	}

	switch lastMsgType {
	case "ANSWER":
		res.NeedsNext = true
	case "QUESTION":
		e.planner.lastQuestion = lastQuestion
		res.Question = lastQuestion
	}

	return res, nil
}

type storedEvent struct {
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}

func loadTranscript(eventsPath string) (goal string, transcript []string, lastType string, lastQuestion *PlannerQuestion, parseErr error) {
	b, err := os.ReadFile(eventsPath)
	if err != nil {
		return "", nil, "", nil, err
	}

	sc := bufio.NewScanner(bytes.NewReader(b))
	// allow slightly larger lines if planner outputs big JSON
	buf := make([]byte, 0, 64*1024)
	sc.Buffer(buf, 2*1024*1024)

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}

		var ev storedEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			parseErr = err
			continue
		}

		switch ev.Kind {
		case "run_start":
			var d struct {
				Goal string `json:"goal"`
			}
			if err := json.Unmarshal(ev.Data, &d); err == nil && d.Goal != "" {
				goal = d.Goal
			}
		case "planner_output":
			// Data is the raw planner JSON message object.
			raw := strings.TrimSpace(string(ev.Data))
			if raw != "" {
				transcript = append(transcript, raw)

				var m PlannerMessage
				if err := json.Unmarshal(ev.Data, &m); err == nil {
					lastType = strings.ToUpper(strings.TrimSpace(m.Type))
					if lastType == "QUESTION" {
						lastQuestion = &PlannerQuestion{
							Question:         m.Question,
							SuggestedAnswers: m.SuggestedAnswers,
							AllowFreeText:    m.AllowFreeText,
						}
					}
				}
			}
		case "planner_answer":
			var d struct {
				Answer string `json:"answer"`
			}
			if err := json.Unmarshal(ev.Data, &d); err == nil {
				msg := struct {
					Type   string `json:"type"`
					Answer string `json:"answer"`
				}{Type: "ANSWER", Answer: d.Answer}
				mb, _ := json.Marshal(msg)
				transcript = append(transcript, string(mb))
				lastType = "ANSWER"
				lastQuestion = nil
			}
		}
	}
	if err := sc.Err(); err != nil {
		parseErr = fmt.Errorf("scan events: %w", err)
	}
	return goal, transcript, lastType, lastQuestion, parseErr
}
