package awsconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListProfilesAndSSOSessions(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config")
	credentials := filepath.Join(dir, "credentials")
	if err := os.WriteFile(config, []byte(`
[default]
region = us-east-1

[profile acme-prod]
sso_session = acme
sso_account_id = 123456789012
sso_role_name = AdministratorAccess
region = us-east-1

[sso-session acme]
sso_start_url = https://example.awsapps.com/start
sso_region = us-east-1
sso_registration_scopes = sso:account:access
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credentials, []byte(`
[legacy]
aws_access_key_id = AKIATEST
aws_secret_access_key = secret
`), 0o600); err != nil {
		t.Fatal(err)
	}

	profiles, sessions, err := List(config, credentials)
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 3 {
		t.Fatalf("profiles len = %d", len(profiles))
	}
	byName := map[string]Profile{}
	for _, profile := range profiles {
		byName[profile.Name] = profile
	}
	if byName["acme-prod"].AuthType != "sso" {
		t.Fatalf("acme-prod auth = %q", byName["acme-prod"].AuthType)
	}
	if byName["legacy"].AuthType != "static" {
		t.Fatalf("legacy auth = %q", byName["legacy"].AuthType)
	}
	if len(sessions) != 1 || sessions[0].Name != "acme" {
		t.Fatalf("sessions = %#v", sessions)
	}
}

func TestUpsertSectionPreservesOtherSections(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config")
	if err := os.WriteFile(path, []byte("[profile old]\nregion = us-east-1\n\n[profile keep]\noutput = json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpsertSection(path, "profile old", map[string]string{"region": "sa-east-1", "output": "json"}, 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !containsAll(text, "[profile old]", "region = sa-east-1", "[profile keep]", "output = json") {
		t.Fatalf("unexpected config:\n%s", text)
	}
}

func TestUpsertSectionPreservesExistingKeysInSection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config")
	if err := os.WriteFile(path, []byte("[profile role]\nrole_arn = arn:aws:iam::123456789012:role/Admin\nsource_profile = base\nregion = us-east-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpsertSection(path, "profile role", map[string]string{"region": "sa-east-1", "output": "json"}, 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !containsAll(text, "role_arn = arn:aws:iam::123456789012:role/Admin", "source_profile = base", "region = sa-east-1", "output = json") {
		t.Fatalf("unexpected config:\n%s", text)
	}
}

func TestBackupAWSFilesCreatesUniqueDirectories(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config")
	credentials := filepath.Join(dir, "credentials")
	backupRoot := filepath.Join(dir, "backups")
	if err := os.WriteFile(config, []byte("[default]\nregion = us-east-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credentials, []byte("[default]\naws_access_key_id = AKIA\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := BackupAWSFiles(config, credentials, backupRoot)
	if err != nil {
		t.Fatal(err)
	}
	second, err := BackupAWSFiles(config, credentials, backupRoot)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatalf("backup directories are equal: %s", first)
	}
}

func containsAll(text string, parts ...string) bool {
	for _, part := range parts {
		if !strings.Contains(text, part) {
			return false
		}
	}
	return true
}
