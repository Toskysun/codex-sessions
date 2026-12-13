package store

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

var providerID = regexp.MustCompile(`^[0-9A-Za-z_.-]{1,64}$`)
var safeID = regexp.MustCompile(`^[0-9A-Za-z_-]{1,160}$`)
var ErrActive = errors.New("会话在最近一分钟仍有写入，请关闭会话后稍等再试")

type SavedFile struct {
	Path     string    `json:"path"`
	Copy     string    `json:"copy"`
	Before   string    `json:"before"`
	After    string    `json:"after"`
	Mode     uint32    `json:"mode"`
	Modified time.Time `json:"modified"`
}

type SavedDB struct {
	Path   string  `json:"path"`
	Before *string `json:"before"`
}

type Backup struct {
	ID        string      `json:"id"`
	SessionID string      `json:"session_id"`
	Title     string      `json:"title"`
	Home      string      `json:"home"`
	From      string      `json:"from"`
	To        string      `json:"to"`
	At        time.Time   `json:"at"`
	Status    string      `json:"status"`
	Error     string      `json:"error,omitempty"`
	Files     []SavedFile `json:"files"`
	Databases []SavedDB   `json:"databases"`
}

type Result struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type staged struct {
	file SavedFile
	temp string
}
type dbTxn struct {
	saved     SavedDB
	db        *sql.DB
	tx        *sql.Tx
	committed bool
}

func (s *Store) Convert(ctx context.Context, id, to string) Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := Result{ID: id, Status: "failed"}
	if !providerID.MatchString(to) {
		result.Error = "无效的目标 provider"
		return result
	}
	g, ok := s.sessions[id]
	if !ok {
		result.Error = "找不到会话，请刷新列表"
		return result
	}
	if g.Conflict {
		result.Error = "会话文件或数据库中的 provider 不一致，请先检查"
		return result
	}
	if g.Provider == to {
		result.Status = "skipped"
		return result
	}
	for _, p := range g.Files {
		if err := containedFile(s.Home, p); err != nil {
			result.Error = err.Error()
			return result
		}
		fi, err := os.Stat(p)
		if err != nil {
			result.Error = err.Error()
			return result
		}
		if time.Since(fi.ModTime()) < time.Minute {
			result.Status = "skipped"
			result.Error = ErrActive.Error()
			return result
		}
		m, err := metadata(p)
		if err != nil || m.ID != id || m.Provider != g.Provider {
			result.Error = "会话自上次加载后已改变，请刷新列表"
			return result
		}
	}
	paths, err := s.databases()
	if err != nil {
		result.Error = err.Error()
		return result
	}
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		result.Error = err.Error()
		return result
	}
	key := time.Now().UTC().Format("20060102T150405") + "-" + hex.EncodeToString(random)
	dir := filepath.Join(s.Data, "backups", key)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		result.Error = err.Error()
		return result
	}
	b := Backup{ID: key, SessionID: id, Title: g.Title, Home: s.Home, From: g.Provider, To: to, At: time.Now().UTC(), Status: "prepared", Files: []SavedFile{}, Databases: []SavedDB{}}
	var stages []staged
	defer func() {
		for _, st := range stages {
			os.Remove(st.temp)
		}
	}()
	for i, p := range g.Files {
		if ctx.Err() != nil {
			result.Error = ctx.Err().Error()
			return result
		}
		st, err := stageProvider(p, to, dir, fmt.Sprintf("%d.backup", i))
		if err != nil {
			result.Error = err.Error()
			return result
		}
		stages = append(stages, st)
		b.Files = append(b.Files, st.file)
	}
	txs, err := beginChanges(ctx, paths, id, g.Provider, to)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	defer closeTxs(txs)
	for _, t := range txs {
		b.Databases = append(b.Databases, t.saved)
	}
	if err := saveBackup(dir, b); err != nil {
		result.Error = err.Error()
		return result
	}
	// Recheck the original bytes after staging. An editor may have resumed a
	// conversation while a large rollout was being copied.
	for _, st := range stages {
		fi, e := os.Stat(st.file.Path)
		h, err := digest(st.file.Path)
		if e != nil || err != nil || h != st.file.Before || !fi.ModTime().Equal(st.file.Modified) || time.Since(fi.ModTime()) < time.Minute {
			b.Status = "failed"
			b.Error = "文件在转换准备期间改变，未执行转换"
			_ = saveBackup(dir, b)
			result.Error = b.Error
			return result
		}
	}
	var applied []SavedFile
	for _, st := range stages {
		if ctx.Err() != nil {
			err = ctx.Err()
			break
		}
		if err = os.Rename(st.temp, st.file.Path); err != nil {
			break
		}
		applied = append(applied, st.file)
	}
	if err == nil {
		for _, t := range txs {
			if err = t.tx.Commit(); err != nil {
				break
			}
			t.committed = true
		}
	}
	if err != nil {
		closeTxs(txs)
		recoveryErr := recoverFiles(dir, applied)
		dbErr := compensate(txs, id, to)
		b.Status = "failed"
		b.Error = errors.Join(err, recoveryErr, dbErr).Error()
		if recoveryErr != nil || dbErr != nil {
			b.Status = "attention"
		}
		_ = saveBackup(dir, b)
		result.Error = b.Error
		return result
	}
	b.Status = "committed"
	if err := saveBackup(dir, b); err != nil {
		result.Error = "转换已执行，但操作记录未完成保存：" + err.Error()
		return result
	}
	for _, p := range g.Files {
		delete(s.cache, p)
	}
	g.Provider = to
	s.sessions[id] = g
	result.Status = "success"
	return result
}

// setMetaProvider retains magpie's byte-preserving replacement for an
// existing field. Missing fields are inserted so legacy openai sessions can
// actually be moved to custom too.
func setMetaProvider(line []byte, to string) ([]byte, error) {
	if !gjson.ValidBytes(line) {
		return nil, errors.New("会话包含无效 JSON，已停止转换")
	}
	if gjson.GetBytes(line, "type").String() != "session_meta" {
		return line, nil
	}
	r := gjson.GetBytes(line, "payload.model_provider")
	if r.Exists() {
		if r.Type != gjson.String || r.Index <= 0 {
			return nil, errors.New("无效的 model_provider")
		}
		if r.Str == to {
			return line, nil
		}
		val, _ := json.Marshal(to)
		out := append([]byte{}, line[:r.Index]...)
		out = append(out, val...)
		return append(out, line[r.Index+len(r.Raw):]...), nil
	}
	return sjson.SetBytes(line, "payload.model_provider", to)
}

func rawLines(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i+1], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func stageProvider(path, to, dir, copyName string) (staged, error) {
	var st staged
	fi, err := os.Stat(path)
	if err != nil {
		return st, err
	}
	before, err := digest(path)
	if err != nil {
		return st, err
	}
	if err = copyFile(path, filepath.Join(dir, copyName), 0o600, fi.ModTime()); err != nil {
		return st, err
	}
	// Ensure the backup is the exact file whose hash was recorded.
	if h, e := digest(filepath.Join(dir, copyName)); e != nil || h != before {
		return st, errors.New("会话在备份时发生改变，请刷新后重试")
	}
	r, err := openLines(path)
	if err != nil {
		return st, err
	}
	defer r.Close()
	f, err := os.CreateTemp(filepath.Dir(path), ".codex-sessions-*")
	if err != nil {
		return st, err
	}
	good := false
	defer func() {
		f.Close()
		if !good {
			os.Remove(f.Name())
		}
	}()
	var w io.Writer = f
	var z *zstd.Encoder
	if strings.HasSuffix(path, ".zst") {
		z, err = zstd.NewWriter(f)
		if err != nil {
			return st, err
		}
		defer z.Close()
		w = z
	}
	bw := bufio.NewWriterSize(w, 64<<10)
	sc := scanner(r)
	sc.Split(rawLines)
	for sc.Scan() {
		out, err := setMetaProvider(sc.Bytes(), to)
		if err != nil {
			return st, err
		}
		if _, err = bw.Write(out); err != nil {
			return st, err
		}
	}
	if err = sc.Err(); err != nil {
		return st, err
	}
	if err = bw.Flush(); err != nil {
		return st, err
	}
	if z != nil {
		if err = z.Close(); err != nil {
			return st, err
		}
	}
	if err = f.Chmod(fi.Mode().Perm()); err != nil {
		return st, err
	}
	if err = f.Sync(); err != nil {
		return st, err
	}
	if err = f.Close(); err != nil {
		return st, err
	}
	if err = os.Chtimes(f.Name(), fi.ModTime(), fi.ModTime()); err != nil {
		return st, err
	}
	after, err := digest(f.Name())
	if err != nil {
		return st, err
	}
	st = staged{SavedFile{Path: path, Copy: copyName, Before: before, After: after, Mode: uint32(fi.Mode().Perm()), Modified: fi.ModTime()}, f.Name()}
	good = true
	return st, nil
}

func copyFile(from, to string, mode os.FileMode, modified time.Time) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err = io.Copy(out, in); err != nil {
		return err
	}
	if err = out.Sync(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	return os.Chtimes(to, modified, modified)
}

func saveBackup(dir string, b Backup) error {
	data, err := marshal(b)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".manifest-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = f.Chmod(0o600); err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, "manifest.json"))
}

func beginChanges(ctx context.Context, paths []string, id, from, to string) ([]*dbTxn, error) {
	var txs []*dbTxn
	fail := func(err error) ([]*dbTxn, error) { closeTxs(txs); return nil, err }
	for _, p := range paths {
		db, err := openDB(p, false)
		if err != nil {
			return fail(err)
		}
		t := &dbTxn{db: db, saved: SavedDB{Path: p}}
		txs = append(txs, t)
		t.tx, err = db.BeginTx(ctx, nil)
		if err != nil {
			return fail(err)
		}
		var n int
		if err = t.tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='threads'`).Scan(&n); err != nil {
			return fail(err)
		}
		if n == 0 {
			t.tx.Rollback()
			db.Close()
			txs = txs[:len(txs)-1]
			continue
		}
		var v sql.NullString
		err = t.tx.QueryRowContext(ctx, `SELECT model_provider FROM threads WHERE id=?`, id).Scan(&v)
		if err == sql.ErrNoRows {
			t.tx.Rollback()
			db.Close()
			txs = txs[:len(txs)-1]
			continue
		}
		if err != nil {
			return fail(err)
		}
		actual := v.String
		if !v.Valid || actual == "" {
			actual = "openai"
		}
		if actual != from {
			return fail(errors.New("数据库中的 provider 已改变，请刷新列表"))
		}
		if v.Valid {
			value := v.String
			t.saved.Before = &value
		}
		res, err := t.tx.ExecContext(ctx, `UPDATE threads SET model_provider=? WHERE id=? AND model_provider IS ?`, to, id, v)
		if err != nil {
			return fail(err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return fail(errors.New("数据库线程并发改变"))
		}
	}
	return txs, nil
}

func closeTxs(txs []*dbTxn) {
	for _, t := range txs {
		if t.tx != nil {
			_ = t.tx.Rollback()
		}
		_ = t.db.Close()
	}
}

func compensate(txs []*dbTxn, id, to string) error {
	var errs []error
	for _, t := range txs {
		if !t.committed {
			continue
		}
		db, err := openDB(t.saved.Path, false)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var before any
		if t.saved.Before != nil {
			before = *t.saved.Before
		}
		res, err := db.Exec(`UPDATE threads SET model_provider=? WHERE id=? AND model_provider=?`, before, id, to)
		if err == nil {
			if n, _ := res.RowsAffected(); n != 1 {
				err = errors.New("数据库回滚发生冲突")
			}
		}
		if err != nil {
			errs = append(errs, err)
		}
		db.Close()
	}
	return errors.Join(errs...)
}

func recoverFiles(dir string, files []SavedFile) error {
	var errs []error
	for _, f := range files {
		h, err := digest(f.Path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if h == f.Before {
			continue
		}
		if h != f.After {
			errs = append(errs, fmt.Errorf("%s 已被其他程序修改，停止回滚；原始副本已保留", f.Path))
			continue
		}
		if err = replaceCopy(filepath.Join(dir, f.Copy), f.Path, os.FileMode(f.Mode), f.Modified); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func replaceCopy(from, to string, mode os.FileMode, modified time.Time) error {
	f, err := os.CreateTemp(filepath.Dir(to), ".codex-rollback-*")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	defer os.Remove(name)
	if err = copyFile(from, name, mode, modified); err != nil {
		return err
	}
	return os.Rename(name, to)
}
