package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/alexribeiroio/aws-credentials-manager-cli/internal/app"
	"github.com/alexribeiroio/aws-credentials-manager-cli/internal/awsconfig"
	"github.com/alexribeiroio/aws-credentials-manager-cli/internal/skill"
	"github.com/alexribeiroio/aws-credentials-manager-cli/internal/store"
	"github.com/alexribeiroio/aws-credentials-manager-cli/internal/tui"
	"github.com/spf13/cobra"
)

type BuildInfo struct {
	Version string
	Commit  string
	Date    string
}

type runtime struct {
	paths app.Paths
}

func Execute(info BuildInfo) error {
	rt := &runtime{}
	var homeOverride string
	root := &cobra.Command{
		Use:   "awsctx",
		Short: "Manage AWS clients, accounts, profiles, and terminal context",
		Long:  "awsctx manages AWS profile context using the official AWS CLI files plus local metadata in ~/.awsctx/.",
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Name() == "help" {
				return nil
			}
			paths, err := app.ResolvePaths()
			if err != nil {
				return err
			}
			if homeOverride != "" {
				paths.Home = homeOverride
				paths.DB = filepath.Join(homeOverride, "awsctx.db")
				paths.Config = filepath.Join(homeOverride, "config.yaml")
				paths.BinDir = filepath.Join(homeOverride, "bin")
				paths.BackupsAWS = filepath.Join(homeOverride, "backups", "aws")
				paths.Cache = filepath.Join(homeOverride, "cache")
				paths.Logs = filepath.Join(homeOverride, "logs")
				paths.Skills = filepath.Join(homeOverride, "skills")
				paths.SkillsGenerated = filepath.Join(homeOverride, "skills", "generated")
				paths.SkillsTemplates = filepath.Join(homeOverride, "skills", "templates")
			}
			if err := paths.Ensure(); err != nil {
				return err
			}
			rt.paths = paths
			return nil
		},
	}
	root.PersistentFlags().StringVar(&homeOverride, "home", "", "override awsctx home directory (default: $AWSCTX_HOME or ~/.awsctx)")
	root.Version = fmt.Sprintf("%s (%s, %s)", info.Version, info.Commit, info.Date)

	root.AddCommand(
		newTUICommand(rt),
		newScanCommand(rt),
		newImportCommand(rt),
		newClientsCommand(rt),
		newAccountsCommand(rt),
		newProfilesCommand(rt),
		newLoginCommand(rt),
		newUseCommand(rt),
		newExecCommand(rt),
		newCurrentCommand(rt),
		newDoctorCommand(rt, info),
		newConfigureCommand(rt),
		newSkillCommand(rt),
	)
	return root.Execute()
}

func (rt *runtime) openStore() (*store.Store, error) {
	return store.Open(rt.paths.DB)
}

func newTUICommand(rt *runtime) *cobra.Command {
	return &cobra.Command{
		Use:   "tui",
		Short: "Open the interactive terminal UI",
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			return tui.Run(st, rt.paths)
		},
	}
}

func newScanCommand(rt *runtime) *cobra.Command {
	return &cobra.Command{
		Use:   "scan",
		Short: "Scan AWS CLI config and credentials files",
		RunE: func(cmd *cobra.Command, args []string) error {
			profiles, sessions, err := awsconfig.List(rt.paths.AWSConfigFile, rt.paths.AWSCredentialsFile)
			if err != nil {
				return err
			}
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			for _, p := range profiles {
				if err := st.UpsertProfile(toStoreProfile(p)); err != nil {
					return err
				}
			}
			for _, sess := range sessions {
				if err := st.UpsertSSOSession(store.SSOSession{Name: sess.Name, StartURL: sess.StartURL, Region: sess.Region, Scopes: sess.Scopes}); err != nil {
					return err
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "profiles: %d, sso sessions: %d\n", len(profiles), len(sessions))
			for _, p := range profiles {
				fmt.Fprintf(cmd.OutOrStdout(), "%-32s %-20s %-14s %s\n", p.Name, p.AuthType, p.Region, p.Source)
			}
			return nil
		},
	}
}

func newImportCommand(rt *runtime) *cobra.Command {
	var clientSlug, clientName string
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Import discovered AWS profiles as managed accounts",
		RunE: func(cmd *cobra.Command, args []string) error {
			profiles, sessions, err := awsconfig.List(rt.paths.AWSConfigFile, rt.paths.AWSCredentialsFile)
			if err != nil {
				return err
			}
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			if err := st.AddClient(clientSlug, clientName, "Imported AWS CLI profiles"); err != nil && !isUnique(err) {
				return err
			}
			for _, sess := range sessions {
				if err := st.UpsertSSOSession(store.SSOSession{Name: sess.Name, StartURL: sess.StartURL, Region: sess.Region, Scopes: sess.Scopes}); err != nil {
					return err
				}
			}
			imported := 0
			for _, p := range profiles {
				if err := st.UpsertProfile(toStoreProfile(p)); err != nil {
					return err
				}
				err := st.AddAccount(store.Account{
					ClientSlug:    clientSlug,
					Alias:         p.Name,
					Name:          p.Name,
					AccountID:     p.SSOAccountID,
					Environment:   "",
					DefaultRegion: p.Region,
					AWSProfile:    p.Name,
					AuthType:      p.AuthType,
				})
				if err != nil {
					if isUnique(err) {
						continue
					}
					return err
				}
				imported++
			}
			fmt.Fprintf(cmd.OutOrStdout(), "imported %d accounts into client %q\n", imported, clientSlug)
			return nil
		},
	}
	cmd.Flags().StringVar(&clientSlug, "client", "imported", "client slug to receive imported profiles")
	cmd.Flags().StringVar(&clientName, "client-name", "Imported", "client display name")
	return cmd
}

func newClientsCommand(rt *runtime) *cobra.Command {
	cmd := &cobra.Command{Use: "clients", Short: "Manage clients"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List clients",
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			clients, err := st.ListClients()
			if err != nil {
				return err
			}
			for _, c := range clients {
				fmt.Fprintf(cmd.OutOrStdout(), "%-20s %-28s %s\n", c.Slug, c.Name, c.Description)
			}
			return nil
		},
	})
	var addName, addDesc string
	add := &cobra.Command{
		Use:   "add <slug>",
		Short: "Add a client",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := addName
			if name == "" {
				name = args[0]
			}
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			return st.AddClient(args[0], name, addDesc)
		},
	}
	add.Flags().StringVar(&addName, "name", "", "client display name")
	add.Flags().StringVar(&addDesc, "description", "", "client description")
	cmd.AddCommand(add)
	var editName, editDesc string
	edit := &cobra.Command{
		Use:   "edit <slug>",
		Short: "Edit a client",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if editName == "" {
				return errors.New("--name is required")
			}
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			return st.EditClient(args[0], editName, editDesc)
		},
	}
	edit.Flags().StringVar(&editName, "name", "", "client display name")
	edit.Flags().StringVar(&editDesc, "description", "", "client description")
	cmd.AddCommand(edit)
	cmd.AddCommand(&cobra.Command{
		Use:   "remove <slug>",
		Short: "Remove a client and its account metadata",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			return st.DeleteClient(args[0])
		},
	})
	return cmd
}

func newAccountsCommand(rt *runtime) *cobra.Command {
	cmd := &cobra.Command{Use: "accounts", Short: "Manage AWS accounts"}
	var listClient string
	list := &cobra.Command{
		Use:   "list",
		Short: "List accounts",
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			accounts, err := st.ListAccounts(listClient)
			if err != nil {
				return err
			}
			for _, a := range accounts {
				fmt.Fprintf(cmd.OutOrStdout(), "%-16s %-20s %-28s %-12s %-14s %s\n", a.ClientSlug, a.Alias, a.AWSProfile, a.AuthType, a.DefaultRegion, a.Name)
			}
			return nil
		},
	}
	list.Flags().StringVar(&listClient, "client", "", "filter by client slug")
	cmd.AddCommand(list)

	var a store.Account
	add := &cobra.Command{
		Use:   "add",
		Short: "Add an account metadata entry",
		RunE: func(cmd *cobra.Command, args []string) error {
			if a.ClientSlug == "" || a.Alias == "" || a.AWSProfile == "" {
				return errors.New("--client, --alias, and --profile are required")
			}
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			return st.AddAccount(a)
		},
	}
	bindAccountFlags(add, &a)
	cmd.AddCommand(add)

	var editClient, editAlias string
	var e store.Account
	edit := &cobra.Command{
		Use:   "edit",
		Short: "Edit an account metadata entry",
		RunE: func(cmd *cobra.Command, args []string) error {
			if editClient == "" || editAlias == "" || e.Alias == "" || e.AWSProfile == "" {
				return errors.New("--client, --alias, --new-alias, and --profile are required")
			}
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			return st.EditAccount(editClient, editAlias, e)
		},
	}
	edit.Flags().StringVar(&editClient, "client", "", "client slug")
	edit.Flags().StringVar(&editAlias, "alias", "", "current account alias")
	edit.Flags().StringVar(&e.Alias, "new-alias", "", "new account alias")
	edit.Flags().StringVar(&e.Name, "name", "", "account display name")
	edit.Flags().StringVar(&e.AccountID, "account-id", "", "AWS account id")
	edit.Flags().StringVar(&e.Environment, "environment", "", "environment label")
	edit.Flags().StringVar(&e.DefaultRegion, "region", "", "default region")
	edit.Flags().StringVar(&e.AWSProfile, "profile", "", "AWS profile")
	edit.Flags().StringVar(&e.AuthType, "auth-type", "", "auth type")
	edit.Flags().BoolVar(&e.Favorite, "favorite", false, "mark as favorite")
	cmd.AddCommand(edit)

	cmd.AddCommand(&cobra.Command{
		Use:   "remove <client> <alias>",
		Short: "Remove an account metadata entry",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			return st.DeleteAccount(args[0], args[1])
		},
	})
	return cmd
}

func bindAccountFlags(cmd *cobra.Command, a *store.Account) {
	cmd.Flags().StringVar(&a.ClientSlug, "client", "", "client slug")
	cmd.Flags().StringVar(&a.Alias, "alias", "", "account alias")
	cmd.Flags().StringVar(&a.Name, "name", "", "account display name")
	cmd.Flags().StringVar(&a.AccountID, "account-id", "", "AWS account id")
	cmd.Flags().StringVar(&a.Environment, "environment", "", "environment label")
	cmd.Flags().StringVar(&a.DefaultRegion, "region", "", "default region")
	cmd.Flags().StringVar(&a.AWSProfile, "profile", "", "AWS profile")
	cmd.Flags().StringVar(&a.AuthType, "auth-type", "", "auth type")
	cmd.Flags().BoolVar(&a.Favorite, "favorite", false, "mark as favorite")
}

func newProfilesCommand(rt *runtime) *cobra.Command {
	cmd := &cobra.Command{Use: "profiles", Short: "Manage AWS profiles"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List scanned profiles",
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			profiles, err := st.ListProfiles()
			if err != nil {
				return err
			}
			for _, p := range profiles {
				fmt.Fprintf(cmd.OutOrStdout(), "%-32s %-20s %-14s %-16s %s\n", p.Name, p.AuthType, p.Region, p.SSOSession, p.Source)
			}
			return nil
		},
	})
	return cmd
}

func newLoginCommand(rt *runtime) *cobra.Command {
	return &cobra.Command{
		Use:   "login <client> <account>",
		Short: "Login or validate an account context",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			account, err := st.ResolveAccount(args[0], args[1])
			if err != nil {
				return err
			}
			var runErr error
			if account.AuthType == "sso" {
				runErr = runInteractive("aws", "sso", "login", "--profile", account.AWSProfile)
			} else {
				runErr = runWithAWSProfile(account, "aws", "sts", "get-caller-identity")
			}
			_ = st.RecordUsage(account.ID, "login", runErr == nil, errString(runErr))
			return runErr
		},
	}
}

func newUseCommand(rt *runtime) *cobra.Command {
	var shell string
	cmd := &cobra.Command{
		Use:   "use <client> <account>",
		Short: "Print shell exports for an account context",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			account, err := st.ResolveAccount(args[0], args[1])
			if err != nil {
				return err
			}
			fmt.Fprint(cmd.OutOrStdout(), renderExports(account, shell))
			_ = st.RecordUsage(account.ID, "use", true, "")
			return nil
		},
	}
	cmd.Flags().StringVar(&shell, "shell", "bash", "shell format: bash, zsh, fish, powershell")
	return cmd
}

func newExecCommand(rt *runtime) *cobra.Command {
	return &cobra.Command{
		Use:                "exec <client> <account> -- <command...>",
		Short:              "Run a command with an AWS account context",
		Args:               cobra.MinimumNArgs(3),
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := rt.openStore()
			if err != nil {
				return err
			}
			defer st.Close()
			account, err := st.ResolveAccount(args[0], args[1])
			if err != nil {
				return err
			}
			commandArgs := args[2:]
			if len(commandArgs) > 0 && commandArgs[0] == "--" {
				commandArgs = commandArgs[1:]
			}
			if len(commandArgs) == 0 {
				return errors.New("missing command after --")
			}
			runErr := runWithAWSProfile(account, commandArgs[0], commandArgs[1:]...)
			_ = st.RecordUsage(account.ID, "exec", runErr == nil, errString(runErr))
			return runErr
		},
	}
}

func newCurrentCommand(rt *runtime) *cobra.Command {
	return &cobra.Command{
		Use:   "current",
		Short: "Show current AWS environment context",
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "AWS_PROFILE=%s\n", os.Getenv("AWS_PROFILE"))
			fmt.Fprintf(out, "AWS_REGION=%s\n", first(os.Getenv("AWS_REGION"), os.Getenv("AWS_DEFAULT_REGION")))
			awsPath, err := exec.LookPath("aws")
			if err != nil {
				fmt.Fprintln(out, "aws cli: not found")
				return nil
			}
			fmt.Fprintf(out, "aws cli: %s\n", awsPath)
			var buf bytes.Buffer
			c := exec.Command("aws", "sts", "get-caller-identity")
			c.Stdout = &buf
			c.Stderr = &buf
			if err := c.Run(); err != nil {
				fmt.Fprintf(out, "identity: unavailable (%s)\n", strings.TrimSpace(buf.String()))
				return nil
			}
			fmt.Fprintf(out, "identity:\n%s", buf.String())
			return nil
		},
	}
}

func newDoctorCommand(rt *runtime, info BuildInfo) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose awsctx and AWS CLI setup",
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "awsctx: %s (%s, %s)\n", info.Version, info.Commit, info.Date)
			fmt.Fprintf(out, "home: %s\n", rt.paths.Home)
			fmt.Fprintf(out, "db: %s\n", rt.paths.DB)
			fmt.Fprintf(out, "aws config: %s\n", rt.paths.AWSConfigFile)
			fmt.Fprintf(out, "aws credentials: %s\n", rt.paths.AWSCredentialsFile)
			if _, err := os.Stat(rt.paths.DB); err != nil {
				fmt.Fprintf(out, "sqlite: %s\n", err)
			} else {
				fmt.Fprintln(out, "sqlite: ok")
			}
			if path, err := exec.LookPath("aws"); err == nil {
				fmt.Fprintf(out, "aws cli: %s\n", path)
			} else {
				fmt.Fprintf(out, "aws cli: not found (%s)\n", err)
			}
			if os.Getenv("AWS_ACCESS_KEY_ID") != "" || os.Getenv("AWS_SECRET_ACCESS_KEY") != "" || os.Getenv("AWS_SESSION_TOKEN") != "" {
				fmt.Fprintln(out, "warning: credential environment variables are set and may override profile credentials")
			}
			return nil
		},
	}
}

func newConfigureCommand(rt *runtime) *cobra.Command {
	cmd := &cobra.Command{Use: "configure", Short: "Write AWS CLI profile configuration with backups"}
	var profile, region, output, accessKey, secretKey, sessionToken string
	var yes bool
	keys := &cobra.Command{
		Use:   "keys",
		Short: "Create or update a programmatic credentials profile",
		RunE: func(cmd *cobra.Command, args []string) error {
			if profile == "" || accessKey == "" || secretKey == "" {
				return errors.New("--profile, --access-key-id, and --secret-access-key are required")
			}
			if !yes {
				return errors.New("refusing to write credentials without --yes")
			}
			backup, err := awsconfig.BackupAWSFiles(rt.paths.AWSConfigFile, rt.paths.AWSCredentialsFile, rt.paths.BackupsAWS)
			if err != nil {
				return err
			}
			creds := map[string]string{
				"aws_access_key_id":     accessKey,
				"aws_secret_access_key": secretKey,
				"aws_session_token":     sessionToken,
			}
			if err := awsconfig.UpsertSection(rt.paths.AWSCredentialsFile, profile, creds, 0o600); err != nil {
				return err
			}
			if region != "" || output != "" {
				if err := awsconfig.UpsertSection(rt.paths.AWSConfigFile, awsconfig.ConfigSectionForProfile(profile), map[string]string{"region": region, "output": output}, 0o600); err != nil {
					return err
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "profile %q written; backup: %s\n", profile, backup)
			return nil
		},
	}
	keys.Flags().StringVar(&profile, "profile", "", "AWS profile name")
	keys.Flags().StringVar(&region, "region", "", "default region")
	keys.Flags().StringVar(&output, "output", "json", "default output")
	keys.Flags().StringVar(&accessKey, "access-key-id", "", "AWS access key id")
	keys.Flags().StringVar(&secretKey, "secret-access-key", "", "AWS secret access key")
	keys.Flags().StringVar(&sessionToken, "session-token", "", "AWS session token")
	keys.Flags().BoolVar(&yes, "yes", false, "confirm writing credentials")
	cmd.AddCommand(keys)

	var ssoSession, startURL, ssoRegion, scopes, accountID, roleName string
	sso := &cobra.Command{
		Use:   "sso",
		Short: "Create or update an SSO profile",
		RunE: func(cmd *cobra.Command, args []string) error {
			if profile == "" || ssoSession == "" || accountID == "" || roleName == "" || ssoRegion == "" {
				return errors.New("--profile, --sso-session, --sso-region, --account-id, and --role-name are required")
			}
			if !yes {
				return errors.New("refusing to write AWS config without --yes")
			}
			backup, err := awsconfig.BackupAWSFiles(rt.paths.AWSConfigFile, rt.paths.AWSCredentialsFile, rt.paths.BackupsAWS)
			if err != nil {
				return err
			}
			if startURL != "" {
				if err := awsconfig.UpsertSection(rt.paths.AWSConfigFile, "sso-session "+ssoSession, map[string]string{
					"sso_start_url":           startURL,
					"sso_region":              ssoRegion,
					"sso_registration_scopes": first(scopes, "sso:account:access"),
				}, 0o600); err != nil {
					return err
				}
			}
			if err := awsconfig.UpsertSection(rt.paths.AWSConfigFile, awsconfig.ConfigSectionForProfile(profile), map[string]string{
				"sso_session":    ssoSession,
				"sso_account_id": accountID,
				"sso_role_name":  roleName,
				"region":         region,
				"output":         output,
			}, 0o600); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "sso profile %q written; backup: %s\n", profile, backup)
			return nil
		},
	}
	sso.Flags().StringVar(&profile, "profile", "", "AWS profile name")
	sso.Flags().StringVar(&ssoSession, "sso-session", "", "SSO session name")
	sso.Flags().StringVar(&startURL, "sso-start-url", "", "SSO start URL")
	sso.Flags().StringVar(&ssoRegion, "sso-region", "", "SSO region")
	sso.Flags().StringVar(&scopes, "scopes", "sso:account:access", "SSO registration scopes")
	sso.Flags().StringVar(&accountID, "account-id", "", "AWS account id")
	sso.Flags().StringVar(&roleName, "role-name", "", "SSO role name")
	sso.Flags().StringVar(&region, "region", "", "default region")
	sso.Flags().StringVar(&output, "output", "json", "default output")
	sso.Flags().BoolVar(&yes, "yes", false, "confirm writing config")
	cmd.AddCommand(sso)
	return cmd
}

func newSkillCommand(rt *runtime) *cobra.Command {
	cmd := &cobra.Command{Use: "skill", Short: "Generate agent instructions"}
	var agents []string
	var scope string
	var dryRun, printPath, yes bool
	generate := &cobra.Command{
		Use:   "generate",
		Short: "Generate awsctx instructions for agent tools",
		RunE: func(cmd *cobra.Command, args []string) error {
			results, err := skill.Generate(skill.Options{
				Agents:    agents,
				Scope:     scope,
				Yes:       yes,
				DryRun:    dryRun,
				PrintPath: printPath,
				Paths:     rt.paths,
			})
			if err != nil {
				return err
			}
			for _, result := range results {
				status := "written"
				if result.Skipped {
					status = "planned"
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%-14s %-8s %s\n", result.Agent, status, result.Path)
			}
			return nil
		},
	}
	generate.Flags().StringArrayVar(&agents, "agent", nil, "agent target; repeatable. If omitted, generates all supported agents")
	generate.Flags().StringVar(&scope, "scope", "user", "target scope: user or project")
	generate.Flags().BoolVar(&dryRun, "dry-run", false, "show planned writes without writing files")
	generate.Flags().BoolVar(&printPath, "print-path", false, "print target paths without writing files")
	generate.Flags().BoolVar(&yes, "yes", false, "overwrite existing files")
	cmd.AddCommand(generate)
	return cmd
}

func toStoreProfile(p awsconfig.Profile) store.Profile {
	return store.Profile{
		Name:         p.Name,
		AuthType:     p.AuthType,
		Region:       p.Region,
		Output:       p.Output,
		SSOSession:   p.SSOSession,
		SSOAccountID: p.SSOAccountID,
		SSORoleName:  p.SSORoleName,
		Source:       p.Source,
	}
}

func renderExports(account store.Account, shell string) string {
	region := account.DefaultRegion
	switch shell {
	case "fish":
		return fmt.Sprintf("set -gx AWS_PROFILE %q;\n%s", account.AWSProfile, renderFishRegion(region))
	case "powershell", "pwsh":
		return fmt.Sprintf("$env:AWS_PROFILE = %q\n%s", account.AWSProfile, renderPowerShellRegion(region))
	case "bash", "zsh", "sh":
		fallthrough
	default:
		if region == "" {
			return fmt.Sprintf("export AWS_PROFILE=%q\n", account.AWSProfile)
		}
		return fmt.Sprintf("export AWS_PROFILE=%q\nexport AWS_REGION=%q\nexport AWS_DEFAULT_REGION=%q\n", account.AWSProfile, region, region)
	}
}

func renderFishRegion(region string) string {
	if region == "" {
		return ""
	}
	return fmt.Sprintf("set -gx AWS_REGION %q;\nset -gx AWS_DEFAULT_REGION %q;\n", region, region)
}

func renderPowerShellRegion(region string) string {
	if region == "" {
		return ""
	}
	return fmt.Sprintf("$env:AWS_REGION = %q\n$env:AWS_DEFAULT_REGION = %q\n", region, region)
}

func runInteractive(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Stdin = os.Stdin
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	return c.Run()
}

func runWithAWSProfile(account store.Account, name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Stdin = os.Stdin
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	c.Env = envWithAccount(account)
	return c.Run()
}

func envWithAccount(account store.Account) []string {
	env := os.Environ()
	env = withoutEnv(env, "AWS_PROFILE", "AWS_REGION", "AWS_DEFAULT_REGION")
	env = append(env, "AWS_PROFILE="+account.AWSProfile)
	if account.DefaultRegion != "" {
		env = append(env, "AWS_REGION="+account.DefaultRegion, "AWS_DEFAULT_REGION="+account.DefaultRegion)
	}
	return env
}

func withoutEnv(env []string, keys ...string) []string {
	keySet := map[string]bool{}
	for _, key := range keys {
		keySet[key+"="] = true
	}
	out := env[:0]
	for _, item := range env {
		keep := true
		for prefix := range keySet {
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

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func first(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func isUnique(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "unique")
}
