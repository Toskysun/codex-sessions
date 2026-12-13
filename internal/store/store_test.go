package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) (*Store, string, string) {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	original := `{"type":"session_meta","payload":{"id":"test-session","cwd":"D:/project","model_provider":"openai"}}` + "\n" + `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}` + "\n"
	path := filepath.Join(dir, "rollout.jsonl")
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	s, err := New(home, t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE threads(id TEXT PRIMARY KEY,title TEXT,model_provider TEXT); INSERT INTO threads VALUES('test-session','Test title','openai')`); err != nil {
		t.Fatal(err)
	}
	return s, path, original
}

func TestConvertAndContinueConversation(t *testing.T) {
	s, path, original := fixture(t)
	ctx := context.Background()
	listing, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(listing.Sessions) != 1 || listing.Sessions[0].Title != "Test title" || listing.Sessions[0].Cwd != "D:/project" {
		t.Fatalf("listing: %+v", listing)
	}
	preview, err := s.Preview(ctx, "test-session")
	if err != nil || len(preview.Messages) != 1 || preview.Messages[0].Text != "hello" {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	if r := s.Convert(ctx, "test-session", "custom"); r.Status != "success" {
		t.Fatalf("convert: %+v", r)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != strings.Replace(original, `"model_provider":"openai"`, `"model_provider":"custom"`, 1) {
		t.Fatalf("conversion changed conversation bytes: %v", err)
	}
	assertProvider(t, s, "custom")

	// Continue the conversation after changing provider, then convert it again
	// in a fresh process. Both old and new messages must survive unchanged.
	continued := `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"text":"continued after provider switch"}]}}` + "\n"
	if err := os.WriteFile(path, append(data, []byte(continued)...), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	fresh, err := New(s.Home, s.Data, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.List(ctx); err != nil {
		t.Fatal(err)
	}
	if r := fresh.Convert(ctx, "test-session", "openai"); r.Status != "success" {
		t.Fatalf("convert continued conversation: %+v", r)
	}
	data, err = os.ReadFile(path)
	if err != nil || string(data) != original+continued {
		t.Fatalf("continued conversation changed: %v", err)
	}
	assertProvider(t, fresh, "openai")
	preview, err = fresh.Preview(ctx, "test-session")
	if err != nil || len(preview.Messages) != 2 || preview.Messages[1].Text != "continued after provider switch" {
		t.Fatalf("continued preview: %+v %v", preview, err)
	}
}

func assertProvider(t *testing.T, s *Store, want string) {
	t.Helper()
	db, err := openDB(filepath.Join(s.Home, "state_5.sqlite"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var got string
	if err := db.QueryRow(`SELECT model_provider FROM threads WHERE id='test-session'`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("database provider = %q, want %q", got, want)
	}
}

func TestActiveAndChangedFilesAreProtected(t *testing.T) {
	s, path, original := fixture(t)
	ctx := context.Background()
	if _, err := s.List(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	if r := s.Convert(ctx, "test-session", "custom"); r.Status != "skipped" {
		t.Fatalf("active file: %+v", r)
	}
	changed := strings.Replace(original, `"model_provider":"openai"`, `"model_provider":"other"`, 1)
	if err := os.WriteFile(path, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if r := s.Convert(ctx, "test-session", "custom"); r.Status != "failed" {
		t.Fatalf("stale provider should fail: %+v", r)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != changed {
		t.Fatalf("overwrote externally changed rollout: %v", err)
	}
	assertProvider(t, s, "openai")
}

func TestFailedConversionCompensation(t *testing.T) {
	_, path, original := fixture(t)
	dir := t.TempDir()
	st, err := stageProvider(path, "custom", dir, "0.backup")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(st.temp)
	if err := os.Rename(st.temp, path); err != nil {
		t.Fatal(err)
	}
	if err := recoverFiles(dir, []SavedFile{st.file}); err != nil {
		t.Fatalf("conversion failure compensation: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != original {
		t.Fatalf("compensation changed original bytes: %v", err)
	}
	changed := strings.Replace(original, `"model_provider":"openai"`, `"model_provider":"custom"`, 1) + "{}\n"
	if err := os.WriteFile(path, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	if err := recoverFiles(dir, []SavedFile{st.file}); err == nil {
		t.Fatal("compensation must reject external writes")
	}
	data, err = os.ReadFile(path)
	if err != nil || string(data) != changed {
		t.Fatalf("compensation overwrote external writes: %v", err)
	}
}
