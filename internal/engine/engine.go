package engine

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"greenloop/internal/config"
)

type Engine struct {
	RepoRoot   string
	ConfigPath string
	Config     *config.Config

	RunID string

	RunDir       string
	RunLogsDir   string
	RunArtDir    string
	LatestArtDir string

	events *eventLog

	planner *plannerSession
}

func New(repoRoot, configPath string, cfg *config.Config) (*Engine, error) {
	e := &Engine{
		RepoRoot:     repoRoot,
		ConfigPath:   configPath,
		Config:       cfg,
		LatestArtDir: filepath.Join(repoRoot, ".loop", "artifacts"),
	}
	return e, nil
}

func (e *Engine) StartPlanningRun(goal string) error {
	if e.events != nil {
		_ = e.events.Close()
		e.events = nil
	}

	runID, err := newRunID()
	if err != nil {
		return err
	}

	runDir := filepath.Join(e.RepoRoot, ".loop", "run", runID)
	runLogsDir := filepath.Join(runDir, "logs")
	runArtDir := filepath.Join(runDir, "artifacts")
	if err := os.MkdirAll(runLogsDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(runArtDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(e.LatestArtDir, 0o755); err != nil {
		return err
	}

	events, err := openEventLog(filepath.Join(runDir, "events.jsonl"))
	if err != nil {
		return err
	}

	e.RunID = runID
	e.RunDir = runDir
	e.RunLogsDir = runLogsDir
	e.RunArtDir = runArtDir
	e.events = events
	e.planner = &plannerSession{
		goal:       goal,
		transcript: nil,
	}

	_ = e.events.Append(Event{
		TS:   time.Now().Format(time.RFC3339Nano),
		Kind: "run_start",
		Data: map[string]any{
			"goal": goal,
		},
	})
	return nil
}

func (e *Engine) Close() error {
	if e.events != nil {
		return e.events.Close()
	}
	return nil
}

func newRunID() (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	rnd := hex.EncodeToString(b[:])
	return fmt.Sprintf("%s-%s", time.Now().Format("20060102T150405"), rnd), nil
}
