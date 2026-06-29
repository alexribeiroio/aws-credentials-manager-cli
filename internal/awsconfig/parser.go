package awsconfig

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Section struct {
	Name string
	Keys map[string]string
}

type Profile struct {
	Name         string
	AuthType     string
	Region       string
	Output       string
	SSOSession   string
	SSOAccountID string
	SSORoleName  string
	Source       string
}

type SSOSession struct {
	Name     string
	StartURL string
	Region   string
	Scopes   string
}

func ParseFile(path string) ([]Section, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var sections []Section
	var current *Section
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.Contains(line, "]") {
			name := strings.TrimSpace(line[1:strings.Index(line, "]")])
			sections = append(sections, Section{Name: name, Keys: map[string]string{}})
			current = &sections[len(sections)-1]
			continue
		}
		if current == nil {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			key, val, ok = strings.Cut(line, ":")
		}
		if ok {
			current.Keys[strings.TrimSpace(key)] = strings.TrimSpace(val)
		}
	}
	return sections, scanner.Err()
}

func List(configPath, credentialsPath string) ([]Profile, []SSOSession, error) {
	configSections, err := ParseFile(configPath)
	if err != nil {
		return nil, nil, err
	}
	credentialSections, err := ParseFile(credentialsPath)
	if err != nil {
		return nil, nil, err
	}
	profiles := map[string]Profile{}
	var sessions []SSOSession

	for _, section := range configSections {
		if strings.HasPrefix(section.Name, "sso-session ") {
			name := strings.TrimSpace(strings.TrimPrefix(section.Name, "sso-session "))
			sessions = append(sessions, SSOSession{
				Name:     name,
				StartURL: section.Keys["sso_start_url"],
				Region:   section.Keys["sso_region"],
				Scopes:   section.Keys["sso_registration_scopes"],
			})
			continue
		}
		name, ok := normalizeProfileSection(section.Name, true)
		if !ok {
			continue
		}
		p := profiles[name]
		p.Name = name
		p.Source = addSource(p.Source, "config")
		p.Region = firstNonEmpty(p.Region, section.Keys["region"])
		p.Output = firstNonEmpty(p.Output, section.Keys["output"])
		p.SSOSession = firstNonEmpty(p.SSOSession, section.Keys["sso_session"])
		p.SSOAccountID = firstNonEmpty(p.SSOAccountID, section.Keys["sso_account_id"])
		p.SSORoleName = firstNonEmpty(p.SSORoleName, section.Keys["sso_role_name"])
		p.AuthType = classify(section.Keys, nil)
		profiles[name] = p
	}

	for _, section := range credentialSections {
		name, ok := normalizeProfileSection(section.Name, false)
		if !ok {
			continue
		}
		p := profiles[name]
		p.Name = name
		p.Source = addSource(p.Source, "credentials")
		if section.Keys["aws_access_key_id"] != "" {
			p.AuthType = "static"
		}
		if p.AuthType == "" {
			p.AuthType = classify(nil, section.Keys)
		}
		profiles[name] = p
	}

	out := make([]Profile, 0, len(profiles))
	for _, p := range profiles {
		if p.AuthType == "" {
			p.AuthType = "incomplete"
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].Name < sessions[j].Name })
	return out, sessions, nil
}

func normalizeProfileSection(section string, config bool) (string, bool) {
	if section == "default" {
		return "default", true
	}
	if config {
		if strings.HasPrefix(section, "profile ") {
			return strings.TrimSpace(strings.TrimPrefix(section, "profile ")), true
		}
		return "", false
	}
	if strings.HasPrefix(section, "profile ") || strings.HasPrefix(section, "sso-session ") {
		return "", false
	}
	return section, true
}

func classify(configKeys, credentialKeys map[string]string) string {
	if configKeys != nil {
		if configKeys["sso_session"] != "" || configKeys["sso_start_url"] != "" {
			return "sso"
		}
		if configKeys["role_arn"] != "" {
			return "assume-role"
		}
		if configKeys["credential_process"] != "" {
			return "credential-process"
		}
	}
	if credentialKeys != nil && credentialKeys["aws_access_key_id"] != "" {
		return "static"
	}
	return "incomplete"
}

func BackupAWSFiles(configPath, credentialsPath, backupRoot string) (string, error) {
	stamp := time.Now().Format("2006-01-02T150405.000000000")
	dstDir := filepath.Join(backupRoot, stamp)
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return "", err
	}
	for _, item := range []struct {
		src  string
		name string
	}{
		{configPath, "config"},
		{credentialsPath, "credentials"},
	} {
		if err := copyIfExists(item.src, filepath.Join(dstDir, item.name)); err != nil {
			return "", err
		}
	}
	return dstDir, nil
}

func UpsertSection(path, section string, values map[string]string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		data = nil
	} else if err != nil {
		return err
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	start, end := -1, len(lines)
	header := "[" + section + "]"
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.Contains(trimmed, "]") {
			if start >= 0 {
				end = i
				break
			}
			if trimmed == header {
				start = i
			}
		}
	}
	merged := map[string]string{}
	if start >= 0 {
		for key, value := range sectionValues(lines[start+1 : end]) {
			merged[key] = value
		}
	}
	for key, value := range values {
		merged[key] = value
	}
	newSection := renderSection(section, merged)
	var out []string
	if start >= 0 {
		out = append(out, lines[:start]...)
		out = append(out, newSection...)
		out = append(out, lines[end:]...)
	} else {
		out = append(out, lines...)
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, newSection...)
	}
	content := strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n"
	return os.WriteFile(path, []byte(content), mode)
}

func ConfigSectionForProfile(profile string) string {
	if profile == "default" {
		return "default"
	}
	return "profile " + profile
}

func renderSection(section string, values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key, val := range values {
		if val != "" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	out := []string{"[" + section + "]"}
	for _, key := range keys {
		out = append(out, fmt.Sprintf("%s = %s", key, values[key]))
	}
	return out
}

func sectionValues(lines []string) map[string]string {
	values := map[string]string{}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		key, val, ok := strings.Cut(trimmed, "=")
		if !ok {
			key, val, ok = strings.Cut(trimmed, ":")
		}
		if ok {
			values[strings.TrimSpace(key)] = strings.TrimSpace(val)
		}
	}
	return values
}

func copyIfExists(src, dst string) error {
	data, err := os.ReadFile(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o600)
}

func addSource(current, next string) string {
	if current == "" {
		return next
	}
	if strings.Contains(current, next) {
		return current
	}
	return current + "," + next
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
