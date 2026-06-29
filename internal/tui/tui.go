package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/alexribeiroio/aws-credentials-manager-cli/internal/app"
	"github.com/alexribeiroio/aws-credentials-manager-cli/internal/awsconfig"
	"github.com/alexribeiroio/aws-credentials-manager-cli/internal/skill"
	"github.com/alexribeiroio/aws-credentials-manager-cli/internal/store"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type model struct {
	store         *store.Store
	paths         app.Paths
	view          string
	mode          string
	selected      int
	accountFilter string
	wizard        accountWizard
	flow          actionFlow
	viewport      viewport.Model
	width         int
	height        int
	status        map[int64]accountStatus
	validating    map[int64]bool
	clients       []store.Client
	accounts      []store.Account
	message       string
	err           error
}

type actionFlow struct {
	kind     string
	title    string
	step     int
	choice   int
	input    textinput.Model
	client   store.Client
	account  store.Account
	values   map[string]string
	confirm  string
	result   string
	agents   []string
	scope    string
	agentAll bool
}

type accountStatus struct {
	Checked bool
	Pending bool
	OK      bool
	Message string
}

type accountValidationMsg struct {
	accountID int64
	status    accountStatus
}

type terminalSessionMsg struct {
	err error
}

type ssoAccountChoice struct {
	ID    string
	Name  string
	Email string
}

type ssoRoleChoice struct {
	Name string
}

type accountWizard struct {
	step           wizardStep
	choice         int
	input          textinput.Model
	clients        []store.Client
	accounts       []store.Account
	profiles       []awsconfig.Profile
	sessions       []awsconfig.SSOSession
	ssoAccounts    []ssoAccountChoice
	ssoRoles       []ssoRoleChoice
	clientSlug     string
	clientName     string
	createClient   bool
	authType       string
	profileName    string
	region         string
	accountID      string
	roleName       string
	ssoSession     string
	createSession  bool
	ssoStartURL    string
	ssoRegion      string
	accessKeyID    string
	secretKey      string
	alias          string
	accountName    string
	environment    string
	customEnv      bool
	manualAccount  bool
	manualRole     bool
	backupLocation string
}

type wizardStep int

const (
	stepClientChoice wizardStep = iota
	stepClientSlug
	stepClientName
	stepAuthType
	stepProfileName
	stepSSOSessionChoice
	stepSSOSessionName
	stepSSOStartURL
	stepSSORegion
	stepSSOAccountChoice
	stepSSOAccountID
	stepSSORoleChoice
	stepSSORoleName
	stepStaticAccessKey
	stepStaticSecretKey
	stepRegionChoice
	stepRegionText
	stepAlias
	stepAccountName
	stepEnvironmentChoice
	stepEnvironmentText
	stepConfirm
)

var (
	titleStyle    = lipgloss.NewStyle().Bold(true)
	faintStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	selectedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Bold(true)
	okStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	errorStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
)

func Run(st *store.Store, paths app.Paths) error {
	vp := viewport.New(80, 20)
	m := model{store: st, paths: paths, viewport: vp, width: 80, height: 24, view: "clients", status: map[int64]accountStatus{}, validating: map[int64]bool{}}
	m.refresh()
	_, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return err
}

func (m model) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, m.validationCmds(false))
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.viewport.Width = max(20, msg.Width)
		m.viewport.Height = max(5, msg.Height)
		return m, nil
	case accountValidationMsg:
		if m.status == nil {
			m.status = map[int64]accountStatus{}
		}
		if m.validating == nil {
			m.validating = map[int64]bool{}
		}
		m.status[msg.accountID] = msg.status
		delete(m.validating, msg.accountID)
		return m, nil
	case terminalSessionMsg:
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.flow.result = "Terminal session closed."
		return m, nil
	case tea.KeyMsg:
		if m.mode == "wizard" {
			return m.updateWizard(msg)
		}
		if m.mode == "flow" {
			return m.updateFlow(msg)
		}
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "tab":
			if m.view == "clients" {
				m.view = "accounts"
				m.accountFilter = ""
			} else {
				m.view = "clients"
				m.accountFilter = ""
			}
			m.selected = 0
			m.viewport.GotoTop()
			m.refresh()
			return m, m.queueVisibleValidation(false)
		case "enter":
			return m, m.selectCurrent()
		case "up", "k":
			if m.selected > 0 {
				m.selected--
				m.ensureSelectedVisible()
			}
		case "down", "j":
			if m.selected < m.count()-1 {
				m.selected++
				m.ensureSelectedVisible()
			}
		case "c":
			m.startClientFlow("add", store.Client{})
		case "a":
			m.startAccountWizard()
		case "e":
			if m.view == "clients" && len(m.clients) > 0 {
				c := m.clients[m.selected]
				m.startClientFlow("edit", c)
			}
			if m.view == "accounts" && len(m.accounts) > 0 {
				a := m.accounts[m.selected]
				m.startAccountFlow("edit", a)
			}
		case "x":
			m.startDeleteFlow()
		case "s":
			m.scanAWSFiles()
			return m, m.queueVisibleValidation(false)
		case "i":
			m.startImportFlow()
		case "d":
			m.showDoctor()
		case "p":
			m.showProfiles()
		case "g":
			m.startSkillFlow()
		case "r":
			m.status = map[int64]accountStatus{}
			m.validating = map[int64]bool{}
			m.refresh()
			return m, m.queueVisibleValidation(true)
		}
		if m.isScrollableKey(msg.String()) {
			var cmd tea.Cmd
			m.viewport, cmd = m.viewport.Update(msg)
			return m, cmd
		}
	case tea.MouseMsg:
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m model) View() string {
	content := m.renderView()
	m.viewport.Width = max(20, m.width)
	m.viewport.Height = max(5, m.height-1)
	m.viewport.SetContent(content)
	footer := faintStyle.Render("scroll: pgup/pgdown/home/end | navigate: up/down | enter select | q/esc/back")
	if m.viewport.TotalLineCount() > m.viewport.Height {
		footer = faintStyle.Render(fmt.Sprintf("scroll %d/%d | pgup/pgdown/home/end | up/down move | enter select", m.viewport.YOffset+1, m.viewport.TotalLineCount()))
	}
	return m.viewport.View() + "\n" + truncateLine(footer, max(20, m.width))
}

func (m model) renderView() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("awsctx") + "\n")
	b.WriteString(faintStyle.Render("tab switch | enter open/actions | c client | a account | e edit | x remove | s scan | i import | p profiles | d doctor | g skills | r refresh | q quit") + "\n\n")
	if m.err != nil {
		b.WriteString(errorStyle.Render(m.err.Error()) + "\n\n")
	}
	if m.message != "" {
		b.WriteString(m.message + "\n\n")
	}
	if m.mode == "wizard" {
		return m.viewWizard()
	}
	if m.mode == "flow" {
		return m.viewFlow()
	}
	if m.view == "clients" {
		b.WriteString(titleStyle.Render("Clients") + "\n")
		if len(m.clients) == 0 {
			b.WriteString(faintStyle.Render("no clients; press c to add one") + "\n")
		}
		b.WriteString(faintStyle.Render("enter opens this client's accounts") + "\n")
		for i, c := range m.clients {
			line := fmt.Sprintf("%-20s %-28s %s", c.Slug, c.Name, c.Description)
			b.WriteString(m.renderLine(i, line))
		}
	} else {
		header := "Accounts"
		if m.accountFilter != "" {
			header += " for " + m.accountFilter
		}
		b.WriteString(titleStyle.Render(header) + "\n")
		if len(m.accounts) == 0 {
			b.WriteString(faintStyle.Render("no accounts; press a to add one") + "\n")
		}
		b.WriteString(faintStyle.Render("enter opens account actions; failed accounts are shown in red") + "\n")
		for i, a := range m.accounts {
			status := m.accountStatus(a)
			marker := "?"
			if status.Pending {
				marker = "..."
			} else if status.Checked && status.OK {
				marker = "ok"
			}
			if status.Checked && !status.OK {
				marker = "fail"
			}
			line := fmt.Sprintf("%-5s %-14s %-18s %-24s %-10s %-12s %s", marker, a.ClientSlug, a.Alias, a.AWSProfile, a.AuthType, a.DefaultRegion, a.Name)
			b.WriteString(m.renderAccountLine(i, line, status))
		}
	}
	b.WriteString("\n" + faintStyle.Render("Every CLI workflow is available through guided TUI actions.") + "\n")
	return b.String()
}

func (m *model) startAccountWizard() {
	profiles, sessions, err := awsconfig.List(m.paths.AWSConfigFile, m.paths.AWSCredentialsFile)
	if err != nil {
		m.err = err
		return
	}
	m.refresh()
	m.mode = "wizard"
	m.viewport.GotoTop()
	m.message = ""
	m.err = nil
	m.wizard = accountWizard{
		step:     stepClientChoice,
		clients:  append([]store.Client(nil), m.clients...),
		accounts: append([]store.Account(nil), m.accounts...),
		profiles: profiles,
		sessions: sessions,
		authType: "sso",
	}
}

func (m *model) startClientFlow(kind string, client store.Client) {
	m.mode = "flow"
	m.viewport.GotoTop()
	m.err = nil
	m.message = ""
	title := "Create client"
	if kind == "client-edit" || kind == "edit" {
		kind = "client-edit"
		title = "Edit client"
	} else {
		kind = "client-add"
	}
	m.flow = actionFlow{
		kind:   kind,
		title:  title,
		client: client,
		values: map[string]string{
			"slug":        client.Slug,
			"name":        client.Name,
			"description": client.Description,
		},
	}
	if kind == "client-edit" {
		m.flow.step = 0
		m.setFlowInput("name", first(client.Name, client.Slug))
		return
	}
	m.setFlowInput("slug", "")
}

func (m *model) startAccountFlow(kind string, account store.Account) {
	m.mode = "flow"
	m.viewport.GotoTop()
	m.err = nil
	m.message = ""
	m.flow = actionFlow{
		kind:    "account-edit",
		title:   "Edit account metadata",
		account: account,
		values: map[string]string{
			"client":      account.ClientSlug,
			"alias":       account.Alias,
			"name":        account.Name,
			"account_id":  account.AccountID,
			"environment": account.Environment,
			"region":      account.DefaultRegion,
			"profile":     account.AWSProfile,
			"auth_type":   account.AuthType,
		},
	}
	m.setFlowInput("alias", account.Alias)
}

func (m *model) startDeleteFlow() {
	m.err = nil
	if m.view == "clients" && len(m.clients) > 0 {
		client := m.clients[m.selected]
		m.mode = "flow"
		m.viewport.GotoTop()
		m.flow = actionFlow{
			kind:    "delete-client",
			title:   "Remove client",
			client:  client,
			values:  map[string]string{},
			confirm: "Type " + client.Slug + " to remove this client and all its account metadata.",
		}
		m.setFlowInput("confirmation", "")
		return
	}
	if m.view == "accounts" && len(m.accounts) > 0 {
		account := m.accounts[m.selected]
		m.mode = "flow"
		m.viewport.GotoTop()
		m.flow = actionFlow{
			kind:    "delete-account",
			title:   "Remove account metadata",
			account: account,
			values:  map[string]string{},
			confirm: "Type " + account.Alias + " to remove this account metadata.",
		}
		m.setFlowInput("confirmation", "")
	}
}

func (m *model) startImportFlow() {
	m.mode = "flow"
	m.viewport.GotoTop()
	m.err = nil
	m.message = ""
	m.flow = actionFlow{
		kind:   "import",
		title:  "Import AWS CLI profiles",
		values: map[string]string{"client": "imported", "name": "Imported"},
	}
	m.setFlowInput("client", "imported")
}

func (m *model) startSkillFlow() {
	m.mode = "flow"
	m.viewport.GotoTop()
	m.err = nil
	m.message = ""
	m.flow = actionFlow{
		kind:     "skill",
		title:    "Generate agent instructions",
		values:   map[string]string{},
		agentAll: true,
		scope:    skill.ScopeUser,
	}
	m.setFlowChoice()
}

func (m *model) startAccountActions(account store.Account) {
	m.mode = "flow"
	m.viewport.GotoTop()
	m.err = nil
	m.message = ""
	m.flow = actionFlow{
		kind:    "account-actions",
		title:   "Account actions",
		account: account,
		values:  map[string]string{},
	}
	m.setFlowChoice()
}

func (m model) updateFlow(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.isScrollableKey(msg.String()) {
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		return m, cmd
	}
	switch msg.String() {
	case "esc":
		m.mode = ""
		return m, nil
	case "ctrl+c":
		return m, tea.Quit
	case "backspace", "b":
		m.flowBack()
		return m, nil
	case "up", "k":
		if m.flowIsChoice() && m.flow.choice > 0 {
			m.flow.choice--
			m.ensureFlowChoiceVisible()
		}
		return m, nil
	case "down", "j":
		if m.flowIsChoice() && m.flow.choice < len(m.flowChoices())-1 {
			m.flow.choice++
			m.ensureFlowChoiceVisible()
		}
		return m, nil
	case "enter":
		cmd := m.flowNext()
		if cmd != nil {
			return m, cmd
		}
		if m.mode == "" {
			return m, m.queueVisibleValidation(false)
		}
		return m, nil
	}
	if !m.flowIsChoice() {
		var cmd tea.Cmd
		m.flow.input, cmd = m.flow.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m model) viewFlow() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render(m.flow.title) + "\n")
	b.WriteString(faintStyle.Render("enter next | backspace back | esc cancel") + "\n\n")
	if m.err != nil {
		b.WriteString(errorStyle.Render(m.err.Error()) + "\n\n")
	}
	if m.message != "" {
		b.WriteString(m.message + "\n\n")
	}
	if m.flow.result != "" {
		b.WriteString(m.flow.result + "\n")
		return b.String()
	}
	b.WriteString(titleStyle.Render(m.flowTitle()) + "\n")
	if hint := m.flowHint(); hint != "" {
		b.WriteString(faintStyle.Render(hint) + "\n")
	}
	b.WriteString("\n")
	if m.flowIsChoice() {
		for i, choice := range m.flowChoices() {
			line := "  " + choice
			if i == m.flow.choice {
				line = selectedStyle.Render("> " + choice)
			}
			b.WriteString(line + "\n")
		}
		return b.String()
	}
	if m.flow.step == 99 {
		b.WriteString(m.flowSummary())
		b.WriteString("\n" + selectedStyle.Render("> Finish") + "\n")
		return b.String()
	}
	b.WriteString("> " + m.flow.input.View() + "\n")
	return b.String()
}

func (m *model) flowNext() tea.Cmd {
	m.err = nil
	switch m.flow.kind {
	case "client-add":
		m.nextClientAdd()
	case "client-edit":
		m.nextClientEdit()
	case "account-edit":
		m.nextAccountEdit()
	case "delete-client", "delete-account":
		m.nextDelete()
	case "import":
		m.nextImport()
	case "skill":
		m.nextSkill()
	case "account-actions":
		return m.nextAccountAction()
	case "exec-command":
		m.nextExecCommand()
	case "reconfigure-static":
		m.nextReconfigureStatic()
	}
	return nil
}

func (m *model) flowBack() {
	m.err = nil
	if m.flow.result != "" {
		if m.flow.kind == "account-actions" || m.flow.kind == "exec-command" || m.flow.kind == "reconfigure-static" {
			m.flow.result = ""
			m.startAccountActions(m.flow.account)
			return
		}
		m.mode = ""
		return
	}
	if m.flow.step == 99 {
		switch m.flow.kind {
		case "client-add":
			m.flow.step = 2
			m.setFlowInput("description", m.flow.values["description"])
		case "client-edit":
			m.flow.step = 1
			m.setFlowInput("description", m.flow.values["description"])
		case "account-edit":
			m.flow.step = 6
			m.setFlowChoice()
		case "import":
			m.flow.step = 1
			m.setFlowInput("name", m.flow.values["name"])
		case "skill":
			m.flow.step = 1
			m.setFlowChoice()
		case "reconfigure-static":
			m.flow.step = 2
			m.setFlowChoice()
		default:
			m.mode = ""
		}
		return
	}
	if m.flow.step <= 0 {
		if m.flow.kind == "exec-command" || m.flow.kind == "reconfigure-static" {
			m.startAccountActions(m.flow.account)
			return
		}
		m.mode = ""
		return
	}
	if m.flow.kind == "account-edit" {
		switch m.flow.step {
		case 70:
			m.flow.step = 5
			m.setFlowChoice()
			return
		case 80:
			m.flow.step = 6
			m.setFlowChoice()
			return
		}
	}
	if m.flow.kind == "reconfigure-static" && m.flow.step == 20 {
		m.flow.step = 2
		m.setFlowChoice()
		return
	}
	m.flow.step--
	switch m.flow.kind {
	case "client-add":
		keys := []string{"slug", "name", "description"}
		if m.flow.step < len(keys) {
			m.setFlowInput(keys[m.flow.step], m.flow.values[keys[m.flow.step]])
		}
	case "client-edit":
		keys := []string{"name", "description"}
		if m.flow.step < len(keys) {
			m.setFlowInput(keys[m.flow.step], m.flow.values[keys[m.flow.step]])
		}
	case "account-edit":
		keys := []string{"alias", "name", "account_id", "profile", "auth_type", "region", "environment"}
		if m.flow.step < len(keys) {
			if keys[m.flow.step] == "auth_type" || keys[m.flow.step] == "region" || keys[m.flow.step] == "environment" {
				m.setFlowChoice()
			} else {
				m.setFlowInput(keys[m.flow.step], m.flow.values[keys[m.flow.step]])
			}
		}
	case "import":
		keys := []string{"client", "name"}
		if m.flow.step < len(keys) {
			m.setFlowInput(keys[m.flow.step], m.flow.values[keys[m.flow.step]])
		}
	case "skill":
		m.setFlowChoice()
	case "account-actions":
		m.mode = ""
	case "exec-command":
		m.startAccountActions(m.flow.account)
	case "reconfigure-static":
		if m.flow.step == 0 {
			m.setFlowInput("access_key", m.flow.values["access_key"])
		} else if m.flow.step == 1 {
			m.setFlowInput("secret_key", "")
			m.flow.input.EchoMode = textinput.EchoPassword
			m.flow.input.EchoCharacter = '*'
		} else {
			m.setFlowChoice()
		}
	}
}

func (m *model) nextClientAdd() {
	keys := []string{"slug", "name", "description"}
	if m.flow.step < len(keys) {
		key := keys[m.flow.step]
		value := strings.TrimSpace(m.flow.input.Value())
		if key == "slug" {
			value = normalizeInput(value)
			if value == "" {
				m.err = fmt.Errorf("client slug is required")
				return
			}
		}
		if key == "name" && value == "" {
			value = m.flow.values["slug"]
		}
		m.flow.values[key] = value
		m.flow.step++
		if m.flow.step < len(keys) {
			m.setFlowInput(keys[m.flow.step], m.flow.values[keys[m.flow.step]])
			return
		}
		m.flow.step = 99
		return
	}
	m.finishClientAdd()
}

func (m *model) nextClientEdit() {
	keys := []string{"name", "description"}
	if m.flow.step < len(keys) {
		key := keys[m.flow.step]
		value := strings.TrimSpace(m.flow.input.Value())
		if key == "name" && value == "" {
			value = m.flow.client.Slug
		}
		m.flow.values[key] = value
		m.flow.step++
		if m.flow.step < len(keys) {
			m.setFlowInput(keys[m.flow.step], m.flow.values[keys[m.flow.step]])
			return
		}
		m.flow.step = 99
		return
	}
	m.finishClientEdit()
}

func (m *model) nextAccountEdit() {
	keys := []string{"alias", "name", "account_id", "profile", "auth_type", "region", "environment"}
	if m.flow.step < len(keys) {
		key := keys[m.flow.step]
		if key == "auth_type" {
			choices := []string{"sso", "static", "assume-role", "credential-process", "incomplete"}
			m.flow.values[key] = choices[m.flow.choice]
		} else if key == "region" {
			choices := m.flowRegionChoices()
			if m.flow.choice == len(choices)-1 {
				m.flow.step = 70
				m.setFlowInput("region", m.flow.values["region"])
				return
			}
			m.flow.values[key] = choices[m.flow.choice]
		} else if key == "environment" {
			choices := m.flowEnvironmentChoices()
			if m.flow.choice == len(choices)-1 {
				m.flow.step = 80
				m.setFlowInput("environment", m.flow.values["environment"])
				return
			}
			m.flow.values[key] = choices[m.flow.choice]
		} else {
			value := strings.TrimSpace(m.flow.input.Value())
			if key == "alias" {
				value = normalizeInput(value)
				if value == "" {
					m.err = fmt.Errorf("account alias is required")
					return
				}
			}
			if key == "profile" && value == "" {
				m.err = fmt.Errorf("profile is required")
				return
			}
			m.flow.values[key] = value
		}
		m.flow.step++
		m.prepareAccountEditStep(keys)
		return
	}
	if m.flow.step == 70 {
		value := strings.TrimSpace(m.flow.input.Value())
		if value == "" {
			m.err = fmt.Errorf("region is required")
			return
		}
		m.flow.values["region"] = value
		m.flow.step = 6
		m.setFlowChoice()
		return
	}
	if m.flow.step == 80 {
		value := normalizeInput(m.flow.input.Value())
		if value == "" {
			m.err = fmt.Errorf("environment is required")
			return
		}
		m.flow.values["environment"] = value
		m.flow.step = 99
		return
	}
	m.finishAccountEdit()
}

func (m *model) nextDelete() {
	typed := strings.TrimSpace(m.flow.input.Value())
	want := m.flow.client.Slug
	if m.flow.kind == "delete-account" {
		want = m.flow.account.Alias
	}
	if typed != want {
		m.err = fmt.Errorf("confirmation does not match %q", want)
		return
	}
	if m.flow.kind == "delete-client" {
		if err := m.store.DeleteClient(m.flow.client.Slug); err != nil {
			m.err = err
			return
		}
		m.mode = ""
		m.message = "client removed"
		m.refresh()
		return
	}
	if err := m.store.DeleteAccount(m.flow.account.ClientSlug, m.flow.account.Alias); err != nil {
		m.err = err
		return
	}
	m.mode = ""
	m.message = "account removed"
	m.refresh()
}

func (m *model) nextImport() {
	keys := []string{"client", "name"}
	if m.flow.step < len(keys) {
		key := keys[m.flow.step]
		value := strings.TrimSpace(m.flow.input.Value())
		if key == "client" {
			value = normalizeInput(value)
			if value == "" {
				m.err = fmt.Errorf("client slug is required")
				return
			}
		}
		if key == "name" && value == "" {
			value = m.flow.values["client"]
		}
		m.flow.values[key] = value
		m.flow.step++
		if m.flow.step < len(keys) {
			m.setFlowInput(keys[m.flow.step], m.flow.values[keys[m.flow.step]])
			return
		}
		m.flow.step = 99
		return
	}
	if err := m.importProfiles(m.flow.values["client"], m.flow.values["name"]); err != nil {
		m.err = err
		return
	}
	m.mode = ""
	m.message = "profiles imported"
	m.refresh()
}

func (m *model) nextSkill() {
	if m.flow.step == 0 {
		choices := append([]string{"all"}, skill.SupportedAgents()...)
		selected := choices[m.flow.choice]
		m.flow.agentAll = selected == "all"
		if m.flow.agentAll {
			m.flow.agents = nil
		} else {
			m.flow.agents = []string{selected}
		}
		m.flow.step = 1
		m.setFlowChoice()
		return
	}
	if m.flow.step == 1 {
		if m.flow.choice == 0 {
			m.flow.scope = skill.ScopeUser
		} else {
			m.flow.scope = skill.ScopeProject
		}
		m.flow.step = 99
		return
	}
	results, err := skill.Generate(skill.Options{Agents: m.flow.agents, Scope: m.flow.scope, Yes: true, Paths: m.paths})
	if err != nil {
		m.err = err
		return
	}
	var lines []string
	for _, result := range results {
		lines = append(lines, fmt.Sprintf("%s -> %s", result.Agent, result.Path))
	}
	m.flow.result = strings.Join(lines, "\n")
}

func (m *model) nextAccountAction() tea.Cmd {
	choices := m.accountActionChoices()
	if m.flow.choice >= len(choices) {
		return nil
	}
	action := choices[m.flow.choice]
	account := m.flow.account
	switch action {
	case "connect terminal session":
		cmd, err := connectedShellCommand(account)
		if err != nil {
			m.err = err
			return nil
		}
		m.flow.result = fmt.Sprintf("Opening connected shell for %s/%s.\nType exit to return to awsctx.", account.ClientSlug, account.Alias)
		return tea.ExecProcess(cmd, func(err error) tea.Msg {
			return terminalSessionMsg{err: err}
		})
	case "print shell export":
		m.flow.result = fmt.Sprintf("Run this in your current shell:\n\neval \"$(awsctx use %s %s --shell bash)\"\n\nThen verify with:\n\nawsctx current\naws sts get-caller-identity\n\nOne-off command alternative:\n\nawsctx exec %s %s -- aws sts get-caller-identity\n",
			account.ClientSlug, account.Alias, account.ClientSlug, account.Alias)
	case "validate now":
		m.status[account.ID] = validateAccount(account)
		status := m.status[account.ID]
		if status.OK {
			m.flow.result = "Account validates successfully.\n" + status.Message
		} else {
			m.flow.result = "Account failed validation.\n" + status.Message
		}
	case "login sso":
		if err := runSSOLogin(account.AWSProfile); err != nil {
			m.err = err
			return nil
		}
		m.status[account.ID] = validateAccount(account)
		m.flow.result = fmt.Sprintf("SSO login finished.\nUse connect terminal session or run:\n\neval \"$(awsctx use %s %s --shell bash)\"\n", account.ClientSlug, account.Alias)
	case "reconfigure keys":
		m.flow = actionFlow{
			kind:    "reconfigure-static",
			title:   "Reconfigure programmatic credentials",
			account: account,
			values:  map[string]string{"region": first(account.DefaultRegion, "us-east-1")},
		}
		m.setFlowInput("access_key", "")
	case "run command":
		m.flow = actionFlow{
			kind:    "exec-command",
			title:   "Run command",
			account: account,
			values:  map[string]string{},
		}
		m.setFlowInput("command", "aws sts get-caller-identity")
	case "edit metadata":
		m.startAccountFlow("edit", account)
	case "remove metadata":
		m.flow = actionFlow{
			kind:    "delete-account",
			title:   "Remove account metadata",
			account: account,
			values:  map[string]string{},
			confirm: "Type " + account.Alias + " to remove this account metadata.",
		}
		m.setFlowInput("confirmation", "")
	case "back":
		m.mode = ""
	}
	return nil
}

func (m *model) nextExecCommand() {
	command := strings.TrimSpace(m.flow.input.Value())
	if command == "" {
		m.err = fmt.Errorf("command is required")
		return
	}
	parts := strings.Fields(command)
	if len(parts) == 0 {
		m.err = fmt.Errorf("command is required")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, parts[0], parts[1:]...)
	cmd.Env = envWithAccount(m.flow.account)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		m.err = fmt.Errorf("command timed out")
		return
	}
	if err != nil {
		m.flow.result = "Command failed:\n" + strings.TrimSpace(buf.String())
		return
	}
	m.flow.result = strings.TrimSpace(buf.String())
	if m.flow.result == "" {
		m.flow.result = "Command completed with no output."
	}
}

func (m *model) nextReconfigureStatic() {
	if m.flow.step == 0 {
		value := strings.TrimSpace(m.flow.input.Value())
		if value == "" {
			m.err = fmt.Errorf("access key id is required")
			return
		}
		m.flow.values["access_key"] = value
		m.flow.step = 1
		m.setFlowInput("secret_key", "")
		m.flow.input.EchoMode = textinput.EchoPassword
		m.flow.input.EchoCharacter = '*'
		return
	}
	if m.flow.step == 1 {
		value := strings.TrimSpace(m.flow.input.Value())
		if value == "" {
			m.err = fmt.Errorf("secret access key is required")
			return
		}
		m.flow.values["secret_key"] = value
		m.flow.step = 2
		m.setFlowChoice()
		return
	}
	if m.flow.step == 2 {
		choices := m.flowRegionChoices()
		if m.flow.choice == len(choices)-1 {
			m.flow.step = 20
			m.setFlowInput("region", m.flow.values["region"])
			return
		}
		m.flow.values["region"] = choices[m.flow.choice]
		m.flow.step = 99
		return
	}
	if m.flow.step == 20 {
		value := strings.TrimSpace(m.flow.input.Value())
		if value == "" {
			m.err = fmt.Errorf("region is required")
			return
		}
		m.flow.values["region"] = value
		m.flow.step = 99
		return
	}
	backup, err := awsconfig.BackupAWSFiles(m.paths.AWSConfigFile, m.paths.AWSCredentialsFile, m.paths.BackupsAWS)
	if err != nil {
		m.err = err
		return
	}
	if err := awsconfig.UpsertSection(m.paths.AWSCredentialsFile, m.flow.account.AWSProfile, map[string]string{
		"aws_access_key_id":     m.flow.values["access_key"],
		"aws_secret_access_key": m.flow.values["secret_key"],
	}, 0o600); err != nil {
		m.err = err
		return
	}
	if err := awsconfig.UpsertSection(m.paths.AWSConfigFile, awsconfig.ConfigSectionForProfile(m.flow.account.AWSProfile), map[string]string{
		"region": m.flow.values["region"],
		"output": "json",
	}, 0o600); err != nil {
		m.err = err
		return
	}
	m.flow.account.DefaultRegion = m.flow.values["region"]
	m.status[m.flow.account.ID] = validateAccount(m.flow.account)
	m.flow.result = "Profile reconfigured. Backup: " + backup
}

func (m *model) scanAWSFiles() {
	profiles, sessions, err := awsconfig.List(m.paths.AWSConfigFile, m.paths.AWSCredentialsFile)
	if err != nil {
		m.err = err
		return
	}
	for _, profile := range profiles {
		if err := m.store.UpsertProfile(store.Profile{
			Name:         profile.Name,
			AuthType:     profile.AuthType,
			Region:       profile.Region,
			Output:       profile.Output,
			SSOSession:   profile.SSOSession,
			SSOAccountID: profile.SSOAccountID,
			SSORoleName:  profile.SSORoleName,
			Source:       profile.Source,
		}); err != nil {
			m.err = err
			return
		}
	}
	for _, session := range sessions {
		if err := m.store.UpsertSSOSession(store.SSOSession{Name: session.Name, StartURL: session.StartURL, Region: session.Region, Scopes: session.Scopes}); err != nil {
			m.err = err
			return
		}
	}
	m.message = fmt.Sprintf("scan complete: %d profiles, %d sso sessions", len(profiles), len(sessions))
	m.refresh()
}

func (m *model) importProfiles(clientSlug, clientName string) error {
	profiles, sessions, err := awsconfig.List(m.paths.AWSConfigFile, m.paths.AWSCredentialsFile)
	if err != nil {
		return err
	}
	if err := m.store.AddClient(clientSlug, first(clientName, clientSlug), "Imported AWS CLI profiles"); err != nil && !isUniqueErr(err) {
		return err
	}
	for _, session := range sessions {
		if err := m.store.UpsertSSOSession(store.SSOSession{Name: session.Name, StartURL: session.StartURL, Region: session.Region, Scopes: session.Scopes}); err != nil {
			return err
		}
	}
	imported := 0
	for _, profile := range profiles {
		if err := m.store.UpsertProfile(store.Profile{
			Name:         profile.Name,
			AuthType:     profile.AuthType,
			Region:       profile.Region,
			Output:       profile.Output,
			SSOSession:   profile.SSOSession,
			SSOAccountID: profile.SSOAccountID,
			SSORoleName:  profile.SSORoleName,
			Source:       profile.Source,
		}); err != nil {
			return err
		}
		err := m.store.AddAccount(store.Account{
			ClientSlug:    clientSlug,
			Alias:         normalizeInput(profile.Name),
			Name:          profile.Name,
			AccountID:     profile.SSOAccountID,
			DefaultRegion: profile.Region,
			AWSProfile:    profile.Name,
			AuthType:      profile.AuthType,
		})
		if err != nil {
			if isUniqueErr(err) {
				continue
			}
			return err
		}
		imported++
	}
	m.message = fmt.Sprintf("imported %d profiles into %s", imported, clientSlug)
	return nil
}

func (m *model) showDoctor() {
	var b strings.Builder
	b.WriteString("Home: " + m.paths.Home + "\n")
	b.WriteString("DB: " + m.paths.DB + "\n")
	b.WriteString("AWS config: " + m.paths.AWSConfigFile + "\n")
	b.WriteString("AWS credentials: " + m.paths.AWSCredentialsFile + "\n")
	if _, err := os.Stat(m.paths.DB); err != nil {
		b.WriteString("SQLite: " + err.Error() + "\n")
	} else {
		b.WriteString("SQLite: ok\n")
	}
	if path, err := exec.LookPath("aws"); err != nil {
		b.WriteString("AWS CLI: not found\n")
	} else {
		b.WriteString("AWS CLI: " + path + "\n")
	}
	if os.Getenv("AWS_ACCESS_KEY_ID") != "" || os.Getenv("AWS_SECRET_ACCESS_KEY") != "" || os.Getenv("AWS_SESSION_TOKEN") != "" {
		b.WriteString("Warning: credential environment variables may override profiles.\n")
	}
	m.mode = "flow"
	m.flow = actionFlow{kind: "result", title: "Doctor", result: b.String()}
}

func (m *model) showProfiles() {
	profiles, sessions, err := awsconfig.List(m.paths.AWSConfigFile, m.paths.AWSCredentialsFile)
	if err != nil {
		m.err = err
		return
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Profiles: %d | SSO sessions: %d\n\n", len(profiles), len(sessions)))
	for _, profile := range profiles {
		b.WriteString(fmt.Sprintf("%-28s %-18s %-12s %s\n", profile.Name, profile.AuthType, profile.Region, profile.Source))
	}
	if len(sessions) > 0 {
		b.WriteString("\nSSO sessions\n")
		for _, session := range sessions {
			b.WriteString(fmt.Sprintf("%-24s %-12s %s\n", session.Name, session.Region, session.StartURL))
		}
	}
	m.mode = "flow"
	m.flow = actionFlow{kind: "result", title: "Profiles", result: b.String()}
}

func (m *model) prepareAccountEditStep(keys []string) {
	if m.flow.step >= len(keys) {
		m.flow.step = 99
		return
	}
	key := keys[m.flow.step]
	if key == "auth_type" || key == "region" || key == "environment" {
		m.setFlowChoice()
		return
	}
	m.setFlowInput(key, m.flow.values[key])
}

func (m *model) setFlowInput(key, value string) {
	m.flow.input = newInput(flowPlaceholder(key), value)
	m.flow.input.Focus()
	m.flow.choice = 0
}

func (m *model) setFlowChoice() {
	m.flow.input.Blur()
	m.flow.choice = 0
}

func (m model) flowIsChoice() bool {
	if m.flow.step == 99 {
		return false
	}
	switch m.flow.kind {
	case "skill":
		return true
	case "account-actions":
		return true
	case "reconfigure-static":
		return m.flow.step == 2
	case "account-edit":
		return m.flow.step == 4 || m.flow.step == 5 || m.flow.step == 6
	default:
		return false
	}
}

func (m model) flowChoices() []string {
	switch m.flow.kind {
	case "account-actions":
		return m.accountActionChoices()
	case "skill":
		if m.flow.step == 0 {
			return append([]string{"all"}, skill.SupportedAgents()...)
		}
		return []string{"user", "project"}
	case "account-edit":
		switch m.flow.step {
		case 4:
			return []string{"sso", "static", "assume-role", "credential-process", "incomplete"}
		case 5:
			return m.flowRegionChoices()
		case 6:
			return m.flowEnvironmentChoices()
		}
	case "reconfigure-static":
		if m.flow.step == 2 {
			return m.flowRegionChoices()
		}
	}
	return nil
}

func (m model) flowTitle() string {
	switch m.flow.kind {
	case "client-add":
		return []string{"Client slug", "Client name", "Client description", "Review"}[min(m.flow.step, 3)]
	case "client-edit":
		return []string{"Client name", "Client description", "Review"}[min(m.flow.step, 2)]
	case "account-edit":
		switch m.flow.step {
		case 0:
			return "Account alias"
		case 1:
			return "Account display name"
		case 2:
			return "AWS account ID"
		case 3:
			return "AWS profile"
		case 4:
			return "Authentication type"
		case 5, 70:
			return "Default region"
		case 6, 80:
			return "Environment"
		default:
			return "Review"
		}
	case "delete-client", "delete-account":
		return "Confirm removal"
	case "import":
		return []string{"Client slug", "Client name", "Review"}[min(m.flow.step, 2)]
	case "skill":
		if m.flow.step == 0 {
			return "Agent target"
		}
		if m.flow.step == 1 {
			return "Scope"
		}
		return "Review"
	case "account-actions":
		return "Choose account action"
	case "exec-command":
		return "Command to run in this account"
	case "reconfigure-static":
		switch m.flow.step {
		case 0:
			return "Access key ID"
		case 1:
			return "Secret access key"
		case 2, 20:
			return "Default region"
		default:
			return "Review"
		}
	default:
		return "Flow"
	}
}

func (m model) flowHint() string {
	switch m.flow.kind {
	case "account-edit":
		if m.flow.step == 5 || m.flow.step == 6 {
			return "Use an existing value or choose the custom option."
		}
		if m.flow.step == 3 {
			return "This links metadata to an existing AWS CLI profile; it does not rewrite credentials."
		}
	case "delete-client":
		return m.flow.confirm
	case "delete-account":
		return m.flow.confirm
	case "skill":
		return "Existing target files are overwritten after Finish, matching --yes behavior."
	case "account-actions":
		return "Actions use the selected account context."
	case "exec-command":
		return "Example: aws sts get-caller-identity"
	case "reconfigure-static":
		if m.flow.step == 1 {
			return "The value is masked and written to ~/.aws/credentials after Finish."
		}
		return "This rewrites the selected static credentials profile with a backup first."
	}
	return ""
}

func (m model) flowSummary() string {
	switch m.flow.kind {
	case "client-add", "client-edit":
		return fmt.Sprintf("Slug:        %s\nName:        %s\nDescription: %s\n",
			first(m.flow.values["slug"], m.flow.client.Slug), m.flow.values["name"], m.flow.values["description"])
	case "account-edit":
		return fmt.Sprintf("Client:      %s\nAlias:       %s\nName:        %s\nAccount ID:  %s\nProfile:     %s\nAuth type:   %s\nRegion:      %s\nEnvironment: %s\n",
			m.flow.account.ClientSlug, m.flow.values["alias"], m.flow.values["name"], m.flow.values["account_id"],
			m.flow.values["profile"], m.flow.values["auth_type"], m.flow.values["region"], m.flow.values["environment"])
	case "import":
		return fmt.Sprintf("Import AWS profiles into client %q (%s).\n", m.flow.values["client"], m.flow.values["name"])
	case "skill":
		target := "all"
		if !m.flow.agentAll {
			target = strings.Join(m.flow.agents, ", ")
		}
		return fmt.Sprintf("Agents: %s\nScope:  %s\n", target, m.flow.scope)
	case "reconfigure-static":
		return fmt.Sprintf("Profile:    %s\nAccess key: %s\nSecret key: ********\nRegion:     %s\n",
			m.flow.account.AWSProfile, m.flow.values["access_key"], m.flow.values["region"])
	}
	return ""
}

func (m model) flowRegionChoices() []string {
	seen := map[string]bool{}
	var choices []string
	add := func(region string) {
		region = strings.TrimSpace(region)
		if region != "" && !seen[region] {
			seen[region] = true
			choices = append(choices, region)
		}
	}
	add(m.flow.values["region"])
	for _, account := range m.accounts {
		add(account.DefaultRegion)
	}
	for _, region := range []string{"us-east-1", "us-east-2", "us-west-2", "sa-east-1", "eu-west-1"} {
		add(region)
	}
	choices = append(choices, "+ custom region")
	return choices
}

func (m model) flowEnvironmentChoices() []string {
	seen := map[string]bool{}
	var choices []string
	add := func(env string) {
		env = normalizeInput(env)
		if env != "" && !seen[env] {
			seen[env] = true
			choices = append(choices, env)
		}
	}
	add(m.flow.values["environment"])
	for _, env := range []string{"prod", "staging", "dev", "sandbox", "shared"} {
		add(env)
	}
	for _, account := range m.accounts {
		add(account.Environment)
	}
	choices = append(choices, "+ custom environment")
	return choices
}

func (m model) accountActionChoices() []string {
	account := m.flow.account
	choices := []string{"connect terminal session", "print shell export", "validate now"}
	if account.AuthType == "sso" {
		choices = append(choices, "login sso")
	}
	if account.AuthType == "static" {
		choices = append(choices, "reconfigure keys")
	}
	choices = append(choices, "run command", "edit metadata", "remove metadata", "back")
	return choices
}

func (m *model) finishClientAdd() {
	err := m.store.AddClient(m.flow.values["slug"], first(m.flow.values["name"], m.flow.values["slug"]), m.flow.values["description"])
	m.finishFlow(err, "client added")
}

func (m *model) finishClientEdit() {
	err := m.store.EditClient(m.flow.client.Slug, first(m.flow.values["name"], m.flow.client.Slug), m.flow.values["description"])
	m.finishFlow(err, "client updated")
}

func (m *model) finishAccountEdit() {
	err := m.store.EditAccount(m.flow.account.ClientSlug, m.flow.account.Alias, store.Account{
		Alias:         m.flow.values["alias"],
		Name:          m.flow.values["name"],
		AccountID:     m.flow.values["account_id"],
		Environment:   m.flow.values["environment"],
		DefaultRegion: m.flow.values["region"],
		AWSProfile:    m.flow.values["profile"],
		AuthType:      m.flow.values["auth_type"],
		Favorite:      m.flow.account.Favorite,
	})
	m.finishFlow(err, "account updated")
}

func (m *model) finishFlow(err error, message string) {
	if err != nil {
		m.err = err
		return
	}
	m.mode = ""
	m.message = message
	m.status = map[int64]accountStatus{}
	m.refresh()
}

func flowPlaceholder(key string) string {
	switch key {
	case "slug":
		return "slug"
	case "name":
		return "name"
	case "description":
		return "description"
	case "alias":
		return "alias"
	case "account_id":
		return "account id"
	case "profile":
		return "AWS profile"
	case "auth_type":
		return "auth type"
	case "region":
		return "region"
	case "environment":
		return "environment"
	case "confirmation":
		return "confirmation"
	case "client":
		return "client slug"
	}
	return key
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func isUniqueErr(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique")
}

func (m model) updateWizard(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.isScrollableKey(msg.String()) {
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		return m, cmd
	}
	switch msg.String() {
	case "esc":
		m.mode = ""
		return m, nil
	case "ctrl+c":
		return m, tea.Quit
	case "backspace", "b":
		m.wizardBack()
		return m, nil
	case "up", "k":
		if m.wizardIsChoice() && m.wizard.choice > 0 {
			m.wizard.choice--
			m.ensureWizardChoiceVisible()
		}
		return m, nil
	case "down", "j":
		if m.wizardIsChoice() && m.wizard.choice < len(m.wizardChoices())-1 {
			m.wizard.choice++
			m.ensureWizardChoiceVisible()
		}
		return m, nil
	case "enter":
		return m, m.wizardNext()
	}
	if !m.wizardIsChoice() {
		var cmd tea.Cmd
		m.wizard.input, cmd = m.wizard.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m model) viewWizard() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("awsctx account wizard") + "\n")
	b.WriteString(faintStyle.Render("enter next | backspace back | esc cancel") + "\n\n")
	if m.err != nil {
		b.WriteString(errorStyle.Render(m.err.Error()) + "\n\n")
	}
	if m.message != "" {
		b.WriteString(m.message + "\n\n")
	}
	b.WriteString(titleStyle.Render(m.wizardTitle()) + "\n")
	if hint := m.wizardHint(); hint != "" {
		b.WriteString(faintStyle.Render(hint) + "\n")
	}
	b.WriteString("\n")
	if m.wizard.step == stepConfirm {
		b.WriteString(m.wizardSummary())
		b.WriteString("\n" + selectedStyle.Render("> Finish") + "\n")
		return b.String()
	}
	if m.wizardIsChoice() {
		choices := m.wizardChoices()
		for i, choice := range choices {
			line := "  " + choice
			if i == m.wizard.choice {
				line = selectedStyle.Render("> " + choice)
			}
			b.WriteString(line + "\n")
		}
		return b.String()
	}
	b.WriteString("> " + m.wizard.input.View() + "\n")
	return b.String()
}

func (m *model) wizardNext() tea.Cmd {
	m.err = nil
	w := &m.wizard
	switch w.step {
	case stepClientChoice:
		choices := m.wizardChoices()
		if len(choices) == 0 || w.choice == len(choices)-1 {
			w.createClient = true
			m.setWizardInput(stepClientSlug, "client slug", "")
			return nil
		}
		client := w.clients[w.choice]
		w.clientSlug = client.Slug
		w.clientName = client.Name
		w.createClient = false
		m.setWizardChoice(stepAuthType)
	case stepClientSlug:
		if !m.requireWizardInput("client slug is required") {
			return nil
		}
		w.clientSlug = normalizeInput(w.input.Value())
		m.setWizardInput(stepClientName, "client name", w.clientSlug)
	case stepClientName:
		w.clientName = first(strings.TrimSpace(w.input.Value()), w.clientSlug)
		m.setWizardChoice(stepAuthType)
	case stepAuthType:
		if w.choice == 0 {
			w.authType = "sso"
			m.setWizardChoice(stepSSOSessionChoice)
			return nil
		} else {
			w.authType = "static"
		}
		m.setWizardInput(stepProfileName, "new AWS profile name", suggestedProfileName(w.clientSlug, w.authType))
	case stepProfileName:
		if !m.requireWizardInput("profile name is required") {
			return nil
		}
		w.profileName = strings.TrimSpace(w.input.Value())
		if m.profileExists(w.profileName) {
			m.err = fmt.Errorf("profile %q already exists; choose a new profile name", w.profileName)
			return nil
		}
		if w.authType == "sso" {
			if w.region == "" {
				w.region = first(w.ssoRegion, "us-east-1")
			}
			m.setWizardChoice(stepRegionChoice)
			return nil
		}
		m.setWizardInput(stepStaticAccessKey, "aws access key id", "")
	case stepSSOSessionChoice:
		if len(w.sessions) > 0 && w.choice < len(w.sessions) {
			session := w.sessions[w.choice]
			w.ssoSession = session.Name
			w.ssoRegion = session.Region
			w.ssoStartURL = session.StartURL
			w.createSession = false
			return m.prepareSSOAccountSelection()
		}
		w.createSession = true
		m.setWizardInput(stepSSOSessionName, "new SSO session name", suggestedProfileName(w.clientSlug, "sso"))
	case stepSSOSessionName:
		if !m.requireWizardInput("sso session name is required") {
			return nil
		}
		w.ssoSession = strings.TrimSpace(w.input.Value())
		m.setWizardInput(stepSSOStartURL, "sso start url", "")
	case stepSSOStartURL:
		if !m.requireWizardInput("sso start url is required") {
			return nil
		}
		w.ssoStartURL = strings.TrimSpace(w.input.Value())
		m.setWizardInput(stepSSORegion, "sso region", first(w.ssoRegion, "us-east-1"))
	case stepSSORegion:
		if !m.requireWizardInput("sso region is required") {
			return nil
		}
		w.ssoRegion = strings.TrimSpace(w.input.Value())
		return m.prepareSSOAccountSelection()
	case stepSSOAccountChoice:
		if len(w.ssoAccounts) > 0 && w.choice < len(w.ssoAccounts) {
			account := w.ssoAccounts[w.choice]
			w.accountID = account.ID
			if w.accountName == "" {
				w.accountName = account.Name
			}
			w.manualAccount = false
			return m.prepareSSORoleSelection()
		}
		w.manualAccount = true
		m.setWizardInput(stepSSOAccountID, "AWS account id", w.accountID)
	case stepSSOAccountID:
		if !m.requireWizardInput("AWS account id is required") {
			return nil
		}
		w.accountID = strings.TrimSpace(w.input.Value())
		return m.prepareSSORoleSelection()
	case stepSSORoleChoice:
		if len(w.ssoRoles) > 0 && w.choice < len(w.ssoRoles) {
			w.roleName = w.ssoRoles[w.choice].Name
			w.manualRole = false
			m.setWizardInput(stepProfileName, "new AWS profile name", suggestedSSOProfileName(*w))
			return nil
		}
		w.manualRole = true
		m.setWizardInput(stepSSORoleName, "SSO role name", first(w.roleName, "AdministratorAccess"))
	case stepSSORoleName:
		if !m.requireWizardInput("SSO role name is required") {
			return nil
		}
		w.roleName = strings.TrimSpace(w.input.Value())
		m.setWizardInput(stepProfileName, "new AWS profile name", suggestedSSOProfileName(*w))
	case stepStaticAccessKey:
		if !m.requireWizardInput("access key id is required") {
			return nil
		}
		w.accessKeyID = strings.TrimSpace(w.input.Value())
		m.setWizardInput(stepStaticSecretKey, "secret access key", "")
		m.wizard.input.EchoMode = textinput.EchoPassword
		m.wizard.input.EchoCharacter = '*'
	case stepStaticSecretKey:
		if !m.requireWizardInput("secret access key is required") {
			return nil
		}
		w.secretKey = strings.TrimSpace(w.input.Value())
		if w.region == "" {
			w.region = "us-east-1"
		}
		m.setWizardChoice(stepRegionChoice)
	case stepRegionChoice:
		regions := m.regionChoices()
		if len(regions) > 0 && w.choice == len(regions)-1 {
			m.setWizardInput(stepRegionText, "default AWS region", w.region)
			return nil
		}
		if len(regions) > 0 {
			w.region = regions[w.choice]
		}
		m.prepareMetadataDefaults()
		m.setWizardInput(stepAlias, "account alias", w.alias)
	case stepRegionText:
		if !m.requireWizardInput("region is required") {
			return nil
		}
		w.region = strings.TrimSpace(w.input.Value())
		m.prepareMetadataDefaults()
		m.setWizardInput(stepAlias, "account alias", w.alias)
	case stepAlias:
		if !m.requireWizardInput("account alias is required") {
			return nil
		}
		w.alias = normalizeInput(w.input.Value())
		m.setWizardInput(stepAccountName, "account display name", first(w.accountName, w.alias))
	case stepAccountName:
		w.accountName = first(strings.TrimSpace(w.input.Value()), w.alias)
		m.setWizardChoice(stepEnvironmentChoice)
	case stepEnvironmentChoice:
		envs := m.environmentChoices()
		if len(envs) > 0 && w.choice == len(envs)-1 {
			w.customEnv = true
			m.setWizardInput(stepEnvironmentText, "environment", "")
			return nil
		}
		w.customEnv = false
		if len(envs) > 0 {
			w.environment = envs[w.choice]
		}
		w.step = stepConfirm
		w.choice = 0
	case stepEnvironmentText:
		if !m.requireWizardInput("environment is required") {
			return nil
		}
		w.environment = normalizeInput(w.input.Value())
		w.step = stepConfirm
		w.choice = 0
	case stepConfirm:
		if err := m.finishWizard(); err != nil {
			m.err = err
			return nil
		}
		m.mode = ""
		m.message = "account configured"
		m.refresh()
		return m.queueVisibleValidation(false)
	}
	return nil
}

func (m *model) wizardBack() {
	m.err = nil
	w := &m.wizard
	switch w.step {
	case stepClientChoice:
		m.mode = ""
	case stepClientSlug:
		m.setWizardChoice(stepClientChoice)
	case stepClientName:
		m.setWizardInput(stepClientSlug, "client slug", w.clientSlug)
	case stepAuthType:
		if w.createClient {
			m.setWizardInput(stepClientName, "client name", w.clientName)
		} else {
			m.setWizardChoice(stepClientChoice)
		}
	case stepProfileName:
		if w.authType == "sso" {
			if len(w.ssoRoles) > 0 && !w.manualRole {
				m.setWizardChoice(stepSSORoleChoice)
			} else {
				m.setWizardInput(stepSSORoleName, "SSO role name", w.roleName)
			}
		} else {
			m.setWizardChoice(stepAuthType)
		}
	case stepSSOSessionChoice:
		m.setWizardChoice(stepAuthType)
	case stepSSOSessionName:
		m.setWizardChoice(stepSSOSessionChoice)
	case stepSSOStartURL:
		m.setWizardInput(stepSSOSessionName, "new SSO session name", w.ssoSession)
	case stepSSORegion:
		m.setWizardInput(stepSSOStartURL, "sso start url", w.ssoStartURL)
	case stepSSOAccountChoice:
		if w.createSession {
			m.setWizardInput(stepSSORegion, "sso region", w.ssoRegion)
		} else {
			m.setWizardChoice(stepSSOSessionChoice)
		}
	case stepSSOAccountID:
		if len(w.ssoAccounts) > 0 {
			m.setWizardChoice(stepSSOAccountChoice)
		} else if w.createSession {
			m.setWizardInput(stepSSORegion, "sso region", w.ssoRegion)
		} else {
			m.setWizardChoice(stepSSOSessionChoice)
		}
	case stepSSORoleChoice:
		if w.manualAccount || len(w.ssoAccounts) == 0 {
			m.setWizardInput(stepSSOAccountID, "AWS account id", w.accountID)
		} else {
			m.setWizardChoice(stepSSOAccountChoice)
		}
	case stepSSORoleName:
		if len(w.ssoRoles) > 0 {
			m.setWizardChoice(stepSSORoleChoice)
		} else {
			m.setWizardInput(stepSSOAccountID, "AWS account id", w.accountID)
		}
	case stepStaticAccessKey:
		m.setWizardInput(stepProfileName, "new AWS profile name", w.profileName)
	case stepStaticSecretKey:
		m.setWizardInput(stepStaticAccessKey, "aws access key id", w.accessKeyID)
	case stepRegionChoice:
		if w.authType == "sso" {
			m.setWizardInput(stepProfileName, "new AWS profile name", w.profileName)
		} else {
			m.setWizardInput(stepStaticSecretKey, "secret access key", "")
			m.wizard.input.EchoMode = textinput.EchoPassword
			m.wizard.input.EchoCharacter = '*'
		}
	case stepRegionText:
		m.setWizardChoice(stepRegionChoice)
	case stepAlias:
		m.setWizardChoice(stepRegionChoice)
	case stepAccountName:
		m.setWizardInput(stepAlias, "account alias", w.alias)
	case stepEnvironmentChoice:
		m.setWizardInput(stepAccountName, "account display name", w.accountName)
	case stepEnvironmentText:
		m.setWizardChoice(stepEnvironmentChoice)
	case stepConfirm:
		if w.customEnv {
			m.setWizardInput(stepEnvironmentText, "environment", w.environment)
		} else {
			m.setWizardChoice(stepEnvironmentChoice)
		}
	}
}

func (m *model) finishWizard() error {
	w := &m.wizard
	if w.clientSlug == "" || w.alias == "" || w.profileName == "" || w.authType == "" {
		return fmt.Errorf("wizard is incomplete")
	}
	backup, err := awsconfig.BackupAWSFiles(m.paths.AWSConfigFile, m.paths.AWSCredentialsFile, m.paths.BackupsAWS)
	if err != nil {
		return err
	}
	w.backupLocation = backup
	switch w.authType {
	case "sso":
		if w.createSession {
			if err := awsconfig.UpsertSection(m.paths.AWSConfigFile, "sso-session "+w.ssoSession, map[string]string{
				"sso_start_url":           w.ssoStartURL,
				"sso_region":              w.ssoRegion,
				"sso_registration_scopes": "sso:account:access",
			}, 0o600); err != nil {
				return err
			}
		}
		if err := awsconfig.UpsertSection(m.paths.AWSConfigFile, awsconfig.ConfigSectionForProfile(w.profileName), map[string]string{
			"sso_session":    w.ssoSession,
			"sso_account_id": w.accountID,
			"sso_role_name":  w.roleName,
			"region":         w.region,
			"output":         "json",
		}, 0o600); err != nil {
			return err
		}
	case "static":
		if err := awsconfig.UpsertSection(m.paths.AWSCredentialsFile, w.profileName, map[string]string{
			"aws_access_key_id":     w.accessKeyID,
			"aws_secret_access_key": w.secretKey,
		}, 0o600); err != nil {
			return err
		}
		if err := awsconfig.UpsertSection(m.paths.AWSConfigFile, awsconfig.ConfigSectionForProfile(w.profileName), map[string]string{
			"region": w.region,
			"output": "json",
		}, 0o600); err != nil {
			return err
		}
	}
	if w.createClient {
		if err := m.store.AddClient(w.clientSlug, first(w.clientName, w.clientSlug), "Created by account wizard"); err != nil {
			return err
		}
	} else if _, err := m.store.GetClient(w.clientSlug); err != nil {
		return err
	}
	return m.store.AddAccount(store.Account{
		ClientSlug:    w.clientSlug,
		Alias:         w.alias,
		Name:          w.accountName,
		AccountID:     w.accountID,
		Environment:   w.environment,
		DefaultRegion: w.region,
		AWSProfile:    w.profileName,
		AuthType:      w.authType,
	})
}

func (m *model) setWizardChoice(step wizardStep) {
	m.wizard.step = step
	m.wizard.choice = 0
	m.wizard.input.Blur()
}

func (m *model) setWizardInput(step wizardStep, placeholder, value string) {
	m.wizard.step = step
	m.wizard.choice = 0
	m.wizard.input = newInput(placeholder, value)
	m.wizard.input.Focus()
}

func (m *model) requireWizardInput(message string) bool {
	if strings.TrimSpace(m.wizard.input.Value()) == "" {
		m.err = fmt.Errorf(message)
		return false
	}
	return true
}

func (m *model) prepareSSOAccountSelection() tea.Cmd {
	w := &m.wizard
	if w.createSession {
		if err := m.writeWizardSSOSession(); err != nil {
			m.err = err
			return nil
		}
	}
	accounts, err := listSSOAccounts(m.paths, w.ssoSession, w.ssoStartURL, w.ssoRegion)
	if err != nil {
		m.message = "Could not list SSO accounts automatically: " + err.Error()
		m.setWizardInput(stepSSOAccountID, "AWS account id", w.accountID)
		return nil
	}
	w.ssoAccounts = accounts
	w.manualAccount = false
	m.message = fmt.Sprintf("Loaded %d SSO accounts from %s.", len(accounts), w.ssoSession)
	m.setWizardChoice(stepSSOAccountChoice)
	return nil
}

func (m *model) prepareSSORoleSelection() tea.Cmd {
	w := &m.wizard
	roles, err := listSSOAccountRoles(m.paths, w.ssoSession, w.ssoStartURL, w.ssoRegion, w.accountID)
	if err != nil {
		m.message = "Could not list SSO roles automatically: " + err.Error()
		m.setWizardInput(stepSSORoleName, "SSO role name", first(w.roleName, "AdministratorAccess"))
		return nil
	}
	w.ssoRoles = roles
	w.manualRole = false
	m.message = fmt.Sprintf("Loaded %d roles for account %s.", len(roles), w.accountID)
	m.setWizardChoice(stepSSORoleChoice)
	return nil
}

func (m *model) writeWizardSSOSession() error {
	w := &m.wizard
	if w.ssoSession == "" || w.ssoStartURL == "" || w.ssoRegion == "" {
		return fmt.Errorf("sso session is incomplete")
	}
	backup, err := awsconfig.BackupAWSFiles(m.paths.AWSConfigFile, m.paths.AWSCredentialsFile, m.paths.BackupsAWS)
	if err != nil {
		return err
	}
	w.backupLocation = backup
	if err := awsconfig.UpsertSection(m.paths.AWSConfigFile, "sso-session "+w.ssoSession, map[string]string{
		"sso_start_url":           w.ssoStartURL,
		"sso_region":              w.ssoRegion,
		"sso_registration_scopes": "sso:account:access",
	}, 0o600); err != nil {
		return err
	}
	return nil
}

func (m model) wizardIsChoice() bool {
	switch m.wizard.step {
	case stepClientChoice, stepAuthType, stepSSOSessionChoice, stepSSOAccountChoice, stepSSORoleChoice, stepRegionChoice, stepEnvironmentChoice:
		return true
	default:
		return false
	}
}

func (m model) wizardChoices() []string {
	w := m.wizard
	switch w.step {
	case stepClientChoice:
		var choices []string
		for _, client := range w.clients {
			choices = append(choices, fmt.Sprintf("%s - %s", client.Slug, client.Name))
		}
		choices = append(choices, "+ create new client")
		return choices
	case stepAuthType:
		return []string{"SSO / IAM Identity Center", "Programmatic access keys"}
	case stepSSOSessionChoice:
		var choices []string
		for _, session := range w.sessions {
			label := session.Name
			if session.Region != "" {
				label += " (" + session.Region + ")"
			}
			if session.StartURL != "" {
				label += " - " + session.StartURL
			}
			choices = append(choices, label)
		}
		choices = append(choices, "+ create new SSO session")
		return choices
	case stepSSOAccountChoice:
		var choices []string
		for _, account := range w.ssoAccounts {
			label := account.ID
			if account.Name != "" {
				label += " - " + account.Name
			}
			if account.Email != "" {
				label += " (" + account.Email + ")"
			}
			choices = append(choices, label)
		}
		choices = append(choices, "+ enter account id manually")
		return choices
	case stepSSORoleChoice:
		var choices []string
		for _, role := range w.ssoRoles {
			choices = append(choices, role.Name)
		}
		choices = append(choices, "+ enter role manually")
		return choices
	case stepEnvironmentChoice:
		return m.environmentChoices()
	case stepRegionChoice:
		return m.regionChoices()
	default:
		return nil
	}
}

func (m model) wizardTitle() string {
	switch m.wizard.step {
	case stepClientChoice:
		return "Select a client"
	case stepClientSlug:
		return "Create client: slug"
	case stepClientName:
		return "Create client: display name"
	case stepAuthType:
		return "Choose authentication type"
	case stepProfileName:
		return "Name the new AWS profile"
	case stepSSOSessionChoice:
		return "Select or create SSO session"
	case stepSSOSessionName:
		return "Name the new SSO session"
	case stepSSOStartURL:
		return "Enter SSO start URL"
	case stepSSORegion:
		return "Enter SSO region"
	case stepSSOAccountChoice:
		return "Select SSO account"
	case stepSSOAccountID:
		return "Enter AWS account ID"
	case stepSSORoleChoice:
		return "Select SSO role"
	case stepSSORoleName:
		return "Enter SSO role name"
	case stepStaticAccessKey:
		return "Enter access key ID"
	case stepStaticSecretKey:
		return "Enter secret access key"
	case stepRegionChoice:
		return "Select default AWS region"
	case stepRegionText:
		return "Enter default AWS region"
	case stepAlias:
		return "Choose account alias"
	case stepAccountName:
		return "Choose account display name"
	case stepEnvironmentChoice:
		return "Select environment"
	case stepEnvironmentText:
		return "Enter environment"
	case stepConfirm:
		return "Review and finish"
	default:
		return "Account wizard"
	}
}

func (m model) wizardHint() string {
	switch m.wizard.step {
	case stepClientChoice, stepSSOSessionChoice, stepRegionChoice, stepEnvironmentChoice:
		return "Use up/down to select an existing value, or choose the create/custom option."
	case stepProfileName:
		return "New AWS accounts always create a new AWS CLI profile."
	case stepSSORegion:
		return "After this step, awsctx writes the SSO session and asks AWS CLI to list visible accounts."
	case stepSSOAccountChoice:
		return "Accounts are loaded from IAM Identity Center through the selected SSO session."
	case stepSSORoleChoice:
		return "Roles are loaded from IAM Identity Center for the selected account."
	case stepStaticSecretKey:
		return "The value is masked and will only be written to ~/.aws/credentials."
	case stepConfirm:
		return "Finish will create a backup under ~/.awsctx/backups/aws before writing AWS files."
	default:
		return ""
	}
}

func (m model) wizardSummary() string {
	w := m.wizard
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Client:      %s", w.clientSlug))
	if w.createClient {
		b.WriteString(" (new)")
	}
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("Account:     %s\n", w.alias))
	b.WriteString(fmt.Sprintf("Name:        %s\n", w.accountName))
	b.WriteString(fmt.Sprintf("Environment: %s\n", w.environment))
	b.WriteString(fmt.Sprintf("Region:      %s\n", w.region))
	b.WriteString(fmt.Sprintf("Auth type:   %s\n", w.authType))
	b.WriteString(fmt.Sprintf("Profile:     %s (new)\n", w.profileName))
	if w.authType == "sso" {
		b.WriteString(fmt.Sprintf("SSO session: %s", w.ssoSession))
		if w.createSession {
			b.WriteString(" (new)")
		}
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf("Account ID:  %s\n", w.accountID))
		b.WriteString(fmt.Sprintf("Role:        %s\n", w.roleName))
	}
	if w.authType == "static" {
		b.WriteString("Access key:  " + w.accessKeyID + "\n")
		b.WriteString("Secret key:  ********\n")
	}
	return b.String()
}

func (m *model) prepareMetadataDefaults() {
	w := &m.wizard
	if w.alias == "" {
		w.alias = normalizeInput(w.profileName)
	}
	if w.accountName == "" {
		w.accountName = w.alias
	}
	if w.environment == "" {
		w.environment = inferEnvironment(w.alias)
	}
}

func (m model) environmentChoices() []string {
	seen := map[string]bool{}
	var choices []string
	for _, env := range []string{m.wizard.environment, "prod", "staging", "dev", "sandbox", "shared"} {
		env = normalizeInput(env)
		if env != "" && !seen[env] {
			seen[env] = true
			choices = append(choices, env)
		}
	}
	for _, account := range m.wizard.accounts {
		env := normalizeInput(account.Environment)
		if env != "" && !seen[env] {
			seen[env] = true
			choices = append(choices, env)
		}
	}
	choices = append(choices, "+ custom environment")
	return choices
}

func (m model) regionChoices() []string {
	seen := map[string]bool{}
	var choices []string
	add := func(region string) {
		region = strings.TrimSpace(region)
		if region != "" && !seen[region] {
			seen[region] = true
			choices = append(choices, region)
		}
	}
	add(m.wizard.region)
	add(m.wizard.ssoRegion)
	for _, profile := range m.wizard.profiles {
		add(profile.Region)
	}
	for _, session := range m.wizard.sessions {
		add(session.Region)
	}
	for _, account := range m.wizard.accounts {
		add(account.DefaultRegion)
	}
	for _, region := range []string{"us-east-1", "us-east-2", "us-west-2", "sa-east-1", "eu-west-1"} {
		add(region)
	}
	choices = append(choices, "+ custom region")
	return choices
}

func (m model) profileExists(name string) bool {
	for _, profile := range m.wizard.profiles {
		if profile.Name == name {
			return true
		}
	}
	return false
}

func normalizeInput(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == ' ' || r == '.':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func suggestedProfileName(clientSlug, authType string) string {
	clientSlug = normalizeInput(clientSlug)
	if clientSlug == "" {
		clientSlug = "client"
	}
	authType = normalizeInput(authType)
	if authType == "" {
		authType = "aws"
	}
	return clientSlug + "-" + authType
}

func suggestedSSOProfileName(w accountWizard) string {
	parts := []string{normalizeInput(w.clientSlug)}
	account := normalizeInput(w.accountName)
	if account == "" {
		account = normalizeInput(w.accountID)
	}
	role := normalizeInput(w.roleName)
	for _, part := range []string{account, role} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	var clean []string
	for _, part := range parts {
		if part != "" {
			clean = append(clean, part)
		}
	}
	if len(clean) == 0 {
		return "aws-sso"
	}
	return strings.Join(clean, "-")
}

func inferEnvironment(alias string) string {
	alias = normalizeInput(alias)
	for _, env := range []string{"prod", "production", "staging", "stage", "dev", "development", "sandbox", "shared"} {
		if strings.Contains(alias, env) {
			switch env {
			case "production":
				return "prod"
			case "stage":
				return "staging"
			case "development":
				return "dev"
			default:
				return env
			}
		}
	}
	return "prod"
}

func (m *model) selectCurrent() tea.Cmd {
	m.err = nil
	if m.view == "clients" {
		if len(m.clients) == 0 {
			return nil
		}
		client := m.clients[m.selected]
		m.accountFilter = client.Slug
		m.view = "accounts"
		m.selected = 0
		m.viewport.GotoTop()
		m.refresh()
		return m.queueVisibleValidation(false)
	}
	if len(m.accounts) == 0 {
		return nil
	}
	account := m.accounts[m.selected]
	m.startAccountActions(account)
	return nil
}

func (m *model) refresh() {
	m.err = nil
	clients, err := m.store.ListClients()
	if err != nil {
		m.err = err
		return
	}
	accounts, err := m.store.ListAccounts(m.accountFilter)
	if err != nil {
		m.err = err
		return
	}
	m.clients = clients
	m.accounts = accounts
	if m.status == nil {
		m.status = map[int64]accountStatus{}
	}
	if m.validating == nil {
		m.validating = map[int64]bool{}
	}
	if m.selected >= m.count() {
		m.selected = max(0, m.count()-1)
	}
}

func (m *model) queueVisibleValidation(force bool) tea.Cmd {
	if m.status == nil {
		m.status = map[int64]accountStatus{}
	}
	if m.validating == nil {
		m.validating = map[int64]bool{}
	}
	var cmds []tea.Cmd
	for _, account := range m.accounts {
		if account.ID == 0 || account.AWSProfile == "" {
			continue
		}
		if !force {
			if status, ok := m.status[account.ID]; ok && (status.Checked || status.Pending) {
				continue
			}
			if m.validating[account.ID] {
				continue
			}
		}
		m.status[account.ID] = accountStatus{Pending: true, Message: "checking"}
		m.validating[account.ID] = true
		cmds = append(cmds, validateAccountCmd(account))
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

func (m model) validationCmds(force bool) tea.Cmd {
	var cmds []tea.Cmd
	for _, account := range m.accounts {
		if account.ID == 0 || account.AWSProfile == "" {
			continue
		}
		if !force {
			if status, ok := m.status[account.ID]; ok && status.Checked {
				continue
			}
		}
		cmds = append(cmds, validateAccountCmd(account))
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

func validateAccountCmd(account store.Account) tea.Cmd {
	return func() tea.Msg {
		return accountValidationMsg{accountID: account.ID, status: validateAccount(account)}
	}
}

func (m model) count() int {
	if m.view == "clients" {
		return len(m.clients)
	}
	return len(m.accounts)
}

func (m model) renderLine(i int, line string) string {
	line = truncateLine(line, max(20, m.width-4))
	if i == m.selected {
		return selectedStyle.Render("> "+line) + "\n"
	}
	return "  " + line + "\n"
}

func (m model) renderAccountLine(i int, line string, status accountStatus) string {
	line = truncateLine(line, max(20, m.width-4))
	prefix := "  "
	if i == m.selected {
		prefix = "> "
	}
	rendered := prefix + line
	if status.Checked && !status.OK {
		rendered = errorStyle.Render(rendered)
	} else if status.Checked && status.OK {
		rendered = okStyle.Render(rendered)
	} else if i == m.selected {
		rendered = selectedStyle.Render(rendered)
	}
	return rendered + "\n"
}

func (m model) isScrollableKey(key string) bool {
	switch key {
	case "pgup", "pgdown", "home", "end", "ctrl+u", "ctrl+d":
		return true
	default:
		return false
	}
}

func (m *model) ensureSelectedVisible() {
	offset := 4
	if m.err != nil {
		offset += 2
	}
	if m.message != "" {
		offset += 2
	}
	m.ensureLineVisible(offset + m.selected)
}

func (m *model) ensureFlowChoiceVisible() {
	m.ensureLineVisible(5 + m.flow.choice)
}

func (m *model) ensureWizardChoiceVisible() {
	m.ensureLineVisible(5 + m.wizard.choice)
}

func (m *model) ensureLineVisible(line int) {
	if line < 0 {
		return
	}
	if line < m.viewport.YOffset {
		m.viewport.SetYOffset(line)
		return
	}
	bottom := m.viewport.YOffset + max(1, m.viewport.Height) - 1
	if line > bottom {
		m.viewport.SetYOffset(line - max(1, m.viewport.Height) + 1)
	}
}

func truncateLine(line string, width int) string {
	if width <= 0 {
		return line
	}
	runes := []rune(line)
	if len(runes) <= width {
		return line
	}
	if width <= 1 {
		return string(runes[:width])
	}
	return string(runes[:width-1]) + "…"
}

func (m model) accountStatus(account store.Account) accountStatus {
	if status, ok := m.status[account.ID]; ok {
		return status
	}
	return accountStatus{Checked: false, OK: false, Message: "not checked"}
}

func newInput(placeholder, value string) textinput.Model {
	input := textinput.New()
	input.Placeholder = placeholder
	input.SetValue(value)
	input.CharLimit = 160
	input.Width = 80
	return input
}

func newSecretInput(placeholder, value string) textinput.Model {
	input := newInput(placeholder, value)
	input.EchoMode = textinput.EchoPassword
	input.EchoCharacter = '*'
	return input
}

func validateAccount(account store.Account) accountStatus {
	if _, err := exec.LookPath("aws"); err != nil {
		return accountStatus{Checked: true, OK: false, Message: "aws cli not found"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "aws", "sts", "get-caller-identity")
	cmd.Env = envWithAccount(account)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return accountStatus{Checked: true, OK: false, Message: "validation timeout"}
	}
	if err != nil {
		return accountStatus{Checked: true, OK: false, Message: strings.TrimSpace(buf.String())}
	}
	return accountStatus{Checked: true, OK: true, Message: strings.TrimSpace(buf.String())}
}

func listSSOAccounts(paths app.Paths, sessionName, startURL, region string) ([]ssoAccountChoice, error) {
	token, err := ensureSSOAccessToken(paths, sessionName, startURL, region)
	if err != nil {
		return nil, err
	}
	out, err := runAWSJSON(paths, "sso", "list-accounts", "--access-token", token, "--region", first(region, "us-east-1"), "--output", "json")
	if err != nil {
		return nil, err
	}
	var response struct {
		AccountList []struct {
			AccountID    string `json:"accountId"`
			AccountName  string `json:"accountName"`
			EmailAddress string `json:"emailAddress"`
		} `json:"accountList"`
	}
	if err := json.Unmarshal(out, &response); err != nil {
		return nil, err
	}
	accounts := make([]ssoAccountChoice, 0, len(response.AccountList))
	for _, account := range response.AccountList {
		if account.AccountID == "" {
			continue
		}
		accounts = append(accounts, ssoAccountChoice{ID: account.AccountID, Name: account.AccountName, Email: account.EmailAddress})
	}
	sort.Slice(accounts, func(i, j int) bool {
		if accounts[i].Name == accounts[j].Name {
			return accounts[i].ID < accounts[j].ID
		}
		return accounts[i].Name < accounts[j].Name
	})
	if len(accounts) == 0 {
		return nil, fmt.Errorf("no SSO accounts were returned")
	}
	return accounts, nil
}

func listSSOAccountRoles(paths app.Paths, sessionName, startURL, region, accountID string) ([]ssoRoleChoice, error) {
	token, err := ensureSSOAccessToken(paths, sessionName, startURL, region)
	if err != nil {
		return nil, err
	}
	out, err := runAWSJSON(paths, "sso", "list-account-roles", "--access-token", token, "--account-id", accountID, "--region", first(region, "us-east-1"), "--output", "json")
	if err != nil {
		return nil, err
	}
	var response struct {
		RoleList []struct {
			RoleName string `json:"roleName"`
		} `json:"roleList"`
	}
	if err := json.Unmarshal(out, &response); err != nil {
		return nil, err
	}
	roles := make([]ssoRoleChoice, 0, len(response.RoleList))
	for _, role := range response.RoleList {
		if role.RoleName != "" {
			roles = append(roles, ssoRoleChoice{Name: role.RoleName})
		}
	}
	sort.Slice(roles, func(i, j int) bool { return roles[i].Name < roles[j].Name })
	if len(roles) == 0 {
		return nil, fmt.Errorf("no SSO roles were returned for account %s", accountID)
	}
	return roles, nil
}

func ensureSSOAccessToken(paths app.Paths, sessionName, startURL, region string) (string, error) {
	token, err := findSSOAccessToken(startURL, region)
	if err == nil {
		return token, nil
	}
	if sessionName == "" {
		return "", err
	}
	if loginErr := runSSOLoginSession(paths, sessionName); loginErr != nil {
		return "", loginErr
	}
	return findSSOAccessToken(startURL, region)
}

func findSSOAccessToken(startURL, region string) (string, error) {
	if startURL == "" {
		return "", fmt.Errorf("sso start url is empty")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	cacheDir := filepath.Join(home, ".aws", "sso", "cache")
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC().Add(30 * time.Second)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(cacheDir, entry.Name()))
		if err != nil {
			continue
		}
		var cached struct {
			StartURL    string `json:"startUrl"`
			Region      string `json:"region"`
			AccessToken string `json:"accessToken"`
			ExpiresAt   string `json:"expiresAt"`
		}
		if err := json.Unmarshal(data, &cached); err != nil {
			continue
		}
		if cached.AccessToken == "" || cached.StartURL != startURL {
			continue
		}
		if region != "" && cached.Region != "" && cached.Region != region {
			continue
		}
		expiresAt, err := parseSSOTokenExpiry(cached.ExpiresAt)
		if err != nil || !expiresAt.After(now) {
			continue
		}
		return cached.AccessToken, nil
	}
	return "", fmt.Errorf("no valid cached SSO token found for %s", startURL)
}

func parseSSOTokenExpiry(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05UTC", "2006-01-02T15:04:05Z"} {
		parsed, err := time.Parse(layout, value)
		if err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid token expiry %q", value)
}

func runSSOLoginSession(paths app.Paths, sessionName string) error {
	cmd := exec.Command("aws", "sso", "login", "--sso-session", sessionName)
	cmd.Env = awsFileEnv(paths)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func runAWSJSON(paths app.Paths, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "aws", args...)
	cmd.Env = awsFileEnv(paths)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("aws command timed out")
		}
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return nil, fmt.Errorf(message)
	}
	return stdout.Bytes(), nil
}

func runSSOLogin(profile string) error {
	cmd := exec.Command("aws", "sso", "login", "--profile", profile)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func connectedShellCommand(account store.Account) (*exec.Cmd, error) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		if path, err := exec.LookPath("bash"); err == nil {
			shell = path
		} else if path, err := exec.LookPath("sh"); err == nil {
			shell = path
		}
	}
	if shell == "" {
		return nil, fmt.Errorf("could not resolve an interactive shell")
	}
	cmd := exec.Command(shell, "-i")
	cmd.Env = envWithAccount(account)
	return cmd, nil
}

func envWithAccount(account store.Account) []string {
	env := withoutEnv(os.Environ(),
		"AWS_PROFILE",
		"AWS_REGION",
		"AWS_DEFAULT_REGION",
		"AWS_ACCESS_KEY_ID",
		"AWS_SECRET_ACCESS_KEY",
		"AWS_SESSION_TOKEN",
		"AWS_SECURITY_TOKEN",
	)
	env = append(env, "AWS_PROFILE="+account.AWSProfile)
	if account.DefaultRegion != "" {
		env = append(env, "AWS_REGION="+account.DefaultRegion, "AWS_DEFAULT_REGION="+account.DefaultRegion)
	}
	return env
}

func awsFileEnv(paths app.Paths) []string {
	env := os.Environ()
	if paths.AWSConfigFile != "" {
		env = append(env, "AWS_CONFIG_FILE="+paths.AWSConfigFile)
	}
	if paths.AWSCredentialsFile != "" {
		env = append(env, "AWS_SHARED_CREDENTIALS_FILE="+paths.AWSCredentialsFile)
	}
	env = append(env, "AWS_PAGER=")
	return env
}

func withoutEnv(env []string, keys ...string) []string {
	prefixes := make([]string, 0, len(keys))
	for _, key := range keys {
		prefixes = append(prefixes, key+"=")
	}
	out := env[:0]
	for _, item := range env {
		keep := true
		for _, prefix := range prefixes {
			if strings.HasPrefix(item, prefix) {
				keep = false
				break
			}
		}
		if keep {
			out = append(out, item)
		}
	}
	return out
}

func first(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
