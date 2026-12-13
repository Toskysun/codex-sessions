// Package store is the Codex-only extraction of magpie's session manager.
// See THIRD_PARTY_NOTICES.md for the upstream source and MIT attribution.
package store

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
	toml "github.com/pelletier/go-toml/v2"
	"github.com/tidwall/gjson"
	_ "modernc.org/sqlite"
)

const maxLine = 32 << 20

type Session struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Cwd      string    `json:"cwd"`
	Provider string    `json:"provider"`
	Last     time.Time `json:"last"`
	Size     int64     `json:"size"`
	Archived bool      `json:"archived"`
	Active   bool      `json:"active"`
	Conflict bool      `json:"conflict"`
	Files    []string  `json:"files"`
}

type Listing struct {
	Home            string    `json:"home"`
	CurrentProvider string    `json:"current_provider"`
	Providers       []string  `json:"providers"`
	Sessions        []Session `json:"sessions"`
	Warnings        []string  `json:"warnings"`
}

type fileInfo struct {
	Size              int64
	Modified          time.Time
	ID, Provider, Cwd string
}

type Store struct {
	mu                         sync.Mutex
	Home, Data, SQLiteOverride string
	cache                      map[string]fileInfo
	sessions                   map[string]Session
}

func New(home, data, sqliteOverride string) (*Store, error) {
	h, err := filepath.Abs(home)
	if err != nil {
		return nil, err
	}
	d, err := filepath.Abs(data)
	if err != nil {
		return nil, err
	}
	return &Store{Home: filepath.Clean(h), Data: d, SQLiteOverride: sqliteOverride, cache: map[string]fileInfo{}, sessions: map[string]Session{}}, nil
}

type config struct {
	Provider   string `toml:"model_provider"`
	Profile    string `toml:"profile"`
	SQLiteHome string `toml:"sqlite_home"`
	Profiles   map[string]struct {
		Provider string `toml:"model_provider"`
	} `toml:"profiles"`
	Providers map[string]any `toml:"model_providers"`
}

func (s *Store) config() (config, error) {
	c := config{Provider: "openai"}
	b, err := os.ReadFile(filepath.Join(s.Home, "config.toml"))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := toml.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("config.toml: %w", err)
	}
	if p, ok := c.Profiles[c.Profile]; ok && p.Provider != "" {
		c.Provider = p.Provider
	}
	if c.Provider == "" {
		c.Provider = "openai"
	}
	return c, nil
}

func (s *Store) databases() ([]string, error) {
	c, err := s.config()
	if err != nil {
		return nil, err
	}
	dir := s.Home
	if c.SQLiteHome != "" {
		dir = c.SQLiteHome
	}
	if s.SQLiteOverride != "" {
		dir = s.SQLiteOverride
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(s.Home, dir)
	}
	if _, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("SQLite directory: %w", err)
	}
	paths, err := filepath.Glob(filepath.Join(dir, "state_*.sqlite"))
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		fi, err := os.Lstat(p)
		if err != nil {
			return nil, err
		}
		if !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("database is not a regular file: %s", p)
		}
	}
	return paths, nil
}

func openDB(path string, readonly bool) (*sql.DB, error) {
	mode := "rw"
	if readonly {
		mode = "ro"
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	if len(u.Path) > 1 && u.Path[1] == ':' {
		u.Path = "/" + u.Path
	}
	u.RawQuery = "mode=" + mode + "&_pragma=busy_timeout(3000)"
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// List scans directory entries once, reads only changed metadata, and never
// parses whole conversations. Conversion subsequently uses this id index.
func (s *Store) List(ctx context.Context) (Listing, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Listing{Home: s.Home, Sessions: []Session{}, Warnings: []string{}}
	if fi, err := os.Stat(s.Home); err != nil || !fi.IsDir() {
		return out, fmt.Errorf("Codex directory does not exist or cannot be read: %s", s.Home)
	}
	c, err := s.config()
	if err != nil {
		out.Warnings = append(out.Warnings, err.Error())
	}
	out.CurrentProvider = c.Provider
	providers := map[string]bool{"openai": true, "custom": true}
	for p := range c.Providers {
		if providerID.MatchString(p) {
			providers[p] = true
		}
	}
	groups := map[string]Session{}
	seen := map[string]bool{}
	for _, sub := range []string{"sessions", "archived_sessions"} {
		root := filepath.Join(s.Home, sub)
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if walkErr != nil {
				if path == root && errors.Is(walkErr, os.ErrNotExist) {
					return nil
				}
				out.Warnings = append(out.Warnings, walkErr.Error())
				return nil
			}
			if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if !strings.HasSuffix(path, ".jsonl") && !strings.HasSuffix(path, ".jsonl.zst") {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				out.Warnings = append(out.Warnings, err.Error())
				return nil
			}
			if !fi.Mode().IsRegular() {
				return nil
			}
			seen[path] = true
			m, ok := s.cache[path]
			if !ok || m.Size != fi.Size() || !m.Modified.Equal(fi.ModTime()) {
				m, err = metadata(path)
				if err != nil {
					out.Warnings = append(out.Warnings, filepath.Base(path)+": "+err.Error())
					return nil
				}
				m.Size, m.Modified = fi.Size(), fi.ModTime()
				s.cache[path] = m
			}
			g := groups[m.ID]
			if g.ID == "" {
				g = Session{ID: m.ID, Title: m.ID, Cwd: m.Cwd, Provider: m.Provider, Archived: true}
			}
			if g.Provider != m.Provider {
				g.Conflict = true
			}
			g.Archived = g.Archived && sub == "archived_sessions"
			g.Files = append(g.Files, path)
			g.Size += fi.Size()
			if fi.ModTime().After(g.Last) {
				g.Last = fi.ModTime()
			}
			g.Active = g.Active || time.Since(fi.ModTime()) < time.Minute
			groups[m.ID] = g
			if providerID.MatchString(m.Provider) {
				providers[m.Provider] = true
			}
			return nil
		})
		if err != nil {
			return out, err
		}
	}
	for p := range s.cache {
		if !seen[p] {
			delete(s.cache, p)
		}
	}
	s.enrich(ctx, groups, &out.Warnings)
	for _, g := range groups {
		sort.Strings(g.Files)
		out.Sessions = append(out.Sessions, g)
	}
	sort.Slice(out.Sessions, func(i, j int) bool {
		if out.Sessions[i].Last.Equal(out.Sessions[j].Last) {
			return out.Sessions[i].ID < out.Sessions[j].ID
		}
		return out.Sessions[i].Last.After(out.Sessions[j].Last)
	})
	for p := range providers {
		out.Providers = append(out.Providers, p)
	}
	sort.Strings(out.Providers)
	s.sessions = groups
	return out, nil
}

func metadata(path string) (fileInfo, error) {
	r, err := openLines(path)
	if err != nil {
		return fileInfo{}, err
	}
	defer r.Close()
	sc := scanner(r)
	for i := 0; i < 8 && sc.Scan(); i++ {
		b := sc.Bytes()
		if !gjson.ValidBytes(b) {
			return fileInfo{}, errors.New("invalid JSON")
		}
		if gjson.GetBytes(b, "type").String() != "session_meta" {
			continue
		}
		m := fileInfo{ID: gjson.GetBytes(b, "payload.id").String(), Provider: "openai", Cwd: gjson.GetBytes(b, "payload.cwd").String()}
		if m.ID == "" {
			m.ID = gjson.GetBytes(b, "payload.session_id").String()
		}
		if !safeID.MatchString(m.ID) {
			return m, errors.New("missing or invalid session id")
		}
		if p := gjson.GetBytes(b, "payload.model_provider"); p.Exists() {
			if p.Type != gjson.String || !providerID.MatchString(p.Str) {
				return m, errors.New("invalid model_provider")
			}
			m.Provider = p.Str
		}
		return m, nil
	}
	if sc.Err() != nil {
		return fileInfo{}, sc.Err()
	}
	return fileInfo{}, errors.New("no session_meta in the first 8 lines")
}

func (s *Store) enrich(ctx context.Context, groups map[string]Session, warnings *[]string) {
	paths, err := s.databases()
	if err != nil {
		*warnings = append(*warnings, err.Error())
	}
	for _, p := range paths {
		db, err := openDB(p, true)
		if err != nil {
			*warnings = append(*warnings, err.Error())
			continue
		}
		rows, err := db.QueryContext(ctx, `SELECT id, title, model_provider FROM threads`)
		if err == nil {
			for rows.Next() {
				var id string
				var title, provider sql.NullString
				if err = rows.Scan(&id, &title, &provider); err != nil {
					break
				}
				if g, ok := groups[id]; ok {
					if title.String != "" {
						g.Title = title.String
					}
					if provider.String != "" && provider.String != g.Provider {
						g.Conflict = true
					}
					groups[id] = g
				}
			}
			if err == nil {
				err = rows.Err()
			}
			rows.Close()
		}
		if err != nil {
			*warnings = append(*warnings, filepath.Base(p)+": "+err.Error())
		}
		db.Close()
	}
	f, err := os.Open(filepath.Join(s.Home, "session_index.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		*warnings = append(*warnings, err.Error())
		return
	}
	defer f.Close()
	sc := scanner(f)
	for sc.Scan() {
		if ctx.Err() != nil {
			return
		}
		b := sc.Bytes()
		if !gjson.ValidBytes(b) {
			*warnings = append(*warnings, "session_index.jsonl contains an incomplete or invalid row")
			continue
		}
		id := gjson.GetBytes(b, "id").String()
		if g, ok := groups[id]; ok {
			if title := gjson.GetBytes(b, "thread_name").String(); title != "" {
				g.Title = title
				groups[id] = g
			}
		}
	}
	if sc.Err() != nil {
		*warnings = append(*warnings, sc.Err().Error())
	}
}

func scanner(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	return sc
}

type readCloser struct {
	io.Reader
	close func() error
}

func (r readCloser) Close() error { return r.close() }

func openLines(path string) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(path, ".zst") {
		return f, nil
	}
	z, err := zstd.NewReader(f, zstd.WithDecoderMaxMemory(128<<20))
	if err != nil {
		f.Close()
		return nil, err
	}
	return readCloser{z, func() error { z.Close(); return f.Close() }}, nil
}

func digest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), err
}

// containedFile rejects symlinks in every component, including the selected
// home. Paths are never supplied by a browser request; they come from List.
func containedFile(home, path string) error {
	rel, err := filepath.Rel(home, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return errors.New("file outside Codex directory")
	}
	parts := strings.Split(rel, string(os.PathSeparator))
	if len(parts) < 2 || (parts[0] != "sessions" && parts[0] != "archived_sessions") {
		return errors.New("not a Codex rollout")
	}
	p := home
	for i := -1; i < len(parts); i++ {
		if i >= 0 {
			p = filepath.Join(p, parts[i])
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return errors.New("symlink rollouts are not writable")
		}
		if i == len(parts)-1 && !fi.Mode().IsRegular() {
			return errors.New("rollout is not a regular file")
		}
	}
	return nil
}

type Message struct {
	Role string `json:"role"`
	Text string `json:"text"`
}
type Preview struct {
	Session   Session   `json:"session"`
	Messages  []Message `json:"messages"`
	Truncated bool      `json:"truncated"`
}

func (s *Store) Preview(ctx context.Context, id string) (Preview, error) {
	s.mu.Lock()
	g, ok := s.sessions[id]
	s.mu.Unlock()
	out := Preview{Session: g, Messages: []Message{}}
	if !ok {
		return out, errors.New("session not found; refresh the list")
	}
	// A compressed twin contains the same messages. Prefer the plain rollout.
	path := g.Files[0]
	for _, p := range g.Files {
		if !strings.HasSuffix(p, ".zst") {
			path = p
			break
		}
	}
	if err := containedFile(s.Home, path); err != nil {
		return out, err
	}
	r, err := openLines(path)
	if err != nil {
		return out, err
	}
	defer r.Close()
	sc := scanner(io.LimitReader(r, 8<<20))
	total := 0
	for sc.Scan() {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		b := sc.Bytes()
		if gjson.GetBytes(b, "type").String() != "response_item" || gjson.GetBytes(b, "payload.type").String() != "message" {
			continue
		}
		role := gjson.GetBytes(b, "payload.role").String()
		if role != "user" && role != "assistant" {
			continue
		}
		var words []string
		for _, c := range gjson.GetBytes(b, "payload.content").Array() {
			if v := c.Get("text").String(); v != "" {
				words = append(words, v)
			}
		}
		text := strings.Join(words, "\n")
		if text == "" {
			continue
		}
		if len(text) > 50000 {
			text = string([]rune(text)[:min(12000, len([]rune(text)))]) + "\n…"
			out.Truncated = true
		}
		out.Messages = append(out.Messages, Message{role, text})
		total += len(text)
		if len(out.Messages) >= 100 || total > 500000 {
			out.Truncated = true
			break
		}
	}
	// A bounded preview may stop in the middle of a line; never write it back.
	if sc.Err() != nil {
		return out, sc.Err()
	}
	if total == 0 {
		out.Truncated = true
	}
	return out, nil
}

// Marshal is kept here to give manifests one consistent durable JSON format.
func marshal(v any) ([]byte, error) { return json.MarshalIndent(v, "", "  ") }
