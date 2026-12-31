package server

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/natefinch/lumberjack.v2"

	"firefly/internal/config"
	"firefly/internal/metrics"
	"firefly/internal/store"
)

type Server struct {
	cfg      *config.Config
	cfgPath  string
	st       *store.Store
	m        *metrics.Metrics
	log      *log.Logger
	logFile  *lumberjack.Logger
	mux      *http.ServeMux
	httpSrv  *http.Server
	davSrv   *http.Server
	discConn *net.UDPConn

	vaultMu   sync.RWMutex
	vaultKeys map[string]vaultKey

	storageMu sync.Mutex

	folderMu      sync.Mutex
	folderUnlocks map[string]int64

	dlMu      sync.Mutex
	downloads map[int64]*downloadState
	dlSeq     atomic.Int64

	hls        *hlsManager
	ffmpegPath string
	startedAt  time.Time
}

type vaultKey struct {
	key     []byte
	expires time.Time
}

type downloadState struct {
	Seq         int64  `json:"-"`
	ID          int64  `json:"file_id"`
	OwnerID     int64  `json:"-"`
	Name        string `json:"name"`
	Scope       string `json:"scope"`
	Total       int64  `json:"total"`
	Transferred int64  `json:"transferred"`
	StartAt     int64  `json:"started_at"`
}

// New builds the API server and prepares storage, database and logging.
func New(cfg *config.Config, cfgPath string) (*Server, error) {
	if err := cfg.EnsureDirs(); err != nil {
		return nil, err
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	lj := &lumberjack.Logger{
		Filename:   filepath.Join(cfg.DataDir, "logs", "server.log"),
		MaxSize:    10, // MB
		MaxBackups: 5,
		MaxAge:     14,
		Compress:   true,
	}
	logger := log.New(io.MultiWriter(os.Stdout, lj), "", log.LstdFlags|log.Lmicroseconds)
	s := &Server{
		cfg:       cfg,
		cfgPath:   cfgPath,
		st:        st,
		m:         metrics.New(),
		log:       logger,
		logFile:   lj,
		mux:       http.NewServeMux(),
		vaultKeys:     make(map[string]vaultKey),
		folderUnlocks: make(map[string]int64),
		downloads:     make(map[int64]*downloadState),
		startedAt: time.Now(),
	}
	s.initFFmpeg()
	s.hls = newHLSManager(s)
	if err := s.seed(); err != nil {
		st.Close()
		return nil, err
	}
	s.registerRoutes()
	s.httpSrv = &http.Server{
		Addr:              cfg.Listen,
		Handler:           s.middleware(s.mux),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	return s, nil
}

func (s *Server) initFFmpeg() {
	candidates := []string{s.cfg.FFmpegPath}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(dir, "tools", "ffmpeg.exe"), filepath.Join(dir, "ffmpeg.exe"))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "tools", "ffmpeg.exe"), filepath.Join(wd, "ffmpeg.exe"))
	}
	candidates = append(candidates, "ffmpeg")
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if strings.ContainsAny(c, `/\`) {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				abs, _ := filepath.Abs(c)
				s.ffmpegPath = abs
				return
			}
		} else if p, err := lookPath(c); err == nil {
			s.ffmpegPath = p
			return
		}
	}
}

func lookPath(name string) (string, error) {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
		if st, err := os.Stat(p + ".exe"); err == nil && !st.IsDir() {
			return p + ".exe", nil
		}
	}
	return "", errors.New("not found in PATH")
}

// Run starts the API server and the optional WebDAV listener, blocking until ctx is done.
func (s *Server) Run(ctx context.Context) error {
	errCh := make(chan error, 2)
	s.startDiscovery()
	go func() {
		s.log.Printf("Firefly %s listening on %s (storage=%s, vault=%s, trash=%s, data=%s)", config.Version, s.cfg.Listen, s.cfg.StorageRoot, s.cfg.EffectiveVaultRoot(), s.cfg.EffectiveTrashRoot(), s.cfg.DataDir)
		if err := s.httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	if s.cfg.WebDAV.Enabled {
		davHandler := s.webdavHandler()
		s.davSrv = &http.Server{
			Addr:              s.cfg.WebDAV.Listen,
			Handler:           davHandler,
			ReadHeaderTimeout: 15 * time.Second,
			IdleTimeout:       120 * time.Second,
		}
		go func() {
			s.log.Printf("WebDAV listening on %s (normal files only)", s.cfg.WebDAV.Listen)
			if err := s.davSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}()
	} else {
		s.log.Printf("WebDAV disabled by configuration")
	}

	select {
	case <-ctx.Done():
	case err := <-errCh:
		s.log.Printf("fatal listener error: %v", err)
		s.Shutdown()
		return err
	}
	return nil
}

func (s *Server) Shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_ = s.httpSrv.Shutdown(ctx)
	if s.davSrv != nil {
		_ = s.davSrv.Shutdown(ctx)
	}
	if s.discConn != nil {
		_ = s.discConn.Close()
	}
	if s.hls != nil {
		s.hls.Close()
	}
	s.log.Printf("Firefly stopped")
	if s.logFile != nil {
		_ = s.logFile.Close()
	}
	_ = s.st.Close()
}
