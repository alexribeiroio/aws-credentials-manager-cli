package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

type Client struct {
	ID          int64
	Slug        string
	Name        string
	Description string
	CreatedAt   string
	UpdatedAt   string
}

type Account struct {
	ID            int64
	ClientID      int64
	ClientSlug    string
	Alias         string
	Name          string
	AccountID     string
	Environment   string
	DefaultRegion string
	AWSProfile    string
	AuthType      string
	Favorite      bool
	CreatedAt     string
	UpdatedAt     string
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

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
PRAGMA foreign_keys = ON;
CREATE TABLE IF NOT EXISTS clients (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  slug TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS aws_accounts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  client_id INTEGER NOT NULL REFERENCES clients(id) ON DELETE CASCADE,
  alias TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  account_id TEXT NOT NULL DEFAULT '',
  environment TEXT NOT NULL DEFAULT '',
  default_region TEXT NOT NULL DEFAULT '',
  aws_profile TEXT NOT NULL,
  auth_type TEXT NOT NULL DEFAULT '',
  favorite INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(client_id, alias)
);
CREATE TABLE IF NOT EXISTS aws_profiles (
  name TEXT PRIMARY KEY,
  auth_type TEXT NOT NULL,
  region TEXT NOT NULL DEFAULT '',
  output TEXT NOT NULL DEFAULT '',
  sso_session TEXT NOT NULL DEFAULT '',
  sso_account_id TEXT NOT NULL DEFAULT '',
  sso_role_name TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sso_sessions (
  name TEXT PRIMARY KEY,
  start_url TEXT NOT NULL DEFAULT '',
  region TEXT NOT NULL DEFAULT '',
  scopes TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS account_tags (
  account_id INTEGER NOT NULL REFERENCES aws_accounts(id) ON DELETE CASCADE,
  tag TEXT NOT NULL,
  PRIMARY KEY(account_id, tag)
);
CREATE TABLE IF NOT EXISTS usage_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account_id INTEGER REFERENCES aws_accounts(id) ON DELETE SET NULL,
  action TEXT NOT NULL,
  success INTEGER NOT NULL,
  message TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
`)
	return err
}

func (s *Store) AddClient(slug, name, description string) error {
	now := now()
	_, err := s.db.Exec(`INSERT INTO clients(slug,name,description,created_at,updated_at) VALUES(?,?,?,?,?)`,
		normalize(slug), name, description, now, now)
	return err
}

func (s *Store) EditClient(slug, name, description string) error {
	now := now()
	res, err := s.db.Exec(`UPDATE clients SET name=?, description=?, updated_at=? WHERE slug=?`,
		name, description, now, normalize(slug))
	if err != nil {
		return err
	}
	return requireAffected(res, "client not found")
}

func (s *Store) DeleteClient(slug string) error {
	res, err := s.db.Exec(`DELETE FROM clients WHERE slug=?`, normalize(slug))
	if err != nil {
		return err
	}
	return requireAffected(res, "client not found")
}

func (s *Store) ListClients() ([]Client, error) {
	rows, err := s.db.Query(`SELECT id,slug,name,description,created_at,updated_at FROM clients ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Client
	for rows.Next() {
		var c Client
		if err := rows.Scan(&c.ID, &c.Slug, &c.Name, &c.Description, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetClient(slug string) (Client, error) {
	var c Client
	err := s.db.QueryRow(`SELECT id,slug,name,description,created_at,updated_at FROM clients WHERE slug=?`, normalize(slug)).
		Scan(&c.ID, &c.Slug, &c.Name, &c.Description, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Client{}, fmt.Errorf("client %q not found", slug)
	}
	return c, err
}

func (s *Store) AddAccount(a Account) error {
	client, err := s.GetClient(a.ClientSlug)
	if err != nil {
		return err
	}
	now := now()
	_, err = s.db.Exec(`INSERT INTO aws_accounts(client_id,alias,name,account_id,environment,default_region,aws_profile,auth_type,favorite,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		client.ID, normalize(a.Alias), a.Name, a.AccountID, a.Environment, a.DefaultRegion, a.AWSProfile, a.AuthType, boolInt(a.Favorite), now, now)
	return err
}

func (s *Store) EditAccount(clientSlug, alias string, a Account) error {
	client, err := s.GetClient(clientSlug)
	if err != nil {
		return err
	}
	now := now()
	res, err := s.db.Exec(`UPDATE aws_accounts SET alias=?, name=?, account_id=?, environment=?, default_region=?, aws_profile=?, auth_type=?, favorite=?, updated_at=? WHERE client_id=? AND alias=?`,
		normalize(a.Alias), a.Name, a.AccountID, a.Environment, a.DefaultRegion, a.AWSProfile, a.AuthType, boolInt(a.Favorite), now, client.ID, normalize(alias))
	if err != nil {
		return err
	}
	return requireAffected(res, "account not found")
}

func (s *Store) DeleteAccount(clientSlug, alias string) error {
	client, err := s.GetClient(clientSlug)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM aws_accounts WHERE client_id=? AND alias=?`, client.ID, normalize(alias))
	if err != nil {
		return err
	}
	return requireAffected(res, "account not found")
}

func (s *Store) ListAccounts(clientSlug string) ([]Account, error) {
	query := `SELECT a.id,a.client_id,c.slug,a.alias,a.name,a.account_id,a.environment,a.default_region,a.aws_profile,a.auth_type,a.favorite,a.created_at,a.updated_at
FROM aws_accounts a JOIN clients c ON c.id=a.client_id`
	var args []any
	if clientSlug != "" {
		query += ` WHERE c.slug=?`
		args = append(args, normalize(clientSlug))
	}
	query += ` ORDER BY c.slug,a.favorite DESC,a.alias`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		var a Account
		var favorite int
		if err := rows.Scan(&a.ID, &a.ClientID, &a.ClientSlug, &a.Alias, &a.Name, &a.AccountID, &a.Environment, &a.DefaultRegion, &a.AWSProfile, &a.AuthType, &favorite, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		a.Favorite = favorite == 1
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) ResolveAccount(clientSlug, alias string) (Account, error) {
	client, err := s.GetClient(clientSlug)
	if err != nil {
		return Account{}, err
	}
	var a Account
	var favorite int
	err = s.db.QueryRow(`SELECT a.id,a.client_id,c.slug,a.alias,a.name,a.account_id,a.environment,a.default_region,a.aws_profile,a.auth_type,a.favorite,a.created_at,a.updated_at
FROM aws_accounts a JOIN clients c ON c.id=a.client_id
WHERE a.client_id=? AND a.alias=?`, client.ID, normalize(alias)).
		Scan(&a.ID, &a.ClientID, &a.ClientSlug, &a.Alias, &a.Name, &a.AccountID, &a.Environment, &a.DefaultRegion, &a.AWSProfile, &a.AuthType, &favorite, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, fmt.Errorf("account %q/%q not found", clientSlug, alias)
	}
	a.Favorite = favorite == 1
	return a, err
}

func (s *Store) UpsertProfile(p Profile) error {
	_, err := s.db.Exec(`INSERT INTO aws_profiles(name,auth_type,region,output,sso_session,sso_account_id,sso_role_name,source,updated_at)
VALUES(?,?,?,?,?,?,?,?,?)
ON CONFLICT(name) DO UPDATE SET auth_type=excluded.auth_type, region=excluded.region, output=excluded.output, sso_session=excluded.sso_session, sso_account_id=excluded.sso_account_id, sso_role_name=excluded.sso_role_name, source=excluded.source, updated_at=excluded.updated_at`,
		p.Name, p.AuthType, p.Region, p.Output, p.SSOSession, p.SSOAccountID, p.SSORoleName, p.Source, now())
	return err
}

func (s *Store) ListProfiles() ([]Profile, error) {
	rows, err := s.db.Query(`SELECT name,auth_type,region,output,sso_session,sso_account_id,sso_role_name,source FROM aws_profiles ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Profile
	for rows.Next() {
		var p Profile
		if err := rows.Scan(&p.Name, &p.AuthType, &p.Region, &p.Output, &p.SSOSession, &p.SSOAccountID, &p.SSORoleName, &p.Source); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) UpsertSSOSession(sess SSOSession) error {
	_, err := s.db.Exec(`INSERT INTO sso_sessions(name,start_url,region,scopes,updated_at) VALUES(?,?,?,?,?)
ON CONFLICT(name) DO UPDATE SET start_url=excluded.start_url, region=excluded.region, scopes=excluded.scopes, updated_at=excluded.updated_at`,
		sess.Name, sess.StartURL, sess.Region, sess.Scopes, now())
	return err
}

func (s *Store) RecordUsage(accountID int64, action string, success bool, message string) error {
	var id any
	if accountID > 0 {
		id = accountID
	}
	_, err := s.db.Exec(`INSERT INTO usage_events(account_id,action,success,message,created_at) VALUES(?,?,?,?,?)`,
		id, action, boolInt(success), message, now())
	return err
}

func requireAffected(res sql.Result, msg string) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New(msg)
	}
	return nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func normalize(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func now() string {
	return time.Now().UTC().Format(time.RFC3339)
}
