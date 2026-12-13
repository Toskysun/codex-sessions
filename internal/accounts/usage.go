package accounts

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/sjson"
)

// Usage is a public snapshot, persisted inside the encrypted vault. A failed
// attempt changes CheckedAt and Error but retains the last successful reading.
type Usage struct {
	Status       string        `json:"status"`
	Plan         string        `json:"plan,omitempty"`
	Windows      []UsageWindow `json:"windows"`
	Allowed      *bool         `json:"allowed,omitempty"`
	LimitReached *bool         `json:"limit_reached,omitempty"`
	Credits      string        `json:"credits,omitempty"`
	Unlimited    bool          `json:"unlimited_credits,omitempty"`
	FetchedAt    *time.Time    `json:"fetched_at,omitempty"`
	CheckedAt    time.Time     `json:"checked_at"`
	RetryAt      *time.Time    `json:"retry_at,omitempty"`
	Error        string        `json:"error,omitempty"`
}

type UsageWindow struct {
	Kind         string     `json:"kind"`
	Label        string     `json:"label"`
	UsedPercent  *float64   `json:"used_percent"`
	LimitSeconds int64      `json:"limit_seconds"`
	ResetsAt     *time.Time `json:"resets_at,omitempty"`
}

type usageAuth struct {
	Tokens struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		ID      string `json:"id_token"`
		Account string `json:"account_id"`
	} `json:"tokens"`
}

type usageFailure struct {
	status  int
	message string
	retryAt *time.Time
}

func (e *usageFailure) Error() string { return e.message }

func metadataTime(value any) *time.Time {
	var at time.Time
	switch v := value.(type) {
	case float64:
		if v > 0 && v < 253402300800 {
			at = time.Unix(int64(v), 0)
		}
	case string:
		at, _ = time.Parse(time.RFC3339Nano, v)
	}
	if at.IsZero() || at.Year() < 1970 || at.Year() > 9999 {
		return nil
	}
	at = at.UTC()
	return &at
}

func copyTokenTimes(dst *Account, src Account) {
	dst.TokenExpiresAt, dst.TokenRefreshedAt, dst.SubscriptionAt = src.TokenExpiresAt, src.TokenRefreshedAt, src.SubscriptionAt
}

func savedByID(v *vault, id string) (*saved, error) {
	for i := range v.Accounts {
		if v.Accounts[i].ID == id {
			return &v.Accounts[i], nil
		}
	}
	return nil, errors.New("账号不存在，请刷新")
}

// A different account may finish refreshing in another window at the same
// instant. Briefly wait for its vault write so a rotated token is not lost.
func (m *Manager) persistRotated(work func(*vault) error) error {
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := m.locked(work)
		if !errors.Is(err, errAccountLocked) || !time.Now().Before(deadline) {
			return err
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// usageAccount prefers the active file if Codex has rotated its credentials.
// Only short file operations hold the vault lock; queries run outside it.
func (m *Manager) usageAccount(id string) (saved, error) {
	var out saved
	err := m.locked(func(v *vault) error {
		a, err := savedByID(v, id)
		if err != nil {
			return err
		}
		current, readErr := readRegular(m.path(), MaxAuthSize)
		if readErr == nil {
			if active, e := parse(current); e == nil && active.Identity == a.Identity {
				if !bytes.Equal(current, a.Auth) {
					i, _, e := upsert(v, active, a.Name)
					if e != nil {
						return e
					}
					a = &v.Accounts[i]
					if e = m.save(v); e != nil {
						return e
					}
				}
				out.Current = true
			}
		}
		isCurrent := out.Current
		out = *a
		out.Current = isCurrent
		if parsed, e := parse(out.Auth); e == nil {
			copyTokenTimes(&out.Account, parsed.Account)
		}
		return nil
	})
	return out, err
}

// RefreshUsage reads only this saved account. The per-account file lock also
// prevents another window from spending the same rotating OAuth refresh token.
func (m *Manager) RefreshUsage(ctx context.Context, id string) (Account, error) {
	b, err := hex.DecodeString(id)
	if err != nil || len(b) != 16 {
		return Account{}, errors.New("无效的账号编号")
	}
	if err = os.MkdirAll(m.data, 0700); err != nil {
		return Account{}, err
	}
	file, err := os.OpenFile(filepath.Join(m.data, "usage-"+id+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return Account{}, err
	}
	defer file.Close()
	unlock, err := lockFile(file)
	if err != nil {
		return Account{}, errors.New("此账号正在刷新，请稍后重试")
	}
	defer unlock()
	a, err := m.usageAccount(id)
	if err != nil {
		return Account{}, err
	}
	if a.Usage != nil && a.Usage.RetryAt != nil && time.Now().Before(*a.Usage.RetryAt) {
		return a.Account, nil
	}

	var result Usage
	if a.Kind != "ChatGPT" {
		result = Usage{Status: "unsupported", Windows: []UsageWindow{}, CheckedAt: time.Now().UTC()}
	} else {
		var auth usageAuth
		_ = json.Unmarshal(a.Auth, &auth)
		refreshed := false
		if a.TokenExpiresAt != nil && !a.TokenExpiresAt.After(time.Now().Add(30*time.Second)) {
			err = m.renewUsageAuth(ctx, &a, "proactive_expiry")
			refreshed = true
		}
		if err == nil {
			result, err = m.fetchUsage(ctx, a.Auth)
		}
		var failure *usageFailure
		if !refreshed && errors.As(err, &failure) && failure.status == http.StatusUnauthorized && auth.Tokens.Refresh != "" {
			if err = m.renewUsageAuth(ctx, &a, "unauthorized_recovery"); err == nil {
				result, err = m.fetchUsage(ctx, a.Auth)
			}
		}
		if err != nil {
			result = Usage{Windows: []UsageWindow{}}
			if a.Usage != nil {
				result = *a.Usage
			}
			result.Status, result.Error, result.CheckedAt, result.RetryAt = "error", err.Error(), time.Now().UTC(), nil
			if errors.As(err, &failure) {
				result.RetryAt = failure.retryAt
			}
		}
	}

	var out Account
	err = m.locked(func(v *vault) error {
		current, e := savedByID(v, id)
		if e != nil {
			return e
		}
		if !bytes.Equal(current.Auth, a.Auth) {
			return errors.New("账号凭据已更新，请重新刷新额度")
		}
		current.Usage = &result
		if e = m.save(v); e != nil {
			return e
		}
		out = current.Account
		copyTokenTimes(&out, a.Account)
		if active, e := readRegular(m.path(), MaxAuthSize); e == nil {
			if parsed, e := parse(active); e == nil {
				out.Current = parsed.Identity == current.Identity
			}
		}
		return nil
	})
	return out, err
}

func usageHeaders(req *http.Request) {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "codex-sessions")
	req.Header.Set("Originator", "codex_cli_rs")
}

func readUsageBody(res *http.Response) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(res.Body, MaxAuthSize+1))
	if err != nil || len(b) > MaxAuthSize {
		return nil, errors.New("用量服务返回的数据不完整，请重试")
	}
	return b, nil
}

func usageHTTPFailure(res *http.Response) error {
	f := &usageFailure{status: res.StatusCode, message: fmt.Sprintf("额度查询失败（HTTP %d），请稍后重试", res.StatusCode)}
	switch res.StatusCode {
	case 401:
		f.message = "登录已失效，请重新登录并导入此账号"
	case 403:
		f.message = "用量服务拒绝访问（403），请检查账号权限或网络后重试"
	case 429:
		f.message = "查询过于频繁，请稍后重试"
		at := time.Now().Add(time.Minute).UTC()
		if seconds, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && seconds > 0 && seconds < 604800 {
			at = time.Now().Add(time.Duration(seconds) * time.Second).UTC()
		} else if date, err := http.ParseTime(res.Header.Get("Retry-After")); err == nil && date.After(time.Now()) {
			at = date.UTC()
		}
		f.retryAt = &at
	}
	return f
}

func (m *Manager) fetchUsage(ctx context.Context, raw []byte) (Usage, error) {
	var auth usageAuth
	if json.Unmarshal(raw, &auth) != nil || auth.Tokens.Access == "" {
		return Usage{}, errors.New("缺少登录凭据，请重新导入账号")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.usageURL, nil)
	if err != nil {
		return Usage{}, errors.New("无法创建额度查询")
	}
	usageHeaders(req)
	req.Header.Set("Authorization", "Bearer "+auth.Tokens.Access)
	accountID := auth.Tokens.Account
	for _, token := range []string{auth.Tokens.ID, auth.Tokens.Access} {
		if accountID != "" {
			break
		}
		details, _ := claims(token)["https://api.openai.com/auth"].(map[string]any)
		accountID = text(details["chatgpt_account_id"])
	}
	if accountID != "" {
		req.Header.Set("ChatGPT-Account-Id", accountID)
	}
	res, err := m.client.Do(req)
	if err != nil {
		return Usage{}, errors.New("无法连接用量服务，请检查网络或代理后重试")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Usage{}, usageHTTPFailure(res)
	}
	b, err := readUsageBody(res)
	if err != nil {
		return Usage{}, err
	}
	return decodeUsage(b, time.Now().UTC())
}

type wireWindow struct {
	Used    *float64 `json:"used_percent"`
	Seconds int64    `json:"limit_window_seconds"`
	Reset   int64    `json:"reset_at"`
	After   *int64   `json:"reset_after_seconds"`
}
type wireLimit struct {
	Allowed   *bool       `json:"allowed"`
	Reached   *bool       `json:"limit_reached"`
	Primary   *wireWindow `json:"primary_window"`
	Secondary *wireWindow `json:"secondary_window"`
}

func decodeUsage(b []byte, now time.Time) (Usage, error) {
	var data struct {
		Plan    string     `json:"plan_type"`
		Limit   *wireLimit `json:"rate_limit"`
		Review  *wireLimit `json:"code_review_rate_limit"`
		Credits *struct {
			Has       bool            `json:"has_credits"`
			Unlimited bool            `json:"unlimited"`
			Balance   json.RawMessage `json:"balance"`
		} `json:"credits"`
	}
	if json.Unmarshal(b, &data) != nil || (data.Plan == "" && data.Limit == nil) {
		return Usage{}, errors.New("用量服务未返回可识别的额度数据，请稍后重试")
	}
	out := Usage{Status: "ready", Plan: data.Plan, Windows: []UsageWindow{}, FetchedAt: &now, CheckedAt: now}
	appendWindow := func(w *wireWindow, fallback, prefix string) {
		if w == nil {
			return
		}
		kind, label := fallback, "其他额度"
		switch w.Seconds {
		case 18000:
			kind, label = "five_hour", "5 小时额度"
		case 604800:
			kind, label = "weekly", "周额度"
		default:
			if w.Seconds > 0 && w.Seconds%86400 == 0 {
				label = fmt.Sprintf("%d 天额度", w.Seconds/86400)
			} else if w.Seconds > 0 && w.Seconds%3600 == 0 {
				label = fmt.Sprintf("%d 小时额度", w.Seconds/3600)
			}
		}
		used := w.Used
		if used != nil {
			if *used < 0 || math.IsNaN(*used) || math.IsInf(*used, 0) {
				used = nil
			} else {
				n := math.Min(100, *used)
				used = &n
			}
		}
		at := metadataTime(float64(w.Reset))
		if at == nil && w.After != nil && *w.After >= 0 && *w.After <= 366*86400 {
			t := now.Add(time.Duration(*w.After) * time.Second)
			at = &t
		}
		if prefix != "" {
			kind, label = prefix+kind, "代码审查 · "+label
		}
		out.Windows = append(out.Windows, UsageWindow{Kind: kind, Label: label, UsedPercent: used, LimitSeconds: w.Seconds, ResetsAt: at})
	}
	if data.Limit != nil {
		out.Allowed, out.LimitReached = data.Limit.Allowed, data.Limit.Reached
		appendWindow(data.Limit.Primary, "primary", "")
		appendWindow(data.Limit.Secondary, "secondary", "")
	}
	if data.Review != nil {
		appendWindow(data.Review.Primary, "primary", "review_")
		appendWindow(data.Review.Secondary, "secondary", "review_")
	}
	if c := data.Credits; c != nil {
		out.Unlimited = c.Unlimited
		balance := strings.Trim(string(c.Balance), "\"")
		if n, err := strconv.ParseFloat(balance, 64); err == nil && !math.IsInf(n, 0) && !math.IsNaN(n) && n >= 0 {
			out.Credits = strconv.FormatFloat(n, 'f', -1, 64)
		}
	}
	return out, nil
}

// Once a refresh starts, persist its reply even if the browser disconnects:
// OpenAI rotates refresh tokens. No general vault lock is held on the network.
func (m *Manager) renewUsageAuth(ctx context.Context, a *saved, reason string) error {
	var auth usageAuth
	if json.Unmarshal(a.Auth, &auth) != nil || auth.Tokens.Refresh == "" {
		return errors.New("登录已过期且无法续期，请重新登录并导入此账号")
	}
	if ctx.Err() != nil {
		return errors.New("额度刷新已取消")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"client_id": "app_EMoamEEZ73f0CkXaXp7hrann", "grant_type": "refresh_token", "refresh_token": auth.Tokens.Refresh, "refresh_reason": reason})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.tokenURL, bytes.NewReader(body))
	if err != nil {
		return errors.New("无法创建登录续期请求")
	}
	usageHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	res, err := m.client.Do(req)
	if err != nil {
		return errors.New("登录续期连接失败，请检查网络后重试")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		if res.StatusCode == 400 || res.StatusCode == 401 {
			return errors.New("登录续期已失效，请重新登录并导入此账号")
		}
		return usageHTTPFailure(res)
	}
	b, err := readUsageBody(res)
	if err != nil {
		return err
	}
	var fresh struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		ID      string `json:"id_token"`
	}
	if json.Unmarshal(b, &fresh) != nil || strings.TrimSpace(fresh.Access) == "" {
		return errors.New("登录续期未返回有效凭据，请重试")
	}
	raw := append([]byte(nil), a.Auth...)
	for path, value := range map[string]string{"tokens.access_token": fresh.Access, "tokens.refresh_token": fresh.Refresh, "tokens.id_token": fresh.ID, "last_refresh": time.Now().UTC().Format(time.RFC3339Nano)} {
		if value != "" {
			raw, err = sjson.SetBytes(raw, path, value)
			if err != nil {
				return errors.New("无法保存续期凭据")
			}
		}
	}
	parsed, err := parse(raw)
	if err != nil {
		return errors.New("续期凭据格式无效，未覆盖账号")
	}
	return m.persistRotated(func(v *vault) error {
		current, e := savedByID(v, a.ID)
		if e != nil {
			return e
		}
		if !bytes.Equal(current.Auth, a.Auth) {
			return errors.New("续期期间账号凭据已变更，请重新刷新")
		}
		before := a.Auth
		parsed.ID, parsed.Name, parsed.Added, parsed.Usage = current.ID, current.Name, current.Added, current.Usage
		parsed.Updated = time.Now().UTC()
		*current = parsed
		if e = m.save(v); e != nil {
			return e
		}
		*a = parsed
		// Never replace another account or an externally renewed active file.
		if active, e := readRegular(m.path(), MaxAuthSize); e == nil && bytes.Equal(active, before) {
			if e = atomicWrite(m.path(), raw); e != nil {
				return errors.New("续期凭据已保存到账号库，但当前登录文件未能更新")
			}
		}
		return nil
	})
}
