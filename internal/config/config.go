package config

import (
	"errors"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Version int `yaml:"version"`

	Project ProjectConfig `yaml:"project"`
	UI      UIConfig      `yaml:"ui"`
	Limits  LimitsConfig  `yaml:"limits"`

	Agents map[string]AgentConfig `yaml:"agents"`

	Planning PlanningConfig `yaml:"planning"`
}

type ProjectConfig struct {
	Name     string `yaml:"name"`
	RepoRoot string `yaml:"repo_root"`
}

type UIConfig struct {
	SuggestAnswers       int  `yaml:"suggest_answers"`
	LogTailLines         int  `yaml:"log_tail_lines"`
	AllowRuntimePatching bool `yaml:"allow_runtime_patching"`
}

type LimitsConfig struct {
	MaxContextBytes         int `yaml:"max_context_bytes"`
	StepTimeoutSecDefault   int `yaml:"step_timeout_sec_default"`
	LLMTimeoutSecDefault    int `yaml:"llm_timeout_sec_default"`
	ParallelChecksMax       int `yaml:"parallel_checks_max"`
	PlannerMaxOutputBytes   int `yaml:"planner_max_output_bytes"`
	PlannerMaxPromptBytes   int `yaml:"planner_max_prompt_bytes"`
	PlannerMaxRetriesPerReq int `yaml:"planner_max_retries_per_req"`
}

type AgentConfig struct {
	Cmd   string `yaml:"cmd"`
	Input string `yaml:"input"` // stdin | args (MVP supports stdin)
}

type PlanningConfig struct {
	Enabled      bool   `yaml:"enabled"`
	PlannerAgent string `yaml:"planner_agent"`
	PromptFile   string `yaml:"prompt_file"`
	Interactive  bool   `yaml:"interactive"`

	PlanOutput PlanningPlanOutput `yaml:"plan_output"`

	Constraints PlanningConstraints `yaml:"constraints"`
}

type PlanningPlanOutput struct {
	JSON   string `yaml:"json"`
	MD     string `yaml:"md"`
	Schema string `yaml:"schema"`
}

type PlanningConstraints struct {
	MaxTasks     int  `yaml:"max_tasks"`
	RequireGates bool `yaml:"require_gates"`
}

func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg Config
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return nil, err
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	applyDefaults(&cfg)
	return &cfg, nil
}

func applyDefaults(cfg *Config) {
	if cfg.Project.RepoRoot == "" {
		cfg.Project.RepoRoot = "."
	}
	if cfg.UI.SuggestAnswers <= 0 {
		cfg.UI.SuggestAnswers = 3
	}
	if cfg.UI.LogTailLines <= 0 {
		cfg.UI.LogTailLines = 200
	}
	if cfg.Limits.LLMTimeoutSecDefault <= 0 {
		cfg.Limits.LLMTimeoutSecDefault = 120
	}
	if cfg.Planning.Constraints.MaxTasks <= 0 {
		cfg.Planning.Constraints.MaxTasks = 25
	}
}

func (c *Config) validate() error {
	if c.Version == 0 {
		return errors.New("missing config: version")
	}
	if c.Version != 1 {
		return fmt.Errorf("unsupported config version: %d", c.Version)
	}

	if c.Project.Name == "" {
		return errors.New("missing config: project.name")
	}
	if c.Project.RepoRoot == "" {
		return errors.New("missing config: project.repo_root")
	}

	if !c.Planning.Enabled {
		return errors.New("planning.enabled is false (MVP expects planning enabled)")
	}
	if c.Planning.PlannerAgent == "" {
		return errors.New("missing config: planning.planner_agent")
	}
	if c.Planning.PromptFile == "" {
		return errors.New("missing config: planning.prompt_file")
	}
	if c.Planning.PlanOutput.JSON == "" || c.Planning.PlanOutput.MD == "" || c.Planning.PlanOutput.Schema == "" {
		return errors.New("missing config: planning.plan_output.{json,md,schema}")
	}

	if c.Agents == nil || len(c.Agents) == 0 {
		return errors.New("missing config: agents")
	}
	agent, ok := c.Agents[c.Planning.PlannerAgent]
	if !ok {
		return fmt.Errorf("planning.planner_agent not found in agents: %q", c.Planning.PlannerAgent)
	}
	if agent.Cmd == "" {
		return fmt.Errorf("agents.%s.cmd is empty", c.Planning.PlannerAgent)
	}
	if agent.Input != "" && agent.Input != "stdin" && agent.Input != "args" {
		return fmt.Errorf("agents.%s.input must be stdin|args (got %q)", c.Planning.PlannerAgent, agent.Input)
	}
	return nil
}
