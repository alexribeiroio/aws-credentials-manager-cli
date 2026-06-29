package app

import (
	"errors"
	"os"
	"path/filepath"
)

const EnvHome = "AWSCTX_HOME"

type Paths struct {
	Home               string
	DB                 string
	Config             string
	BinDir             string
	BackupsAWS         string
	Cache              string
	Logs               string
	Skills             string
	SkillsGenerated    string
	SkillsTemplates    string
	AWSConfigFile      string
	AWSCredentialsFile string
}

func ResolvePaths() (Paths, error) {
	home := os.Getenv(EnvHome)
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return Paths{}, err
		}
		home = filepath.Join(userHome, ".awsctx")
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}
	awsConfig := os.Getenv("AWS_CONFIG_FILE")
	if awsConfig == "" {
		awsConfig = filepath.Join(userHome, ".aws", "config")
	}
	awsCredentials := os.Getenv("AWS_SHARED_CREDENTIALS_FILE")
	if awsCredentials == "" {
		awsCredentials = filepath.Join(userHome, ".aws", "credentials")
	}
	return Paths{
		Home:               home,
		DB:                 filepath.Join(home, "awsctx.db"),
		Config:             filepath.Join(home, "config.yaml"),
		BinDir:             filepath.Join(home, "bin"),
		BackupsAWS:         filepath.Join(home, "backups", "aws"),
		Cache:              filepath.Join(home, "cache"),
		Logs:               filepath.Join(home, "logs"),
		Skills:             filepath.Join(home, "skills"),
		SkillsGenerated:    filepath.Join(home, "skills", "generated"),
		SkillsTemplates:    filepath.Join(home, "skills", "templates"),
		AWSConfigFile:      awsConfig,
		AWSCredentialsFile: awsCredentials,
	}, nil
}

func (p Paths) Ensure() error {
	if p.Home == "" {
		return errors.New("awsctx home path is empty")
	}
	for _, dir := range []string{
		p.Home,
		p.BinDir,
		p.BackupsAWS,
		p.Cache,
		p.Logs,
		p.Skills,
		p.SkillsGenerated,
		p.SkillsTemplates,
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	if _, err := os.Stat(p.Config); errors.Is(err, os.ErrNotExist) {
		data := []byte("home: " + p.Home + "\n")
		if err := os.WriteFile(p.Config, data, 0o600); err != nil {
			return err
		}
	}
	return nil
}
