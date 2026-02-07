package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"greenloop/internal/engine"
)

type phase int

const (
	phaseGoal phase = iota
	phaseThinking
	phaseQuestion
	phasePlan
	phaseError
)

type plannerResultMsg struct {
	msg PlannerMsgView
	raw string
	err error
}

type PlannerMsgView struct {
	Type string

	Question         string
	SuggestedAnswers []string
	AllowFreeText    bool

	PlanSummary string
}

type model struct {
	eng *engine.Engine

	phase phase

	goalInput   textinput.Model
	answerInput textinput.Model
	spin        spinner.Model

	question      string
	suggestions   []string
	allowFreeText bool

	planSummary string

	lastRaw string
	err     error

	width  int
	height int
}

func Run(eng *engine.Engine) error {
	m := newModel(eng)
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	_ = eng.Close()
	return err
}

func newModel(eng *engine.Engine) model {
	goal := textinput.New()
	goal.Placeholder = "Describe the goal for the planner"
	goal.Focus()
	goal.CharLimit = 1000
	goal.Width = 60

	ans := textinput.New()
	ans.Placeholder = "Answer..."
	ans.CharLimit = 2000
	ans.Width = 60

	sp := spinner.New()
	sp.Spinner = spinner.Line

	m := model{
		eng:         eng,
		phase:       phaseGoal,
		goalInput:   goal,
		answerInput: ans,
		spin:        sp,
	}

	if res, err := eng.TryResumeLatestPlanningRun(); err != nil {
		m.phase = phaseError
		m.err = err
	} else if res.Resumed {
		switch {
		case res.HasPlan && res.Plan != nil:
			m.phase = phasePlan
			m.planSummary = formatPlanSummary(res.Plan)
		case res.Question != nil:
			m.phase = phaseQuestion
			m.question = res.Question.Question
			m.suggestions = res.Question.SuggestedAnswers
			m.allowFreeText = res.Question.AllowFreeText
			m.answerInput.Focus()
		case res.NeedsNext:
			m.phase = phaseThinking
		default:
			m.phase = phaseGoal
		}
	}

	return m
}

func (m model) Init() tea.Cmd {
	switch m.phase {
	case phaseThinking:
		return tea.Batch(m.spin.Tick, m.plannerNextCmd())
	case phaseQuestion, phaseGoal:
		return textinput.Blink
	default:
		return nil
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q":
			return m, tea.Quit
		case "n":
			_ = m.eng.Close()
			m.phase = phaseGoal
			m.goalInput.SetValue("")
			m.goalInput.Focus()
			m.answerInput.SetValue("")
			m.question = ""
			m.suggestions = nil
			m.allowFreeText = false
			m.planSummary = ""
			m.lastRaw = ""
			m.err = nil
			return m, textinput.Blink
		}

		switch m.phase {
		case phaseGoal:
			switch msg.String() {
			case "enter":
				goal := strings.TrimSpace(m.goalInput.Value())
				if goal == "" {
					return m, nil
				}
				if err := m.eng.StartPlanningRun(goal); err != nil {
					m.phase = phaseError
					m.err = err
					return m, nil
				}

				m.phase = phaseThinking
				return m, tea.Batch(m.spin.Tick, m.plannerNextCmd())
			}

			var cmd tea.Cmd
			m.goalInput, cmd = m.goalInput.Update(msg)
			return m, cmd

		case phaseQuestion:
			switch msg.String() {
			case "enter":
				ans := strings.TrimSpace(m.answerInput.Value())
				if ans == "" {
					return m, nil
				}
				if err := m.eng.PlanningAppendAnswer(ans); err != nil {
					m.phase = phaseError
					m.err = err
					return m, nil
				}
				m.answerInput.SetValue("")
				m.phase = phaseThinking
				return m, tea.Batch(m.spin.Tick, m.plannerNextCmd())
			case "1", "2", "3":
				idx := int(msg.String()[0] - '1')
				if idx >= 0 && idx < len(m.suggestions) {
					ans := m.suggestions[idx]
					if err := m.eng.PlanningAppendAnswer(ans); err != nil {
						m.phase = phaseError
						m.err = err
						return m, nil
					}
					m.answerInput.SetValue("")
					m.phase = phaseThinking
					return m, tea.Batch(m.spin.Tick, m.plannerNextCmd())
				}
			}

			var cmd tea.Cmd
			m.answerInput, cmd = m.answerInput.Update(msg)
			return m, cmd

		case phasePlan:
			// nothing special yet
		case phaseThinking:
			// allow quit while thinking
		case phaseError:
			// allow quit
		}

	case spinner.TickMsg:
		if m.phase == phaseThinking {
			var cmd tea.Cmd
			m.spin, cmd = m.spin.Update(msg)
			return m, cmd
		}
		return m, nil

	case plannerResultMsg:
		if msg.err != nil {
			m.phase = phaseError
			m.err = msg.err
			m.lastRaw = msg.raw
			return m, nil
		}

		m.lastRaw = msg.raw

		switch msg.msg.Type {
		case "QUESTION":
			m.phase = phaseQuestion
			m.question = msg.msg.Question
			m.suggestions = msg.msg.SuggestedAnswers
			m.allowFreeText = msg.msg.AllowFreeText
			m.answerInput.Focus()
			return m, nil
		case "PLAN":
			m.phase = phasePlan
			m.planSummary = msg.msg.PlanSummary
			return m, nil
		default:
			m.phase = phaseError
			m.err = fmt.Errorf("unknown message type: %s", msg.msg.Type)
			return m, nil
		}
	}

	return m, nil
}

func (m model) View() string {
	title := lipgloss.NewStyle().Bold(true).Render("loop (planning MVP)")
	sub := fmt.Sprintf("repo: %s | agent: %s", m.eng.RepoRoot, m.eng.Config.Planning.PlannerAgent)
	if m.eng.RunID != "" {
		sub += fmt.Sprintf(" | run: %s", m.eng.RunID)
	}

	header := title + "\n" + sub + "\n" + strings.Repeat("=", min(80, max(10, m.width))) + "\n"

	switch m.phase {
	case phaseGoal:
		return header +
			"Enter goal/description for the planner:\n\n" +
			m.goalInput.View() + "\n\n" +
			"Keys: Enter start | q quit\n"

	case phaseThinking:
		return header +
			fmt.Sprintf("%s Planning...\n\n", m.spin.View()) +
			"Keys: q quit | n new\n"

	case phaseQuestion:
		body := "Planner question:\n\n" + wrap(m.question, min(80, max(20, m.width-2))) + "\n\n"
		if len(m.suggestions) > 0 {
			body += "Suggested:\n"
			for i := 0; i < len(m.suggestions) && i < 3; i++ {
				body += fmt.Sprintf("  %d) %s\n", i+1, m.suggestions[i])
			}
			body += "\n"
		}
		if !m.allowFreeText {
			body += "(Free text disabled by planner)\n\n"
		}
		body += m.answerInput.View() + "\n\n"
		body += "Keys: Enter send | 1-3 quick answer | n new | q quit\n"
		return header + body

	case phasePlan:
		paths := fmt.Sprintf("Saved:\n  %s\n  %s\n", m.eng.Config.Planning.PlanOutput.JSON, m.eng.Config.Planning.PlanOutput.MD)
		return header +
			"Plan ready.\n\n" +
			paths + "\n" +
			m.planSummary + "\n\n" +
			"Keys: n new | q quit\n"

	case phaseError:
		raw := ""
		if strings.TrimSpace(m.lastRaw) != "" {
			raw = "\nLast planner output:\n" + truncate(m.lastRaw, 2000) + "\n"
		}
		return header +
			lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Render("Error: "+m.err.Error()) +
			raw +
			"\nKeys: n new | q quit\n"
	default:
		return header + "unknown state\n"
	}
}

func (m model) plannerNextCmd() tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		timeoutSec := m.eng.Config.Limits.LLMTimeoutSecDefault
		if timeoutSec <= 0 {
			timeoutSec = 120
		}
		ctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
		defer cancel()

		msg, raw, err := m.eng.PlanningNext(ctx)
		if err != nil {
			return plannerResultMsg{err: err, raw: raw}
		}

		switch msg.Type {
		case "QUESTION":
			return plannerResultMsg{
				msg: PlannerMsgView{
					Type:             "QUESTION",
					Question:         msg.Question,
					SuggestedAnswers: msg.SuggestedAnswers,
					AllowFreeText:    msg.AllowFreeText,
				},
				raw: raw,
			}
		case "PLAN":
			plan, _ := m.eng.PlanningPlan()
			return plannerResultMsg{
				msg: PlannerMsgView{
					Type:        "PLAN",
					PlanSummary: formatPlanSummary(plan),
				},
				raw: raw,
			}
		default:
			return plannerResultMsg{err: fmt.Errorf("unknown message type: %s", msg.Type), raw: raw}
		}
	}
}

func formatPlanSummary(plan *engine.Plan) string {
	if plan == nil {
		return "(no plan parsed)"
	}

	var b strings.Builder
	b.WriteString("Goal: ")
	b.WriteString(plan.Goal)
	b.WriteString("\n\nTasks:\n")
	for _, t := range plan.Tasks {
		b.WriteString(fmt.Sprintf("  %s: %s\n", t.ID, t.Title))
	}
	return b.String()
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func wrap(s string, width int) string {
	s = strings.TrimSpace(s)
	if width <= 0 || len(s) <= width {
		return s
	}

	words := strings.Fields(s)
	if len(words) == 0 {
		return s
	}

	var b strings.Builder
	line := 0
	for _, w := range words {
		if line == 0 {
			b.WriteString(w)
			line = len(w)
			continue
		}
		if line+1+len(w) > width {
			b.WriteByte('\n')
			b.WriteString(w)
			line = len(w)
			continue
		}
		b.WriteByte(' ')
		b.WriteString(w)
		line += 1 + len(w)
	}
	return b.String()
}
