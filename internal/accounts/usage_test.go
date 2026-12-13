package accounts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/sjson"
)

func quotaJSON(now time.Time) string {
	return fmt.Sprintf(`{"plan_type":"plus","rate_limit":{"allowed":true,"limit_reached":false,"primary_window":{"used_percent":32,"limit_window_seconds":18000,"reset_at":%d},"secondary_window":{"used_percent":71,"limit_window_seconds":604800,"reset_at":%d}},"credits":{"has_credits":true,"balance":"12.5"}}`, now.Add(time.Hour).Unix(), now.Add(48*time.Hour).Unix())
}

func usageServer(t *testing.T, m *Manager, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	m.usageURL, m.tokenURL = server.URL+"/usage", server.URL+"/token"
	return server
}

func importUsageAccount(t *testing.T, m *Manager, name string, raw []byte) Account {
	t.Helper()
	if _, err := m.Import([]ImportFile{{Name: name + ".json", Data: raw}}); err != nil {
		t.Fatal(err)
	}
	return accountByName(t, m, name)
}

func expiringAuth(t *testing.T, email, id string, expiration time.Time) []byte {
	t.Helper()
	c, _ := json.Marshal(map[string]any{"exp": expiration.Unix(), "https://api.openai.com/auth": map[string]string{"chatgpt_account_id": id}})
	token := "h." + base64.RawURLEncoding.EncodeToString(c) + ".s"
	raw := auth(email, id, token)
	raw, _ = sjson.SetBytes(raw, "last_refresh", expiration.Add(-time.Hour).UTC().Format(time.RFC3339))
	return raw
}

func savedAuth(t *testing.T, m *Manager, id string) []byte {
	t.Helper()
	var raw []byte
	if err := m.locked(func(v *vault) error {
		a, err := savedByID(v, id)
		if err == nil {
			raw = append([]byte(nil), a.Auth...)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestDecodeUsageIdentifiesDurationsAndUnknownValues(t *testing.T) {
	now := time.Date(2026, 11, 9, 9, 0, 0, 0, time.UTC)
	u, err := decodeUsage([]byte(`{"plan_type":"free","rate_limit":{"allowed":true,"limit_reached":true,"primary_window":{"used_percent":84,"limit_window_seconds":604800},"secondary_window":{"used_percent":0,"limit_window_seconds":18000,"reset_after_seconds":90}},"code_review_rate_limit":{"primary_window":{"used_percent":12,"limit_window_seconds":604800}},"credits":{"balance":42}}`), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(u.Windows) != 3 || u.Windows[0].Kind != "weekly" || u.Windows[1].Kind != "five_hour" || u.Windows[2].Kind != "review_weekly" {
		t.Fatalf("windows swapped or lost: %+v", u.Windows)
	}
	if u.Windows[1].UsedPercent == nil || *u.Windows[1].UsedPercent != 0 || !u.Windows[1].ResetsAt.Equal(now.Add(90*time.Second)) {
		t.Fatal("zero use or relative reset lost", u.Windows[1])
	}
	if u.Allowed == nil || !*u.Allowed || u.Credits != "42" {
		t.Fatal("backend allowed flag or credits altered", u)
	}
	for _, body := range []string{
		`{"plan_type":"free","rate_limit":{"primary_window":{"limit_window_seconds":604800}}}`,
		`{"plan_type":"free","rate_limit":{"primary_window":{"used_percent":null,"limit_window_seconds":604800}}}`,
		`{"plan_type":"free","rate_limit":{"primary_window":{"used_percent":-1,"limit_window_seconds":604800}}}`,
	} {
		u, err = decodeUsage([]byte(body), now)
		if err != nil || len(u.Windows) != 1 || u.Windows[0].UsedPercent != nil {
			t.Fatal("unknown use became zero", u, err)
		}
	}
	u, err = decodeUsage([]byte(`{"plan_type":"free"}`), now)
	if err != nil || len(u.Windows) != 0 {
		t.Fatal("missing windows fabricated", u, err)
	}
	for _, body := range []string{`{}`, `null`, `<html>sign in</html>`, `{"rate_limit":{"primary_window":{"used_percent":"bad"}}}`} {
		if _, err = decodeUsage([]byte(body), now); err == nil {
			t.Fatal("malformed reply accepted", body)
		}
	}
}

func TestRefreshUsageIsPerAccountCachedAndPrivate(t *testing.T) {
	m := manager(t)
	alpha := importUsageAccount(t, m, "Alpha", auth("alpha@example.test", "account-a", "SECRET_A"))
	beta := importUsageAccount(t, m, "Beta", auth("beta@example.test", "account-b", "SECRET_B"))
	key := importUsageAccount(t, m, "Key", []byte(`{"OPENAI_API_KEY":"SECRET_KEY"}`))
	active := auth("alpha@example.test", "account-a", "FRESH_SECRET_A")
	mustWrite(t, m.path(), active)
	var count atomic.Int32
	usageServer(t, m, func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.URL.Path != "/usage" {
			t.Error("unexpected login refresh")
		}
		want := "Bearer SECRET_B"
		if r.Header.Get("ChatGPT-Account-Id") == "account-a" {
			want = "Bearer FRESH_SECRET_A"
		}
		if r.Header.Get("Authorization") != want {
			t.Error("wrong account credentials")
		}
		fmt.Fprint(w, quotaJSON(time.Now()))
	})
	if _, err := m.List(); err != nil {
		t.Fatal(err)
	}
	if count.Load() != 0 {
		t.Fatal("listing made a network request")
	}
	result, err := m.RefreshUsage(context.Background(), beta.ID)
	if err != nil || result.Usage.Status != "ready" || len(result.Usage.Windows) != 2 {
		t.Fatal(result, err)
	}
	if count.Load() != 1 {
		t.Fatal("refreshed more than selected account")
	}
	if got, _ := os.ReadFile(m.path()); !bytes.Equal(got, active) {
		t.Fatal("quota refresh switched accounts")
	}
	listing, err := New(m.home, m.data).List()
	if err != nil || listing.Accounts[1].Usage == nil || listing.Accounts[0].Usage != nil {
		t.Fatal("cache not persisted independently", listing, err)
	}
	public, _ := json.Marshal(listing)
	for _, secret := range []string{"SECRET_", "access_token", "refresh_token", "identity"} {
		if bytes.Contains(public, []byte(secret)) {
			t.Fatal("public metadata leaked credentials", secret)
		}
	}
	if result, err = m.RefreshUsage(context.Background(), key.ID); err != nil || result.Usage.Status != "unsupported" || count.Load() != 1 {
		t.Fatal("API key queried subscription service", result, err)
	}
	if result, err = m.RefreshUsage(context.Background(), alpha.ID); err != nil || result.Usage.Status != "ready" {
		t.Fatal(result, err)
	}
	if !bytes.Equal(savedAuth(t, m, alpha.ID), active) {
		t.Fatal("newest active credentials not retained")
	}
}

func TestUsageFailuresKeepLastReadingAndHonorRetryAfter(t *testing.T) {
	m := manager(t)
	a := importUsageAccount(t, m, "Alpha", auth("a@example.test", "account-a", "SECRET"))
	var status, count atomic.Int32
	status.Store(200)
	usageServer(t, m, func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if status.Load() == 200 {
			fmt.Fprint(w, quotaJSON(time.Now()))
			return
		}
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(int(status.Load()))
		fmt.Fprint(w, "PRIVATE_RESPONSE_WITH_SECRET_CREDENTIALS")
	})
	first, err := m.RefreshUsage(context.Background(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	status.Store(503)
	failure, err := m.RefreshUsage(context.Background(), a.ID)
	if err != nil || failure.Usage.Status != "error" || !failure.Usage.FetchedAt.Equal(*first.Usage.FetchedAt) || *failure.Usage.Windows[0].UsedPercent != 32 {
		t.Fatal("failed read cleared cache", failure, err)
	}
	if strings.Contains(failure.Usage.Error, "PRIVATE") {
		t.Fatal("upstream body leaked")
	}
	status.Store(429)
	failure, err = m.RefreshUsage(context.Background(), a.ID)
	if err != nil || failure.Usage.RetryAt == nil || time.Until(*failure.Usage.RetryAt) < time.Minute {
		t.Fatal("retry-after lost", failure, err)
	}
	before := count.Load()
	if _, err = m.RefreshUsage(context.Background(), a.ID); err != nil || count.Load() != before {
		t.Fatal("cooldown did not stop request", err)
	}
}

func TestUsageRenewsExpiredAndUnauthorizedTokensOnce(t *testing.T) {
	for _, mode := range []string{"expired", "unauthorized", "still-unauthorized"} {
		t.Run(mode, func(t *testing.T) {
			m := manager(t)
			raw := auth("a@example.test", "account-a", "OLD_SECRET")
			if mode == "expired" {
				raw = expiringAuth(t, "a@example.test", "account-a", time.Now().Add(-time.Minute))
			}
			a := importUsageAccount(t, m, "Alpha", raw)
			mustWrite(t, m.path(), raw)
			freshRaw := expiringAuth(t, "a@example.test", "account-a", time.Now().Add(time.Hour))
			var fresh usageAuth
			json.Unmarshal(freshRaw, &fresh)
			var renewals, queries atomic.Int32
			usageServer(t, m, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/token" {
					renewals.Add(1)
					var body map[string]string
					if json.NewDecoder(r.Body).Decode(&body) != nil || body["grant_type"] != "refresh_token" || body["refresh_token"] == "" {
						t.Error("wrong OAuth request")
					}
					json.NewEncoder(w).Encode(map[string]string{"access_token": fresh.Tokens.Access, "refresh_token": "ROTATED_SECRET"})
					return
				}
				queries.Add(1)
				if r.Header.Get("Authorization") != "Bearer "+fresh.Tokens.Access || mode == "still-unauthorized" {
					w.WriteHeader(401)
					return
				}
				fmt.Fprint(w, quotaJSON(time.Now()))
			})
			out, err := m.RefreshUsage(context.Background(), a.ID)
			if err != nil {
				t.Fatal(err)
			}
			wantStatus := "ready"
			if mode == "still-unauthorized" {
				wantStatus = "error"
			}
			if out.Usage.Status != wantStatus || renewals.Load() != 1 || queries.Load() > 2 {
				t.Fatal("refresh retry incorrect", out, renewals.Load(), queries.Load())
			}
			if out.TokenExpiresAt == nil || !out.TokenExpiresAt.After(time.Now()) || out.TokenRefreshedAt == nil {
				t.Fatal("token timestamps missing")
			}
			stored := savedAuth(t, m, a.ID)
			if !bytes.Contains(stored, []byte("ROTATED_SECRET")) || !bytes.Contains(stored, []byte(`"unknown_field":"retained"`)) {
				t.Fatal("rotation or unknown fields lost")
			}
			if active, _ := os.ReadFile(m.path()); !bytes.Equal(active, stored) {
				t.Fatal("active token was not synchronized")
			}
		})
	}
}

func TestQuotaNetworkDoesNotBlockListingAndDeduplicatesAcrossWindows(t *testing.T) {
	m := manager(t)
	a := importUsageAccount(t, m, "Alpha", auth("a@example.test", "account-a", "SECRET_A"))
	entered, release := make(chan struct{}), make(chan struct{})
	server := usageServer(t, m, func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		fmt.Fprint(w, quotaJSON(time.Now()))
	})
	finished := make(chan error, 1)
	go func() { _, err := m.RefreshUsage(context.Background(), a.ID); finished <- err }()
	<-entered
	// Ensure cleanup can release the server even when a nonblocking assertion fails.
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	listed := make(chan error, 1)
	go func() { _, err := m.List(); listed <- err }()
	select {
	case err := <-listed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("network held the vault lock")
	}
	other := New(m.home, m.data)
	other.usageURL = server.URL + "/usage"
	if _, err := other.RefreshUsage(context.Background(), a.ID); err == nil {
		t.Fatal("duplicate cross-window refresh accepted")
	}
	if err := m.Rename(a.ID, "Renamed while querying"); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if accountByName(t, m, "Renamed while querying").Usage.Status != "ready" {
		t.Fatal("query overwrote newer metadata")
	}
}

func TestCancelledRefreshPersistsRotationAndDoesNotOverwriteExternalAuth(t *testing.T) {
	m := manager(t)
	raw := expiringAuth(t, "a@example.test", "account-a", time.Now().Add(-time.Hour))
	a := importUsageAccount(t, m, "Alpha", raw)
	mustWrite(t, m.path(), raw)
	entered, release := make(chan struct{}), make(chan struct{})
	usageServer(t, m, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			close(entered)
			<-release
			fmt.Fprint(w, `{"access_token":"NEW_ACCESS_SECRET","refresh_token":"NEW_REFRESH_SECRET"}`)
			return
		}
		fmt.Fprint(w, quotaJSON(time.Now()))
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() { _, err := m.RefreshUsage(ctx, a.ID); finished <- err }()
	<-entered
	external := auth("external@example.test", "account-b", "EXTERNAL_SECRET")
	mustWrite(t, m.path(), external)
	cancel()
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(savedAuth(t, m, a.ID), []byte("NEW_REFRESH_SECRET")) {
		t.Fatal("cancel lost rotating token")
	}
	if active, _ := os.ReadFile(m.path()); !bytes.Equal(active, external) {
		t.Fatal("external auth was overwritten")
	}
}

func TestUsageDoesNotFollowCredentialRedirect(t *testing.T) {
	m := manager(t)
	a := importUsageAccount(t, m, "Alpha", auth("a@example.test", "account-a", "SECRET"))
	var leaked atomic.Bool
	sink := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Store(true) }))
	defer sink.Close()
	usageServer(t, m, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, sink.URL, http.StatusTemporaryRedirect)
	})
	out, err := m.RefreshUsage(context.Background(), a.ID)
	if err != nil || out.Usage.Status != "error" || leaked.Load() {
		t.Fatal("redirect followed", out, err)
	}
}
