package store

import (
	"path/filepath"
	"testing"
)

func TestClientAccountCRUD(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "awsctx.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.AddClient("acme", "ACME", "test"); err != nil {
		t.Fatal(err)
	}
	if err := st.AddAccount(Account{ClientSlug: "acme", Alias: "prod", AWSProfile: "acme-prod", AuthType: "sso", DefaultRegion: "us-east-1"}); err != nil {
		t.Fatal(err)
	}
	account, err := st.ResolveAccount("acme", "prod")
	if err != nil {
		t.Fatal(err)
	}
	if account.AWSProfile != "acme-prod" || account.AuthType != "sso" {
		t.Fatalf("account = %#v", account)
	}
	if err := st.DeleteAccount("acme", "prod"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteClient("acme"); err != nil {
		t.Fatal(err)
	}
}
