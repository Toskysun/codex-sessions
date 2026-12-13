package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"codex-sessions/internal/accounts"
	"codex-sessions/internal/store"
)

func TestAccountUsageRouteUsesLocalAuthorization(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("DPAPI requires Windows")
	}
	st, err := store.New(t.TempDir(), t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(context.Background(), st, "127.0.0.1:8765")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Accounts.Import([]accounts.ImportFile{{Name: "Key.json", Data: []byte(`{"OPENAI_API_KEY":"PRIVATE_API_KEY"}`)}}); err != nil {
		t.Fatal(err)
	}
	list, _ := s.Accounts.List()
	for _, tc := range []struct {
		name, token, origin, id string
		status                  int
	}{
		{"unauthenticated", "", "", list.Accounts[0].ID, 401},
		{"foreign-origin", s.Token, "https://example.test", list.Accounts[0].ID, 403},
		{"invalid-id", s.Token, "", "../outside", 400},
		{"api-key", s.Token, "", list.Accounts[0].ID, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "http://"+s.Host+"/api/accounts/refresh", strings.NewReader(`{"id":"`+tc.id+`"}`))
			r.Header.Set("Authorization", "Bearer "+tc.token)
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "PRIVATE_API_KEY") {
				t.Fatal("credential leaked")
			}
			if tc.status == 200 && !strings.Contains(w.Body.String(), `"status":"unsupported"`) {
				t.Fatal("API key quota fabricated", w.Body.String())
			}
		})
	}
	s.Wait()
	r := httptest.NewRequest(http.MethodPost, "http://"+s.Host+"/api/accounts/refresh", strings.NewReader(`{"id":"`+list.Accounts[0].ID+`"}`))
	r.Header.Set("Authorization", "Bearer "+s.Token)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatal("shutdown accepted a new refresh", w.Code)
	}
}
