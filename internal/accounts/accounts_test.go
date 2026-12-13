package accounts

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func manager(t *testing.T) *Manager {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("DPAPI requires Windows")
	}
	return New(t.TempDir(), t.TempDir())
}
func auth(email, account, token string) []byte {
	claims, _ := json.Marshal(map[string]string{"email": email, "sub": "user-" + email})
	b, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "unknown_field": "retained", "tokens": map[string]string{"id_token": "h." + base64.RawURLEncoding.EncodeToString(claims) + ".s", "account_id": account, "access_token": token, "refresh_token": "refresh-" + token}})
	return append(b, '\n')
}
func mustWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
func accountByName(t *testing.T, m *Manager, name string) Account {
	t.Helper()
	list, err := m.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list.Accounts {
		if a.Name == name {
			return a
		}
	}
	t.Fatal("account not found", name)
	return Account{}
}

func TestBulkImportEncryptedAndMetadataOnly(t *testing.T) {
	m := manager(t)
	a := auth("one@example.test", "acc-one", "SECRET_ACCESS_ONE")
	results, err := m.Import([]ImportFile{{"one.json", a}, {"duplicate.json", a}, {"broken.json", []byte(`{"password":"PRIVATE_INVALID"}`)}, {"key.json", []byte(`{"OPENAI_API_KEY":"SECRET_KEY_TWO"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 4 || results[0].Status != "imported" || results[1].Status != "skipped" || results[2].Status != "failed" || results[3].Status != "imported" {
		t.Fatalf("results %+v", results)
	}
	if _, err = os.Stat(m.path()); !os.IsNotExist(err) {
		t.Fatal("import modified active auth")
	}
	sealed, _ := os.ReadFile(m.vaultPath())
	if bytes.Contains(sealed, []byte("SECRET_ACCESS_ONE")) || bytes.Contains(sealed, []byte("SECRET_KEY_TWO")) || bytes.Contains(sealed, []byte("one@example.test")) {
		t.Fatal("vault contains plaintext")
	}
	list, err := New(m.home, m.data).List()
	if err != nil || len(list.Accounts) != 2 {
		t.Fatal(list, err)
	}
	if results[0].ID != list.Accounts[0].ID || results[1].ID != results[0].ID || results[2].ID != "" || results[3].ID != list.Accounts[1].ID {
		t.Fatalf("import results must identify their saved accounts: %+v", results)
	}
	public, _ := json.Marshal(map[string]any{"list": list, "import": results})
	if bytes.Contains(public, []byte("SECRET_")) || bytes.Contains(public, []byte("refresh_token")) {
		t.Fatal("metadata leaks credentials")
	}
	var tokenForm any
	if json.Unmarshal(sealed, &tokenForm) == nil {
		t.Fatal("vault is plain JSON")
	}
}

func TestSwitchPreservesRefreshedCredentialsAndUndoAcrossRestart(t *testing.T) {
	m := manager(t)
	a := auth("a@example.test", "account-a", "OLD_A")
	b := auth("b@example.test", "account-b", "SECRET_B")
	if _, err := m.Import([]ImportFile{{"Alpha.json", a}, {"Beta.json", b}}); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, m.path(), a)
	alpha := accountByName(t, m, "Alpha")
	beta := accountByName(t, m, "Beta")
	refreshed := auth("a@example.test", "account-a", "FRESH_A")
	mustWrite(t, m.path(), refreshed)
	if err := m.Switch(alpha.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(m.path())
	if !bytes.Equal(got, refreshed) {
		t.Fatal("same-account switch rolled back fresh tokens")
	}
	if err := m.Switch(beta.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(m.path())
	if !bytes.Equal(got, b) {
		t.Fatal("switch failed or changed original bytes")
	}
	fresh := New(m.home, m.data)
	if err := fresh.Undo(); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(m.path())
	if !bytes.Equal(got, refreshed) {
		t.Fatal("undo did not restore refreshed credentials")
	}
	if err := fresh.Rename(alpha.ID, "Personal"); err != nil {
		t.Fatal(err)
	}
	if !accountByName(t, fresh, "Personal").Current {
		t.Fatal("current badge missing")
	}
	if err := fresh.Delete(alpha.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(m.path())
	if !bytes.Equal(got, refreshed) {
		t.Fatal("delete touched active auth")
	}
}

func TestCorruptFilesFailClosedAndUndoIsHomeScoped(t *testing.T) {
	m := manager(t)
	key := []byte(`{"OPENAI_API_KEY":"SECRET_KEY"}`)
	m.Import([]ImportFile{{"key.json", key}})
	account := accountByName(t, m, "key")
	invalid := []byte("incomplete{")
	mustWrite(t, m.path(), invalid)
	if err := m.Switch(account.ID); err == nil {
		t.Fatal("overwrote unreadable auth")
	}
	got, _ := os.ReadFile(m.path())
	if !bytes.Equal(got, invalid) {
		t.Fatal("invalid auth changed")
	}
	os.Remove(m.path())
	if err := m.Switch(account.ID); err != nil {
		t.Fatal(err)
	}
	other := New(t.TempDir(), m.data)
	if err := other.Undo(); err == nil {
		t.Fatal("restored another home's backup")
	}
	if err := m.Undo(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.path()); !os.IsNotExist(err) {
		t.Fatal("undo did not restore missing-file state")
	}
	corrupt := []byte("corrupt vault")
	mustWrite(t, m.vaultPath(), corrupt)
	if err := m.SaveCurrent(); err == nil {
		t.Fatal("ignored corrupt vault")
	}
	got, _ = os.ReadFile(m.vaultPath())
	if !bytes.Equal(got, corrupt) {
		t.Fatal("overwrote corrupt vault")
	}
}

func TestFileLockAndSymlinkProtection(t *testing.T) {
	m := manager(t)
	path := filepath.Join(m.data, "accounts.lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unlock, err := lockFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.List(); err == nil {
		t.Fatal("did not honor another manager lock")
	}
	unlock()
	target := filepath.Join(t.TempDir(), "target.json")
	mustWrite(t, target, []byte(`{"OPENAI_API_KEY":"key"}`))
	if err = os.Symlink(target, m.path()); err != nil {
		t.Skip("symlink privilege unavailable")
	}
	if err = m.SaveCurrent(); err == nil {
		t.Fatal("followed auth symlink")
	}
}
