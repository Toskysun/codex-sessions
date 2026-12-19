package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	"codex-sessions/internal/accounts"
	"codex-sessions/internal/store"
)

//go:embed assets/*
var assets embed.FS

type Job struct {
	ID      string         `json:"id"`
	Total   int            `json:"total"`
	Done    bool           `json:"done"`
	Results []store.Result `json:"results"`
}

type Server struct {
	Store       *store.Store
	Accounts    *accounts.Manager
	Token, Host string
	mu          sync.Mutex
	job         *Job
	busy        bool
	closing     bool
	wg          sync.WaitGroup
	ctx         context.Context
}

func New(ctx context.Context, s *store.Store, host string) (*Server, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return &Server{Store: s, Accounts: accounts.New(s.Home, s.Data), Token: hex.EncodeToString(b), Host: host, ctx: ctx}, nil
}

func (s *Server) Wait() {
	s.mu.Lock()
	s.closing = true
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.accountRoutes(mux)
	root, _ := fs.Sub(assets, "assets")
	mux.Handle("GET /", http.FileServer(http.FS(root)))
	mux.HandleFunc("GET /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		out, err := s.Store.List(r.Context())
		if err != nil {
			problem(w, 400, err.Error())
			return
		}
		reply(w, out)
	})
	mux.HandleFunc("GET /api/preview", func(w http.ResponseWriter, r *http.Request) {
		out, err := s.Store.Preview(r.Context(), r.URL.Query().Get("id"))
		if err != nil {
			problem(w, 400, err.Error())
			return
		}
		reply(w, out)
	})
	mux.HandleFunc("POST /api/codex/stop", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Confirm bool `json:"confirm"`
		}
		if !decode(w, r, &body) {
			return
		}
		if !body.Confirm {
			problem(w, 400, "请先确认结束 Codex 进程")
			return
		}
		result, err := stopCodex(r.Context())
		if err != nil {
			problem(w, 500, err.Error())
			return
		}
		reply(w, result)
	})
	mux.HandleFunc("POST /api/resume", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID       string `json:"id"`
			NoDaemon bool   `json:"noDaemon"`
		}
		if !decode(w, r, &body) {
			return
		}
		out, err := s.Store.Preview(r.Context(), body.ID)
		if err == nil {
			err = launchResume(s.Store.Home, out.Session.Cwd, out.Session.ID, body.NoDaemon)
		}
		if err != nil {
			problem(w, 400, err.Error())
			return
		}
		reply(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/convert", s.convert)
	mux.HandleFunc("GET /api/job", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.job == nil || r.URL.Query().Get("id") != s.job.ID {
			problem(w, 404, "操作记录不存在")
			return
		}
		reply(w, s.job)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Cache-Control", "no-store")
		if r.Host != s.Host {
			problem(w, 403, "Invalid Host")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) != 1 {
				problem(w, 401, "请使用程序启动时给出的完整链接打开页面")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+s.Host {
				problem(w, 403, "Invalid Origin")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		problem(w, 400, err.Error())
		return false
	}
	if err := d.Decode(new(any)); err != io.EOF {
		problem(w, 400, "请求必须只有一个 JSON 对象")
		return false
	}
	return true
}

func (s *Server) start(w http.ResponseWriter, total int, work func(func(store.Result))) {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		problem(w, 503, "程序正在退出")
		return
	}
	if s.busy {
		s.mu.Unlock()
		problem(w, 409, "另一个操作正在执行，请等待完成")
		return
	}
	s.busy = true
	id := fmt.Sprintf("%d", time.Now().UnixNano())
	s.job = &Job{ID: id, Total: total, Results: []store.Result{}}
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		defer func() { s.mu.Lock(); s.busy = false; s.job.Done = true; s.mu.Unlock() }()
		work(func(result store.Result) { s.mu.Lock(); s.job.Results = append(s.job.Results, result); s.mu.Unlock() })
	}()
	w.WriteHeader(http.StatusAccepted)
	reply(w, map[string]string{"id": id})
}

func (s *Server) convert(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
		To  string   `json:"to"`
	}
	if !decode(w, r, &body) {
		return
	}
	if len(body.IDs) == 0 || len(body.IDs) > 10000 {
		problem(w, 400, "请选择 1 至 10000 条会话")
		return
	}
	seen := map[string]bool{}
	for _, id := range body.IDs {
		if seen[id] {
			problem(w, 400, "重复会话编号")
			return
		}
		seen[id] = true
	}
	s.start(w, len(body.IDs), func(report func(store.Result)) {
		for _, id := range body.IDs {
			report(s.Store.Convert(s.ctx, id, body.To))
		}
	})
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
func problem(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
