package web

import (
	"errors"
	"io"
	"net/http"

	"codex-sessions/internal/accounts"
)

func (s *Server) accountRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/accounts", func(w http.ResponseWriter, r *http.Request) {
		out, err := s.Accounts.List()
		if err != nil {
			problem(w, 400, err.Error())
			return
		}
		reply(w, out)
	})
	mux.HandleFunc("POST /api/accounts/import", s.importAccounts)
	mux.HandleFunc("POST /api/accounts/{action}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if !decode(w, r, &body) {
			return
		}
		var err error
		switch r.PathValue("action") {
		case "refresh":
			// Shutdown waits for rotating OAuth credentials to be saved, even
			// when closing the WebView cancels the originating HTTP request.
			s.mu.Lock()
			if s.closing {
				s.mu.Unlock()
				problem(w, 503, "程序正在退出")
				return
			}
			s.wg.Add(1)
			s.mu.Unlock()
			defer s.wg.Done()
			out, e := s.Accounts.RefreshUsage(r.Context(), body.ID)
			if e != nil {
				problem(w, 400, e.Error())
				return
			}
			reply(w, out)
			return
		case "save-current":
			err = s.Accounts.SaveCurrent()
		case "switch":
			err = s.Accounts.Switch(body.ID)
		case "rename":
			err = s.Accounts.Rename(body.ID, body.Name)
		case "delete":
			err = s.Accounts.Delete(body.ID)
		case "undo":
			err = s.Accounts.Undo()
		default:
			problem(w, 404, "没有此账号操作")
			return
		}
		if err != nil {
			problem(w, 400, err.Error())
			return
		}
		reply(w, map[string]bool{"ok": true})
	})
}

func (s *Server) importAccounts(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	reader, err := r.MultipartReader()
	if err != nil {
		problem(w, 400, "请选择要导入的 JSON 文件")
		return
	}
	var files []accounts.ImportFile
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			problem(w, 400, "无法读取导入文件，批次未保存（总大小最多 32 MiB）")
			return
		}
		if part.FormName() != "files" || part.FileName() == "" {
			part.Close()
			problem(w, 400, "导入内容必须是文件")
			return
		}
		if len(files) >= 200 {
			part.Close()
			problem(w, 400, "每批最多导入 200 个文件")
			return
		}
		data, err := io.ReadAll(io.LimitReader(part, accounts.MaxAuthSize+1))
		name := part.FileName()
		part.Close()
		if err != nil {
			problem(w, 400, "无法读取导入文件")
			return
		}
		// Each invalid file gets its own result; no uploaded credential is written
		// to a multipart temporary file or returned to the browser.
		files = append(files, accounts.ImportFile{Name: name, Data: data})
	}
	if len(files) == 0 {
		problem(w, 400, "请选择至少一个文件")
		return
	}
	results, err := s.Accounts.Import(files)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			problem(w, 400, "导入内容过大")
		} else {
			problem(w, 400, err.Error())
		}
		return
	}
	reply(w, map[string]any{"results": results})
}
