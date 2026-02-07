package ui

import (
	"context"
	"fmt"
	"path/filepath"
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

type overlay int

const (
	overlayNone overlay = iota
	overlayHelp
	overlayRaw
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

	phase   phase
	overlay overlay

	goalInput   textinput.Model
	answerInput textinput.Model
	spin        spinner.Model

	question      string
	suggestions   []string
	allowFreeText bool
	suggestionIdx int
	focusSuggest  bool

	planSummary string

	lastRaw string
	err     error
	status  string

	width  int
	height int

	mainScroll int
	rawScroll  int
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
	goal.Placeholder = "Describe the goal (what do you want to achieve?)"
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
		overlay:     overlayNone,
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
			m.suggestionIdx = 0
			m.focusSuggest = !m.allowFreeText
			if m.allowFreeText {
				m.answerInput.Focus()
			} else {
				m.answerInput.Blur()
			}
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
		m.goalInput.Width = clamp(m.width-10, 20, 110)
		m.answerInput.Width = clamp(m.width-10, 20, 110)
		return m, nil

	case tea.KeyMsg:
		if m.overlay != overlayNone {
			switch msg.String() {
			case "esc", "q", "v", "?":
				m.overlay = overlayNone
				return m, nil
			case "up", "k":
				if m.overlay == overlayRaw {
					m.rawScroll = max(0, m.rawScroll-1)
				} else {
					m.mainScroll = max(0, m.mainScroll-1)
				}
				return m, nil
			case "down", "j":
				if m.overlay == overlayRaw {
					m.rawScroll++
				} else {
					m.mainScroll++
				}
				return m, nil
			case "pgup":
				if m.overlay == overlayRaw {
					m.rawScroll = max(0, m.rawScroll-10)
				} else {
					m.mainScroll = max(0, m.mainScroll-10)
				}
				return m, nil
			case "pgdown":
				if m.overlay == overlayRaw {
					m.rawScroll += 10
				} else {
					m.mainScroll += 10
				}
				return m, nil
			case "home":
				if m.overlay == overlayRaw {
					m.rawScroll = 0
				} else {
					m.mainScroll = 0
				}
				return m, nil
			}
		}

		switch msg.String() {
		case "ctrl+c", "q":
			return m, tea.Quit
		case "?":
			m.overlay = overlayHelp
			m.mainScroll = 0
			return m, nil
		case "v":
			if strings.TrimSpace(m.lastRaw) != "" {
				m.overlay = overlayRaw
				m.rawScroll = 0
			} else {
				m.status = "No raw planner output yet"
			}
			return m, nil
		case "n":
			_ = m.eng.Close()
			m.phase = phaseGoal
			m.overlay = overlayNone
			m.goalInput.SetValue("")
			m.goalInput.Focus()
			m.answerInput.SetValue("")
			m.answerInput.Blur()
			m.question = ""
			m.suggestions = nil
			m.allowFreeText = false
			m.suggestionIdx = 0
			m.focusSuggest = false
			m.planSummary = ""
			m.lastRaw = ""
			m.err = nil
			m.status = ""
			m.mainScroll = 0
			m.rawScroll = 0
			return m, textinput.Blink
		}

		switch m.phase {
		case phaseGoal:
			switch msg.String() {
			case "enter":
				goal := strings.TrimSpace(m.goalInput.Value())
				if goal == "" {
					m.status = "Goal is empty"
					return m, nil
				}
				if err := m.eng.StartPlanningRun(goal); err != nil {
					m.phase = phaseError
					m.err = err
					return m, nil
				}

				m.status = ""
				m.phase = phaseThinking
				return m, tea.Batch(m.spin.Tick, m.plannerNextCmd())
			}

			var cmd tea.Cmd
			m.goalInput, cmd = m.goalInput.Update(msg)
			return m, cmd

		case phaseQuestion:
			switch msg.String() {
			case "tab":
				if len(m.suggestions) == 0 {
					return m, nil
				}
				if !m.allowFreeText {
					m.focusSuggest = true
					m.answerInput.Blur()
					return m, nil
				}

				m.focusSuggest = !m.focusSuggest
				if m.focusSuggest {
					m.answerInput.Blur()
				} else {
					m.answerInput.Focus()
				}
				return m, nil
			case "up", "k":
				if m.focusSuggest && len(m.suggestions) > 0 {
					m.suggestionIdx = max(0, m.suggestionIdx-1)
					return m, nil
				}
			case "down", "j":
				if m.focusSuggest && len(m.suggestions) > 0 {
					m.suggestionIdx = min(len(m.suggestions)-1, m.suggestionIdx+1)
					return m, nil
				}
			case "enter":
				ans := strings.TrimSpace(m.answerInput.Value())

				// Priority:
				// 1) typed answer (if allowed and not empty and focus is on input)
				// 2) selected suggestion (if any)
				// 3) nothing
				if m.allowFreeText && !m.focusSuggest && ans != "" {
					if err := m.eng.PlanningAppendAnswer(ans); err != nil {
						m.phase = phaseError
						m.err = err
						return m, nil
					}
				} else if len(m.suggestions) > 0 {
					m.suggestionIdx = clamp(m.suggestionIdx, 0, len(m.suggestions)-1)
					if err := m.eng.PlanningAppendAnswer(m.suggestions[m.suggestionIdx]); err != nil {
						m.phase = phaseError
						m.err = err
						return m, nil
					}
				} else {
					m.status = "Nothing to send"
					return m, nil
				}

				m.status = ""
				m.answerInput.SetValue("")
				if m.allowFreeText && !m.focusSuggest {
					m.answerInput.Focus()
				}
				m.phase = phaseThinking
				return m, tea.Batch(m.spin.Tick, m.plannerNextCmd())
			default:
				// Quick pick suggestions with 1-9.
				if len(msg.String()) == 1 && msg.String()[0] >= '1' && msg.String()[0] <= '9' {
					idx := int(msg.String()[0] - '1')
					if idx >= 0 && idx < len(m.suggestions) {
						if err := m.eng.PlanningAppendAnswer(m.suggestions[idx]); err != nil {
							m.phase = phaseError
							m.err = err
							return m, nil
						}
						m.status = ""
						m.answerInput.SetValue("")
						m.phase = phaseThinking
						return m, tea.Batch(m.spin.Tick, m.plannerNextCmd())
					}
				}
			}

			var cmd tea.Cmd
			if m.allowFreeText && !m.focusSuggest {
				m.answerInput, cmd = m.answerInput.Update(msg)
				return m, cmd
			}
			return m, nil

		case phasePlan:
			switch msg.String() {
			case "up", "k":
				m.mainScroll = max(0, m.mainScroll-1)
				return m, nil
			case "down", "j":
				m.mainScroll++
				return m, nil
			case "pgup":
				m.mainScroll = max(0, m.mainScroll-10)
				return m, nil
			case "pgdown":
				m.mainScroll += 10
				return m, nil
			case "home":
				m.mainScroll = 0
				return m, nil
			}
		case phaseThinking:
			// allow quit while thinking
		case phaseError:
			switch msg.String() {
			case "up", "k":
				m.mainScroll = max(0, m.mainScroll-1)
				return m, nil
			case "down", "j":
				m.mainScroll++
				return m, nil
			case "pgup":
				m.mainScroll = max(0, m.mainScroll-10)
				return m, nil
			case "pgdown":
				m.mainScroll += 10
				return m, nil
			case "home":
				m.mainScroll = 0
				return m, nil
			}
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
			m.status = ""
			m.mainScroll = 0
			return m, nil
		}

		m.lastRaw = msg.raw
		m.status = ""
		m.mainScroll = 0

		switch msg.msg.Type {
		case "QUESTION":
			m.phase = phaseQuestion
			m.question = msg.msg.Question
			m.suggestions = msg.msg.SuggestedAnswers
			m.allowFreeText = msg.msg.AllowFreeText
			m.suggestionIdx = 0
			m.focusSuggest = !m.allowFreeText
			if m.allowFreeText {
				m.answerInput.Focus()
			} else {
				m.answerInput.Blur()
			}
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
	st := styles(m.width)
	title := st.title.Render("loop")

	phaseLabel := ""
	switch m.phase {
	case phaseGoal:
		phaseLabel = "GOAL"
	case phaseThinking:
		phaseLabel = "THINKING"
	case phaseQuestion:
		phaseLabel = "QUESTION"
	case phasePlan:
		phaseLabel = "PLAN"
	case phaseError:
		phaseLabel = "ERROR"
	}

	repoShort := filepath.Base(m.eng.RepoRoot)
	sub := fmt.Sprintf("%s  agent:%s", repoShort, m.eng.Config.Planning.PlannerAgent)
	if m.eng.RunID != "" {
		sub += fmt.Sprintf("  run:%s", m.eng.RunID)
	}

	headerLeft := title + st.dim.Render("  "+phaseLabel)
	header := headerLeft + "\n" + st.dim.Render(sub) + "\n" + st.rule.Render(strings.Repeat("─", clamp(m.width, 10, 200))) + "\n"

	if m.overlay == overlayHelp {
		body := helpText()
		return header + st.panel.Render(scrollBlock(body, contentHeight(m.height), m.mainScroll, clamp(m.width-12, 30, 120))) + "\n" + st.footer.Render("esc/q/? close")
	}
	if m.overlay == overlayRaw {
		raw := m.lastRaw
		if strings.TrimSpace(raw) == "" {
			raw = "(no raw output yet)"
		}
		body := "Raw planner output (JSON):\n\n" + raw
		return header + st.panel.Render(scrollBlock(body, contentHeight(m.height), m.rawScroll, clamp(m.width-12, 30, 120))) + "\n" + st.footer.Render("esc/q/v close  up/down/pgup/pgdn scroll")
	}

	footer := st.footer.Render(m.footerHint())
	if strings.TrimSpace(m.status) != "" {
		footer = st.footer.Render(st.warn.Render(m.status) + "  " + m.footerHint())
	}

	switch m.phase {
	case phaseGoal:
		body := st.h1.Render("Goal") + "\n" +
			st.dim.Render("Describe what you want to achieve. Keep it specific.") + "\n\n" +
			m.goalInput.View() + "\n\n" +
			st.dim.Render("Enter to start  |  ? help  |  v raw  |  n new  |  q quit")
		return header + st.panel.Render(body) + "\n" + footer

	case phaseThinking:
		body := st.h1.Render("Planning") + "\n" +
			fmt.Sprintf("%s %s\n\n", st.spin.Render(m.spin.View()), "Thinking...") +
			st.dim.Render("This can take a while depending on your agent and timeout settings.") + "\n\n" +
			st.dim.Render("q quit  |  n new  |  ? help  |  v raw")
		return header + st.panel.Render(body) + "\n" + footer

	case phaseQuestion:
		var b strings.Builder
		b.WriteString(st.h1.Render("Planner Question"))
		b.WriteString("\n\n")
		b.WriteString(wrapPreserveNewlines(m.question, clamp(m.width-12, 30, 120)))
		b.WriteString("\n\n")

		if len(m.suggestions) > 0 {
			b.WriteString(st.h2.Render("Suggested answers"))
			b.WriteString("\n")
			b.WriteString(renderSuggestions(st, m.suggestions, m.suggestionIdx, m.focusSuggest))
			b.WriteString("\n")
		}

		if !m.allowFreeText {
			b.WriteString(st.dim.Render("Free text is disabled by planner. Pick a suggestion.") + "\n\n")
		} else {
			if m.focusSuggest {
				b.WriteString(st.dim.Render("Tab switches focus. Enter sends selected suggestion.") + "\n\n")
			} else {
				b.WriteString(st.dim.Render("Tab switches focus. Enter sends typed answer (or suggestion if empty).") + "\n\n")
			}
			b.WriteString(st.h2.Render("Your answer"))
			b.WriteString("\n")
			b.WriteString(m.answerInput.View())
			b.WriteString("\n\n")
		}

		b.WriteString(st.dim.Render("enter send  |  tab focus  |  1-9 quick pick  |  v raw  |  ? help  |  n new  |  q quit"))
		return header + st.panel.Render(b.String()) + "\n" + footer

	case phasePlan:
		paths := fmt.Sprintf("Saved:\n  %s\n  %s\n", m.eng.Config.Planning.PlanOutput.JSON, m.eng.Config.Planning.PlanOutput.MD)
		body := st.h1.Render("Plan Ready") + "\n\n" +
			st.dim.Render(paths) + "\n" +
			scrollBlock(m.planSummary, contentHeight(m.height), m.mainScroll, clamp(m.width-12, 30, 120)) + "\n\n" +
			st.dim.Render("up/down scroll  |  v raw  |  ? help  |  n new  |  q quit")
		return header + st.panel.Render(body) + "\n" + footer

	case phaseError:
		body := st.h1.Render("Error") + "\n\n" +
			st.err.Render(m.err.Error()) + "\n\n"
		if strings.TrimSpace(m.lastRaw) != "" {
			body += st.dim.Render("Tip: press v to view raw planner output.") + "\n\n"
		}
		body += st.dim.Render("up/down scroll  |  v raw  |  ? help  |  n new  |  q quit") + "\n\n"
		if strings.TrimSpace(m.lastRaw) != "" {
			body += st.h2.Render("Last output (preview)") + "\n"
			body += scrollBlock(truncate(m.lastRaw, 4000), contentHeight(m.height), m.mainScroll, clamp(m.width-12, 30, 120))
		}
		return header + st.panel.Render(body) + "\n" + footer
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

func wrapPreserveNewlines(s string, width int) string {
	s = strings.TrimSpace(s)
	if width <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	var b strings.Builder
	for i, ln := range lines {
		ln = strings.TrimRight(ln, " \t")
		if strings.TrimSpace(ln) == "" {
			if i != 0 {
				b.WriteByte('\n')
			}
			continue
		}
		b.WriteString(wrapLine(ln, width))
		if i != len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func wrapLine(s string, width int) string {
	if width <= 0 || len(s) <= width {
		return s
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return strings.TrimSpace(s)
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

type uiStyles struct {
	title  lipgloss.Style
	h1     lipgloss.Style
	h2     lipgloss.Style
	panel  lipgloss.Style
	dim    lipgloss.Style
	rule   lipgloss.Style
	footer lipgloss.Style
	err    lipgloss.Style
	warn   lipgloss.Style
	spin   lipgloss.Style

	sugg      lipgloss.Style
	suggFocus lipgloss.Style
	suggSel   lipgloss.Style
}

func styles(width int) uiStyles {
	_ = width
	accent := lipgloss.Color("39")
	dim := lipgloss.Color("241")
	err := lipgloss.Color("196")
	warn := lipgloss.Color("214")
	spin := lipgloss.Color("45")

	border := lipgloss.RoundedBorder()
	return uiStyles{
		title: lipgloss.NewStyle().Bold(true).Foreground(accent),
		h1:    lipgloss.NewStyle().Bold(true),
		h2:    lipgloss.NewStyle().Bold(true).Foreground(accent),
		panel: lipgloss.NewStyle().
			Border(border).
			BorderForeground(dim).
			Padding(1, 2),
		dim:    lipgloss.NewStyle().Foreground(dim),
		rule:   lipgloss.NewStyle().Foreground(dim),
		footer: lipgloss.NewStyle().Foreground(dim),
		err:    lipgloss.NewStyle().Foreground(err).Bold(true),
		warn:   lipgloss.NewStyle().Foreground(warn).Bold(true),
		spin:   lipgloss.NewStyle().Foreground(spin),
		sugg: lipgloss.NewStyle().
			Foreground(dim),
		suggFocus: lipgloss.NewStyle().
			Foreground(accent),
		suggSel: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("230")).
			Background(accent),
	}
}

func (m model) footerHint() string {
	switch m.phase {
	case phaseGoal:
		return "enter start  |  ? help  |  q quit"
	case phaseThinking:
		return "q quit  |  n new  |  v raw  |  ? help"
	case phaseQuestion:
		return "enter send  |  tab focus  |  1-9 pick  |  v raw  |  n new  |  q quit"
	case phasePlan:
		return "up/down scroll  |  v raw  |  n new  |  q quit"
	case phaseError:
		return "v raw  |  n new  |  q quit"
	default:
		return "q quit"
	}
}

func renderSuggestions(st uiStyles, sugg []string, sel int, focus bool) string {
	if len(sugg) == 0 {
		return ""
	}
	sel = clamp(sel, 0, len(sugg)-1)
	var b strings.Builder
	for i := 0; i < len(sugg) && i < 9; i++ {
		prefix := fmt.Sprintf(" %d ", i+1)
		line := prefix + sugg[i]
		if i == sel {
			if focus {
				b.WriteString(st.suggSel.Render(line))
			} else {
				b.WriteString(st.suggFocus.Render("▸" + line))
			}
		} else {
			b.WriteString(st.sugg.Render("  " + line))
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

func helpText() string {
	return strings.TrimSpace(`
Keys

Global:
  q, ctrl+c        Quit
  n               New run (reset)
  ?               Help
  v               View raw planner output (if available)
  esc             Close overlays

Goal:
  enter           Start planning

Question:
  tab             Switch focus between typed answer and suggestions
  up/down         Navigate suggestions (when focused)
  1-9             Quick pick suggested answer
  enter           Send (typed answer if allowed and not empty, otherwise selected suggestion)

Plan / Error:
  up/down, pgup/pgdn, home   Scroll
`)
}

func contentHeight(screenH int) int {
	// Roughly: header (3) + footer (1) + panel border/padding.
	h := screenH - 8
	if h < 6 {
		return 6
	}
	return h
}

func scrollBlock(s string, height int, scroll int, wrapWidth int) string {
	s = strings.TrimRight(s, "\n")
	if height <= 0 {
		return s
	}
	s = wrapPreserveNewlines(s, wrapWidth)
	lines := strings.Split(s, "\n")
	if len(lines) <= height {
		return s
	}
	if height == 1 {
		maxScroll := len(lines) - 1
		scroll = clamp(scroll, 0, maxScroll)
		return lipgloss.NewStyle().Foreground(lipgloss.Color("241")).Render(fmt.Sprintf("(%d/%d)", scroll+1, maxScroll+1))
	}

	maxScroll := len(lines) - (height - 1)
	scroll = clamp(scroll, 0, maxScroll)
	main := strings.Join(lines[scroll:scroll+(height-1)], "\n")
	counter := lipgloss.NewStyle().Foreground(lipgloss.Color("241")).Render(fmt.Sprintf("(%d/%d)", scroll+1, maxScroll+1))
	return main + "\n" + counter
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
