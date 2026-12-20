package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
)

type mode int

const (
	browsing mode = iota
	picking
	typingCustom
	typingNote
	confirmingDismiss
	showingHelp
)

type item struct{ q Question }

func (i item) Title() string { return i.q.Title }
func (i item) Description() string {
	return i.q.Agent() + " · " + i.q.Repo() + " · " + age(i.q.CreatedAt)
}

// FilterValue starts with the title so the list's match highlighting lands on the title text.
func (i item) FilterValue() string {
	return strings.Join([]string{i.q.Title, i.q.Agent(), i.q.Repo(), i.q.Body}, " ")
}

type (
	tickMsg      struct{}
	deliveredMsg struct {
		q   Question
		err error
	}
	statusMsg string
)

var (
	headerStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
	statusStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	errorStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	dimStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	cursorStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("212")).Bold(true)
	previewStyle = lipgloss.NewStyle().Border(lipgloss.NormalBorder(), false, false, false, true).
			BorderForeground(lipgloss.Color("238")).PaddingLeft(1)
	panelStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("212")).Padding(0, 1)
)

const helpText = `inbox keys

  j/k  g/G      move                 enter   answer selected question
  /             fuzzy filter         o       jump to the asking agent
  esc           clear filter         d       dismiss (nothing is sent)
  ctrl-d/u      scroll preview       r       retry an undelivered answer
  tab           full-width preview   ?       this help
  q             quit

full-width preview: j/k g/G ctrl-d/u scroll, tab or esc back

answer picker
  j/k enter, 1-9   pick an option     c   write a custom answer
  n                add a note         s   send the note alone, no pick
  esc              back

text input: enter sends, alt+enter new line, esc back
ctrl-d/u scroll the question while answering

press any key to close`

type model struct {
	store  Store
	list   list.Model
	vp     viewport.Model
	note   textinput.Model
	custom textarea.Model

	mode        mode
	zoomed      bool
	pickCursor  int
	pendingNote string
	status      string

	width, height int
	signature     string
	previewKey    string
	renderer      *glamour.TermRenderer
	rendererWidth int
}

func runTUI(store Store) error {
	l := list.New(nil, list.NewDefaultDelegate(), 0, 0)
	l.Title = "questions"
	l.SetShowHelp(false)
	l.DisableQuitKeybindings()
	l.KeyMap.ShowFullHelp.SetEnabled(false)
	l.KeyMap.CloseFullHelp.SetEnabled(false)
	// The list binds d/u to paging; d is dismiss here.
	l.KeyMap.NextPage = key.NewBinding(key.WithKeys("right", "l", "pgdown", "f"))
	l.KeyMap.PrevPage = key.NewBinding(key.WithKeys("left", "h", "pgup", "b"))

	note := textinput.New()
	note.Placeholder = "note sent with your choice"
	custom := textarea.New()
	custom.Placeholder = "your answer"
	custom.ShowLineNumbers = false
	custom.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("alt+enter"))

	m := model{store: store, list: l, vp: viewport.New(0, 0), note: note, custom: custom}
	m.reload()
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	return err
}

func tick() tea.Cmd { return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{} }) }

func (m model) Init() tea.Cmd { return tick() }

func (m *model) selected() (Question, bool) {
	it, ok := m.list.SelectedItem().(item)
	return it.q, ok
}

func (m *model) reload() {
	qs, err := m.store.Pending()
	if err != nil {
		m.status = errorStyle.Render(err.Error())
	}
	var sig strings.Builder
	items := make([]list.Item, len(qs))
	for i, q := range qs {
		items[i] = item{q}
		fmt.Fprintf(&sig, "%s|%s|%v\n", q.ID, q.LastError, q.Draft)
	}
	if sig.String() != m.signature {
		m.signature = sig.String()
		m.list.SetItems(items)
		m.previewKey = ""
	}
	m.refreshPreview()
}

func (m *model) layout() (listW, previewW, bodyH int) {
	if !m.zoomed {
		listW = m.width * 40 / 100
	}
	return listW, m.width - listW - 2, m.height - 2
}

// previewHeight leaves room for the answer panel, so scrolling can reach the last line above it.
func (m *model) previewHeight() int {
	_, _, bodyH := m.layout()
	if q, ok := m.selected(); ok {
		if p := m.panel(q); p != "" {
			return max(bodyH-lipgloss.Height(p), 1)
		}
	}
	return bodyH
}

func (m *model) scrollPreview(msg tea.KeyMsg) {
	full := m.vp.Height
	m.vp.Height = m.previewHeight()
	switch msg.String() {
	case "g":
		m.vp.GotoTop()
	case "G":
		m.vp.GotoBottom()
	default:
		m.vp, _ = m.vp.Update(msg)
	}
	m.vp.Height = full
}

func (m *model) resize() {
	listW, previewW, bodyH := m.layout()
	m.list.SetSize(listW, bodyH)
	m.vp.Width, m.vp.Height = previewW, bodyH
	m.custom.SetWidth(previewW - 4)
	m.note.Width = previewW - 6
	m.previewKey = ""
	m.refreshPreview()
}

// refreshPreview re-renders only when the question, its state or the width changed, so the
// once-a-second poll does not reset the scroll position.
func (m *model) refreshPreview() {
	q, ok := m.selected()
	key := fmt.Sprintf("%s|%d|%s", q.ID, m.vp.Width, m.signature)
	if key == m.previewKey {
		return
	}
	if !strings.HasPrefix(m.previewKey, q.ID+"|") {
		m.vp.GotoTop()
	}
	m.previewKey = key
	if !ok {
		m.vp.SetContent(dimStyle.Render("No pending questions."))
		return
	}
	m.vp.SetContent(m.renderPreview(q))
}

func (m *model) markdown(body string) string {
	if m.renderer == nil || m.rendererWidth != m.vp.Width {
		r, err := glamour.NewTermRenderer(glamour.WithStandardStyle("dark"), glamour.WithWordWrap(max(m.vp.Width-2, 20)))
		if err != nil {
			return body
		}
		m.renderer, m.rendererWidth = r, m.vp.Width
	}
	out, err := m.renderer.Render(body)
	if err != nil {
		return body
	}
	return out
}

func (m *model) renderPreview(q Question) string {
	var b strings.Builder
	b.WriteString(headerStyle.Render(q.Title) + "\n")
	if strings.TrimSpace(q.Body) != "" {
		b.WriteString(m.markdown(q.Body))
	} else {
		b.WriteString("\n")
	}
	if q.Free {
		b.WriteString(dimStyle.Render("Free-form: type your answer.") + "\n")
	}
	for i, o := range q.Options {
		star := "  "
		if o == q.Recommended {
			star = "★ "
		}
		fmt.Fprintf(&b, "%s%d. %s\n", star, i+1, o)
	}
	b.WriteString("\n" + dimStyle.Render(fmt.Sprintf("%s · %s · pane %s · asked %s",
		q.Agent(), q.Cwd, q.PaneID, q.CreatedAt.Format("Mon 2 Jan 15:04"))) + "\n")
	if q.LastError != "" {
		b.WriteString("\n" + errorStyle.Render("Delivery failed: "+q.LastError) + "\n")
	}
	if q.Draft != nil {
		b.WriteString(errorStyle.Render("Undelivered answer: " + cmp.Or(q.Draft.Choice, "(note only)")))
		if q.Draft.Note != "" {
			b.WriteString(errorStyle.Render(" (note: " + q.Draft.Note + ")"))
		}
		b.WriteString("\n" + dimStyle.Render("r retries it · o jumps to the agent") + "\n")
	}
	return b.String()
}

func (m model) deliver(id string, a Answer) tea.Cmd {
	store := m.store
	return func() tea.Msg {
		q, err := store.Deliver(id, a)
		return deliveredMsg{q, err}
	}
}

func focus(paneID string) tea.Cmd {
	return func() tea.Msg {
		if _, err := herdr("agent", "focus", paneID); err != nil {
			return statusMsg(errorStyle.Render("focus failed: " + err.Error()))
		}
		return statusMsg("")
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resize()
		return m, nil
	case tickMsg:
		m.reload()
		return m, tick()
	case statusMsg:
		m.status = string(msg)
		return m, nil
	case deliveredMsg:
		if msg.err != nil {
			m.status = errorStyle.Render("Not delivered: " + msg.err.Error())
		} else {
			m.status = "Sent to " + msg.q.Agent() + "."
		}
		m.reload()
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}
	q, ok := m.selected()
	answering := m.mode == picking || m.mode == typingCustom || m.mode == typingNote
	if s := msg.String(); answering && (s == "ctrl+d" || s == "ctrl+u") {
		m.scrollPreview(msg)
		return m, nil
	}
	switch m.mode {
	case showingHelp:
		m.mode = browsing
		return m, nil

	case confirmingDismiss:
		m.mode = browsing
		if msg.String() == "y" && ok {
			if err := m.store.Dismiss(q.ID); err != nil {
				m.status = errorStyle.Render(err.Error())
			} else {
				m.status = "Dismissed."
			}
			m.reload()
		} else {
			m.status = ""
		}
		return m, nil

	case typingNote:
		switch msg.String() {
		case "enter":
			m.pendingNote = strings.TrimSpace(m.note.Value())
			m.mode = picking
		case "esc":
			m.mode = picking
		default:
			var cmd tea.Cmd
			m.note, cmd = m.note.Update(msg)
			return m, cmd
		}
		return m, nil

	case typingCustom:
		switch msg.String() {
		case "enter":
			text := strings.TrimSpace(m.custom.Value())
			if text == "" || !ok {
				return m, nil
			}
			m.mode = browsing
			m.status = "Sending…"
			return m, m.deliver(q.ID, Answer{Choice: text, Note: m.pendingNote})
		case "esc":
			if q.Free {
				m.mode = browsing
			} else {
				m.mode = picking
			}
			return m, nil
		}
		var cmd tea.Cmd
		m.custom, cmd = m.custom.Update(msg)
		return m, cmd

	case picking:
		if !ok {
			m.mode = browsing
			return m, nil
		}
		s := msg.String()
		switch s {
		case "j", "down":
			m.pickCursor = min(m.pickCursor+1, len(q.Options)-1)
		case "k", "up":
			m.pickCursor = max(m.pickCursor-1, 0)
		case "enter":
			return m.pick(q, m.pickCursor)
		case "c":
			m.custom.Reset()
			m.custom.Focus()
			m.mode = typingCustom
			return m, textarea.Blink
		case "n":
			m.note.SetValue(m.pendingNote)
			m.note.Focus()
			m.mode = typingNote
			return m, textinput.Blink
		case "s":
			if m.pendingNote == "" {
				m.status = "Add a note with n first."
				return m, nil
			}
			m.mode = browsing
			m.status = "Sending…"
			return m, m.deliver(q.ID, Answer{Note: m.pendingNote})
		case "esc", "q":
			m.mode = browsing
		default:
			if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(q.Options) {
				return m.pick(q, n-1)
			}
		}
		return m, nil
	}

	if m.list.FilterState() == list.Filtering {
		return m.updateList(msg)
	}
	m.status = ""
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "?":
		m.mode = showingHelp
	case "tab":
		m.zoomed = !m.zoomed
		m.resize()
	case "esc":
		if m.zoomed {
			m.zoomed = false
			m.resize()
		}
	case "enter":
		if !ok {
			return m, nil
		}
		m.pendingNote = ""
		if q.Free {
			m.custom.Reset()
			m.custom.Focus()
			m.mode = typingCustom
			return m, textarea.Blink
		}
		m.pickCursor = max(0, slices.Index(q.Options, q.Recommended))
		m.mode = picking
	case "o":
		if ok {
			return m, focus(q.PaneID)
		}
	case "d":
		if ok {
			m.mode = confirmingDismiss
		}
	case "r":
		if ok && q.Draft != nil {
			m.status = "Retrying…"
			return m, m.deliver(q.ID, *q.Draft)
		}
	case "ctrl+d", "ctrl+u":
		m.scrollPreview(msg)
	default:
		if m.zoomed {
			m.scrollPreview(msg)
			return m, nil
		}
		return m.updateList(msg)
	}
	return m, nil
}

func (m model) pick(q Question, i int) (tea.Model, tea.Cmd) {
	m.mode = browsing
	m.status = "Sending…"
	return m, m.deliver(q.ID, Answer{Choice: q.Options[i], Note: m.pendingNote})
}

func (m model) updateList(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	m.refreshPreview()
	return m, cmd
}

func (m model) panel(q Question) string {
	switch m.mode {
	case picking:
		var b strings.Builder
		b.WriteString("Answer:\n")
		for i, o := range q.Options {
			line := fmt.Sprintf("%d. %s", i+1, o)
			if o == q.Recommended {
				line += " ★"
			}
			if i == m.pickCursor {
				b.WriteString(cursorStyle.Render("> "+line) + "\n")
			} else {
				b.WriteString("  " + line + "\n")
			}
		}
		if m.pendingNote != "" {
			b.WriteString(dimStyle.Render("note: "+m.pendingNote) + "\n")
		}
		b.WriteString(dimStyle.Render("enter/1-9 send · c custom · n note · s note only · esc back"))
		return panelStyle.Render(b.String())
	case typingCustom:
		return panelStyle.Render("Your answer:\n" + m.custom.View() + "\n" +
			dimStyle.Render("enter send · alt+enter newline · esc back"))
	case typingNote:
		return panelStyle.Render("Note:\n" + m.note.View() + "\n" + dimStyle.Render("enter keep · esc cancel"))
	case confirmingDismiss:
		return panelStyle.Render("Dismiss this question? Nothing is sent to the agent. (y/n)")
	}
	return ""
}

func (m model) View() string {
	if m.width == 0 {
		return ""
	}
	listW, previewW, bodyH := m.layout()
	header := headerStyle.Render(fmt.Sprintf("inbox · %d pending", len(m.list.Items())))

	var body string
	if m.mode == showingHelp {
		body = lipgloss.Place(m.width, bodyH, lipgloss.Center, lipgloss.Center, panelStyle.Render(helpText))
	} else {
		vp := m.vp
		vp.Height = m.previewHeight()
		right := vp.View()
		if q, ok := m.selected(); ok {
			if p := m.panel(q); p != "" {
				right = lipgloss.JoinVertical(lipgloss.Left, vp.View(), p)
			}
		}
		right = previewStyle.Width(previewW + 1).Height(bodyH).MaxHeight(bodyH).Render(right)
		if m.zoomed {
			body = right
		} else {
			left := lipgloss.NewStyle().Width(listW).Height(bodyH).Render(m.list.View())
			body = lipgloss.JoinHorizontal(lipgloss.Top, left, right)
		}
	}
	status := m.status
	if status == "" {
		status = statusStyle.Render("enter answer · tab full preview · o jump · d dismiss · / filter · ? help · q quit")
		if m.zoomed {
			status = statusStyle.Render("j/k g/G ctrl-d/u scroll · enter answer · tab/esc back · ? help")
		}
	}
	return lipgloss.JoinVertical(lipgloss.Left, header, body, status)
}
