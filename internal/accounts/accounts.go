// Package accounts manages local auth.json snapshots. Credentials never appear
// in public account metadata and are sealed with the current Windows user's DPAPI.
package accounts

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const MaxAuthSize = 1 << 20

var errAccountLocked = errors.New("另一个窗口正在管理账号，请稍后重试")

type Account struct {
	ID               string     `json:"id"`
	Name             string     `json:"name"`
	Email            string     `json:"email,omitempty"`
	Kind             string     `json:"kind"`
	Plan             string     `json:"plan,omitempty"`
	Added            time.Time  `json:"added"`
	Updated          time.Time  `json:"updated"`
	Current          bool       `json:"current"`
	TokenExpiresAt   *time.Time `json:"token_expires_at,omitempty"`
	TokenRefreshedAt *time.Time `json:"token_refreshed_at,omitempty"`
	SubscriptionAt   *time.Time `json:"subscription_until,omitempty"`
	Usage            *Usage     `json:"usage,omitempty"`
}
type Listing struct {
	Accounts []Account `json:"accounts"`
	Current  *Account  `json:"current"`
	Warning  string    `json:"warning,omitempty"`
	AuthPath string    `json:"auth_path"`
	Backups  int       `json:"backups"`
}
type saved struct {
	Account
	Identity string `json:"identity"`
	Auth     []byte `json:"auth"`
}
type snapshot struct {
	At      time.Time `json:"at"`
	Home    string    `json:"home"`
	Auth    []byte    `json:"auth"`
	Missing bool      `json:"missing,omitempty"`
}
type vault struct {
	Version  int        `json:"version"`
	Accounts []saved    `json:"accounts"`
	Backups  []snapshot `json:"backups"`
}
type Manager struct {
	mu                 sync.Mutex
	home, data         string
	client             *http.Client
	usageURL, tokenURL string
}
type ImportFile struct {
	Name string
	Data []byte
}
type ImportResult struct {
	Name   string `json:"name"`
	ID     string `json:"id,omitempty"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

func New(home, data string) *Manager {
	return &Manager{home: home, data: data,
		client:   &http.Client{Transport: usageTransport(), Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		usageURL: "https://chatgpt.com/backend-api/wham/usage", tokenURL: "https://auth.openai.com/oauth/token"}
}
func (m *Manager) path() string      { return filepath.Join(m.home, "auth.json") }
func (m *Manager) vaultPath() string { return filepath.Join(m.data, "accounts.vault") }

func (m *Manager) locked(work func(*vault) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.MkdirAll(m.data, 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(m.data, "accounts.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	unlock, err := lockFile(file)
	if err != nil {
		return err
	}
	defer unlock()
	v := vault{Version: 1, Accounts: []saved{}, Backups: []snapshot{}}
	b, err := readRegular(m.vaultPath(), 64<<20)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		plain, err := unprotect(b)
		if err != nil {
			return err
		}
		if json.Unmarshal(plain, &v) != nil || v.Version != 1 {
			return errors.New("账号库损坏或版本不兼容，未执行写入")
		}
	}
	return work(&v)
}

func readRegular(path string, limit int64) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("账号文件必须是普通文件，不能是链接")
	}
	if fi.Size() > limit {
		return nil, errors.New("账号文件过大")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("账号文件过大")
	}
	return b, err
}

func atomicWrite(path string, data []byte) error {
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return errors.New("目标文件不是普通文件，未执行写入")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".codex-account-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err = file.Chmod(0600); err != nil {
		return err
	}
	if _, err = file.Write(data); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
func (m *Manager) save(v *vault) error {
	plain, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(plain) > 48<<20 {
		return errors.New("账号库已达容量限制，未执行写入")
	}
	sealed, err := protect(plain)
	if err != nil {
		return err
	}
	return atomicWrite(m.vaultPath(), sealed)
}

// JWT claims are unverified display hints only. Imported auth bytes, including
// unknown fields, are preserved verbatim on import. Network access is confined
// to an explicit usage refresh, never to parsing or listing accounts.
func claims(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}
func text(value any) string { s, _ := value.(string); return s }
func parse(data []byte) (saved, error) {
	var out saved
	if len(data) > MaxAuthSize || !utf8.Valid(data) {
		return out, errors.New("文件过大或不是 UTF-8 JSON")
	}
	var auth struct {
		Mode        string `json:"auth_mode"`
		Key         string `json:"OPENAI_API_KEY"`
		LastRefresh any    `json:"last_refresh"`
		Tokens      *struct {
			Access  string `json:"access_token"`
			Refresh string `json:"refresh_token"`
			ID      string `json:"id_token"`
			Account string `json:"account_id"`
		} `json:"tokens"`
	}
	if json.Unmarshal(data, &auth) != nil || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return out, errors.New("不是有效的 auth.json 对象")
	}
	identity := ""
	if auth.Mode == "apikey" || ((auth.Tokens == nil || auth.Tokens.Access == "") && auth.Key != "") {
		if strings.TrimSpace(auth.Key) == "" {
			return out, errors.New("缺少 OPENAI_API_KEY")
		}
		out.Kind = "API Key"
		identity = "key:" + auth.Key
	} else {
		if auth.Tokens == nil || strings.TrimSpace(auth.Tokens.Access) == "" {
			return out, errors.New("缺少 tokens.access_token 或 OPENAI_API_KEY")
		}
		out.Kind = "ChatGPT"
		out.TokenExpiresAt = metadataTime(claims(auth.Tokens.Access)["exp"])
		out.TokenRefreshedAt = metadataTime(auth.LastRefresh)
		c := claims(auth.Tokens.ID)
		if len(c) == 0 {
			c = claims(auth.Tokens.Access)
		}
		out.Email = text(c["email"])
		details, _ := c["https://api.openai.com/auth"].(map[string]any)
		out.Plan = text(details["chatgpt_plan_type"])
		out.SubscriptionAt = metadataTime(details["chatgpt_subscription_active_until"])
		account := auth.Tokens.Account
		if account == "" {
			account = text(details["chatgpt_account_id"])
		}
		user := text(c["sub"])
		if user == "" {
			user = out.Email
		}
		if account != "" || user != "" {
			identity = "chatgpt:" + account + ":" + user
		} else {
			identity = "token:" + auth.Tokens.Access
		}
	}
	hash := sha256.Sum256([]byte(identity))
	out.Identity = hex.EncodeToString(hash[:])
	out.Auth = append([]byte{}, data...)
	return out, nil
}
func defaultName(a saved, filename string) string {
	name := strings.TrimSuffix(filepath.Base(strings.ReplaceAll(filename, "\\", "/")), filepath.Ext(filename))
	if name != "" && name != "auth" {
		return name
	}
	if a.Email != "" {
		return a.Email
	}
	return a.Kind + " 账号"
}
func upsert(v *vault, a saved, name string) (int, string, error) {
	for i := range v.Accounts {
		if v.Accounts[i].Identity == a.Identity {
			if bytes.Equal(v.Accounts[i].Auth, a.Auth) {
				return i, "skipped", nil
			}
			a.ID = v.Accounts[i].ID
			a.Name = v.Accounts[i].Name
			a.Added = v.Accounts[i].Added
			a.Usage = v.Accounts[i].Usage
			a.Updated = time.Now().UTC()
			v.Accounts[i] = a
			return i, "updated", nil
		}
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return 0, "", err
	}
	a.ID = hex.EncodeToString(b)
	a.Name = name
	a.Added = time.Now().UTC()
	a.Updated = a.Added
	v.Accounts = append(v.Accounts, a)
	return len(v.Accounts) - 1, "imported", nil
}

func (m *Manager) List() (Listing, error) {
	out := Listing{Accounts: []Account{}, AuthPath: m.path()}
	err := m.locked(func(v *vault) error {
		currentData, err := readRegular(m.path(), MaxAuthSize)
		identity := ""
		if err == nil {
			current, e := parse(currentData)
			if e != nil {
				out.Warning = "当前 auth.json 无效，切换前请检查文件"
			} else {
				identity = current.Identity
				current.Name = defaultName(current, "auth.json")
				out.Current = &current.Account
			}
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			out.Warning = "无法读取当前 auth.json，切换前请检查权限或文件"
		}
		for _, a := range v.Accounts {
			// Older vaults have no timestamp fields. Derive them without a migration
			// or network request, using Codex's newest credentials when active.
			if parsed, e := parse(a.Auth); e == nil {
				copyTokenTimes(&a.Account, parsed.Account)
			}
			a.Current = a.Identity == identity
			if a.Current && out.Current != nil {
				copyTokenTimes(&a.Account, *out.Current)
			}
			out.Accounts = append(out.Accounts, a.Account)
			if a.Current {
				copy := a.Account
				out.Current = &copy
			}
		}
		for _, backup := range v.Backups {
			if backup.Home == m.home {
				out.Backups++
			}
		}
		return nil
	})
	return out, err
}
func (m *Manager) Import(files []ImportFile) ([]ImportResult, error) {
	results := []ImportResult{}
	err := m.locked(func(v *vault) error {
		for _, file := range files {
			result := ImportResult{Name: file.Name, Status: "failed"}
			a, err := parse(file.Data)
			if err != nil {
				result.Error = err.Error()
			} else {
				var index int
				index, result.Status, err = upsert(v, a, defaultName(a, file.Name))
				if err != nil {
					return err
				}
				result.ID = v.Accounts[index].ID
			}
			results = append(results, result)
		}
		return m.save(v)
	})
	return results, err
}
func (m *Manager) SaveCurrent() error {
	return m.locked(func(v *vault) error {
		data, err := readRegular(m.path(), MaxAuthSize)
		if err != nil {
			return errors.New("无法读取当前 auth.json")
		}
		a, err := parse(data)
		if err != nil {
			return err
		}
		if _, _, err = upsert(v, a, defaultName(a, "auth.json")); err != nil {
			return err
		}
		return m.save(v)
	})
}
func (m *Manager) Rename(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 80 {
		return errors.New("账号名称需要 1–80 个字符")
	}
	return m.locked(func(v *vault) error {
		for i := range v.Accounts {
			if v.Accounts[i].ID == id {
				v.Accounts[i].Name = name
				return m.save(v)
			}
		}
		return errors.New("账号不存在，请刷新")
	})
}
func (m *Manager) Delete(id string) error {
	return m.locked(func(v *vault) error {
		for i := range v.Accounts {
			if v.Accounts[i].ID == id {
				v.Accounts = append(v.Accounts[:i], v.Accounts[i+1:]...)
				return m.save(v)
			}
		}
		return errors.New("账号不存在，请刷新")
	})
}

func (m *Manager) Switch(id string) error {
	return m.locked(func(v *vault) error {
		var target []byte
		for _, a := range v.Accounts {
			if a.ID == id {
				target = a.Auth
				break
			}
		}
		if target == nil {
			return errors.New("账号不存在，请刷新")
		}
		return m.activate(v, target, false)
	})
}
func (m *Manager) Undo() error {
	return m.locked(func(v *vault) error {
		for i := len(v.Backups) - 1; i >= 0; i-- {
			b := v.Backups[i]
			if b.Home == m.home {
				return m.activate(v, b.Auth, b.Missing)
			}
		}
		return errors.New("没有可恢复的切换备份")
	})
}
func (m *Manager) activate(v *vault, target []byte, remove bool) error {
	current, err := readRegular(m.path(), MaxAuthSize)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return errors.New("无法读取当前 auth.json，未切换")
	}
	var currentIdentity string
	if !missing {
		a, e := parse(current)
		if e != nil {
			return errors.New("当前 auth.json 无效，未覆盖原文件")
		}
		currentIdentity = a.Identity
		if _, _, err = upsert(v, a, defaultName(a, "auth.json")); err != nil {
			return err
		}
	}
	if !remove {
		a, e := parse(target)
		if e != nil {
			return errors.New("保存的账号凭据无效，未切换")
		}
		// A running Codex may have refreshed this same account since import.
		if a.Identity == currentIdentity {
			return m.save(v)
		}
	}
	v.Backups = append(v.Backups, snapshot{At: time.Now().UTC(), Home: m.home, Auth: current, Missing: missing})
	if err = m.save(v); err != nil {
		return err
	}
	latest, e := readRegular(m.path(), MaxAuthSize)
	if (!missing && e != nil) || (missing && !errors.Is(e, os.ErrNotExist)) || !bytes.Equal(latest, current) {
		return errors.New("auth.json 在切换期间被其他程序修改，请关闭 Codex 后重试")
	}
	if remove {
		if missing {
			return nil
		}
		return os.Remove(m.path())
	}
	if err = os.MkdirAll(m.home, 0700); err != nil {
		return err
	}
	if err = atomicWrite(m.path(), target); err != nil {
		return fmt.Errorf("未能替换 auth.json，原账号已备份：%w", err)
	}
	return nil
}
