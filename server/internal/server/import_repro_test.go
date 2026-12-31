package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"firefly/internal/config"
)

func TestImportScanNoDuplicateAfterDiskMove(t *testing.T) {
	base := t.TempDir()
	storage := filepath.Join(base, "storage")
	dataDir := filepath.Join(base, "data")
	cfg := &config.Config{Listen: "127.0.0.1:0", StorageRoot: storage, DataDir: dataDir}
	s, err := New(cfg, filepath.Join(base, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	// Disk layout: user 1 / "huatu" / ("lastest" and "gallery").
	must(os.MkdirAll(filepath.Join(storage, "1", "huatu", "lastest", "gallery"), 0o755))
	writeFile := func(rel, body string) (string, int) {
		p := filepath.Join(storage, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(body))
		return hex.EncodeToString(sum[:]), len(body)
	}
	xsha, xsize := writeFile("1/huatu/lastest/gallery/x.jpg", "hello image data")
	ysha, ysize := writeFile("1/huatu/lastest/y.jpg", "second file content")

	now := time.Now().Unix()
	insert := func(q string, args ...any) int64 {
		res, err := s.st.DB.Exec(q, args...)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	huatu := insert(`INSERT INTO files(owner_id,scope,name,is_dir,storage_path,created_at,updated_at) VALUES(1,'normal','huatu',1,'1/huatu',?,?)`, now, now)
	_ = insert(`INSERT INTO files(owner_id,scope,parent_id,name,is_dir,storage_path,created_at,updated_at) VALUES(1,'normal',?,'lastest',1,'1/huatu/lastest',?,?)`, huatu, now, now)
	// Old virtual folders whose physical directories no longer exist.
	_ = insert(`INSERT INTO files(owner_id,scope,parent_id,name,is_dir,storage_path,created_at,updated_at) VALUES(1,'normal',?,'gallery',1,'',?,?)`, huatu, now, now)
	_ = insert(`INSERT INTO files(owner_id,scope,parent_id,name,is_dir,storage_path,created_at,updated_at) VALUES(1,'normal',?,'oldroot',1,'',?,?)`, huatu, now, now)

	sess := "testtoken"
	insert(`INSERT INTO sessions(id,user_id,expires_at,created_at) VALUES(?,1,?,?)`, sha256Hex([]byte(sess)), now+3600, now)

	callImport := func() map[string]any {
		req := httptest.NewRequest("POST", "/api/system/import", bytes.NewReader([]byte("{}")))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: sess})
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("import resp %d: %s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	// First import on a fresh disk: nothing to import, stale virtual folder gone.
	out := callImport()
	t.Logf("first import: %v", out)
	if got := countRows(t, s, `SELECT COUNT(*) FROM files WHERE owner_id=1 AND name='oldroot'`); got != 0 {
		t.Fatalf("pruned virtual folder oldroot still present")
	}

	// Re-create the old incident state: stale virtual folder under huatu with a
	// file row pointing at the canonical blob left in place at lastest/y.jpg.
	_ = insert(`INSERT INTO blobs(owner_id,scope,sha256,size,ref_count,storage_path,encrypted,created_at) VALUES(1,'normal',?,?,1,'1/huatu/lastest/y.jpg',0,?) ON CONFLICT(owner_id,scope,sha256) DO NOTHING`, ysha, ysize, now)
	_ = insert(`INSERT INTO blobs(owner_id,scope,sha256,size,ref_count,storage_path,encrypted,created_at) VALUES(1,'normal',?,?,1,'1/huatu/lastest/gallery/x.jpg',0,?) ON CONFLICT(owner_id,scope,sha256) DO NOTHING`, xsha, xsize, now)
	oldRoot := insert(`INSERT INTO files(owner_id,scope,parent_id,name,is_dir,storage_path,created_at,updated_at) VALUES(1,'normal',?,'oldroot',1,'',?,?)`, huatu, now, now)
	insert(`INSERT INTO files(owner_id,scope,parent_id,name,is_dir,size,sha256,blob_id,storage_path,created_at,updated_at) VALUES(1,'normal',?,'y.jpg',0,?,?,?,'1/huatu/lastest/y.jpg',?,?)`, oldRoot, ysize, ysha, ysha, now, now)
	// Second scenario: a virtual "stale" folder whose row keeps the old physical
	// path of a file that has been moved on disk.
	_ = insert(`INSERT INTO files(owner_id,scope,parent_id,name,is_dir,storage_path,created_at,updated_at) VALUES(1,'normal',?,'stale',1,'',?,?)`, huatu, now, now)

	out = callImport()
	t.Logf("second import: %v", out)
	// oldroot was virtual (empty storage_path) so prune keeps it; it only holds
	// a row pointing at an existing blob file (storage_path tracked) and must
	// not be duplicated by the scan.
	if got := countRows(t, s, `SELECT COUNT(*) FROM files WHERE owner_id=1 AND name='y.jpg'`); got != 1 {
		t.Fatalf("y.jpg row count = %d, want 1 (no duplicate for file already tracked by storage_path)", got)
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM files WHERE owner_id=1 AND name='gallery' AND is_dir=1`); got != 1 {
		t.Fatalf("gallery dir count = %d, want 1", got)
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM files WHERE owner_id=1 AND name='x.jpg'`); got != 1 {
		t.Fatalf("x.jpg row count = %d, want 1", got)
	}
	// Re-import must be a no-op (idempotent).
	out = callImport()
	t.Logf("third import: %v", out)
	if got := countRows(t, s, `SELECT COUNT(*) FROM files WHERE owner_id=1 AND is_dir=0`); got != 2 {
		t.Fatalf("file rows after re-import = %d, want 2", got)
	}
}

func countRows(t *testing.T, s *Server, q string, args ...any) int {
	t.Helper()
	var n int
	if err := s.st.DB.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
