package skill

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/alexribeiroio/aws-credentials-manager-cli/internal/app"
)

const (
	ScopeUser    = "user"
	ScopeProject = "project"
)

var supportedAgents = []string{
	"agents",
	"codex",
	"claude-code",
	"opencode",
	"kiro",
	"gemini",
	"antigravity",
}

type Options struct {
	Agents    []string
	Scope     string
	Project   string
	Yes       bool
	DryRun    bool
	PrintPath bool
	Paths     app.Paths
}

type Result struct {
	Agent   string
	Path    string
	Written bool
	Skipped bool
}

func SupportedAgents() []string {
	out := append([]string(nil), supportedAgents...)
	sort.Strings(out)
	return out
}

func Generate(opts Options) ([]Result, error) {
	scope := opts.Scope
	if scope == "" {
		scope = ScopeUser
	}
	if scope != ScopeUser && scope != ScopeProject {
		return nil, fmt.Errorf("invalid scope %q", scope)
	}
	agents := opts.Agents
	if len(agents) == 0 {
		agents = supportedAgents
	}
	seen := map[string]bool{}
	var results []Result
	for _, rawAgent := range agents {
		agent := strings.ToLower(strings.TrimSpace(rawAgent))
		if !isSupported(agent) {
			return nil, fmt.Errorf("unsupported agent %q", rawAgent)
		}
		if seen[agent] {
			continue
		}
		seen[agent] = true
		path, err := ResolvePath(agent, scope, opts.Project)
		if err != nil {
			return nil, err
		}
		result := Result{Agent: agent, Path: path}
		if opts.DryRun || opts.PrintPath {
			result.Skipped = true
			results = append(results, result)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		if _, err := os.Stat(path); err == nil && !opts.Yes {
			return nil, fmt.Errorf("%s exists; rerun with --yes to overwrite", path)
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		content := Content(agent)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			return nil, err
		}
		result.Written = true
		results = append(results, result)

		if opts.Paths.SkillsGenerated != "" {
			_ = os.MkdirAll(opts.Paths.SkillsGenerated, 0o700)
			record := filepath.Join(opts.Paths.SkillsGenerated, agent+"-"+time.Now().Format("20060102T150405")+".md")
			_ = os.WriteFile(record, []byte("path: "+path+"\n\n"+content), 0o600)
		}
	}
	return results, nil
}

func ResolvePath(agent, scope, project string) (string, error) {
	if scope == "" {
		scope = ScopeUser
	}
	if project == "" {
		var err error
		project, err = os.Getwd()
		if err != nil {
			return "", err
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if scope == ScopeProject {
		switch agent {
		case "agents":
			return filepath.Join(project, ".agents", "awsctx", "SKILL.md"), nil
		case "codex":
			return filepath.Join(project, ".codex", "skills", "awsctx", "SKILL.md"), nil
		case "claude-code":
			return filepath.Join(project, ".claude", "skills", "awsctx", "SKILL.md"), nil
		case "opencode":
			return filepath.Join(project, ".opencode", "skills", "awsctx.md"), nil
		case "kiro":
			return filepath.Join(project, ".kiro", "steering", "awsctx.md"), nil
		case "gemini":
			return filepath.Join(project, "GEMINI.md"), nil
		case "antigravity":
			return filepath.Join(project, ".antigravity", "rules", "awsctx.md"), nil
		}
	}
	switch agent {
	case "agents":
		return filepath.Join(home, ".agents", "awsctx", "SKILL.md"), nil
	case "codex":
		return filepath.Join(home, ".codex", "skills", "awsctx", "SKILL.md"), nil
	case "claude-code":
		return filepath.Join(home, ".claude", "skills", "awsctx", "SKILL.md"), nil
	case "opencode":
		return filepath.Join(home, ".config", "opencode", "skills", "awsctx.md"), nil
	case "kiro":
		return filepath.Join(home, ".kiro", "steering", "awsctx.md"), nil
	case "gemini":
		return filepath.Join(home, ".gemini", "GEMINI.md"), nil
	case "antigravity":
		return filepath.Join(home, ".antigravity", "rules", "awsctx.md"), nil
	}
	return "", fmt.Errorf("unsupported agent %q", agent)
}

func Content(agent string) string {
	title := "AWSCTX Agent Instructions"
	if agent == "agents" || agent == "codex" || agent == "claude-code" {
		title = "awsctx"
	}
	return fmt.Sprintf(`# %s

Use the local `+"`awsctx`"+` CLI to discover and execute AWS work under the correct account context.

## Safe Defaults

- Prefer `+"`awsctx exec <client> <account> -- <command>`"+` for automation.
- Use `+"`awsctx current`"+` before AWS work when the active context matters.
- Use `+"`awsctx accounts list`"+` or `+"`awsctx profiles list`"+` to discover available contexts.
- Use `+"`awsctx login <client> <account>`"+` when SSO credentials are expired.
- Do not print, persist, or summarize AWS secrets.
- Ask for explicit human confirmation before configuring credentials, deleting accounts, or overwriting profiles.

## Common Commands

`+"```bash"+`
awsctx current
awsctx clients list
awsctx accounts list
awsctx profiles list
awsctx login <client> <account>
awsctx exec <client> <account> -- aws sts get-caller-identity
`+"```"+`

## Notes

`+"`awsctx`"+` stores metadata under `+"`~/.awsctx/`"+` and leaves AWS credentials in the standard AWS CLI files.
`, title)
}

func isSupported(agent string) bool {
	for _, supported := range supportedAgents {
		if agent == supported {
			return true
		}
	}
	return false
}
