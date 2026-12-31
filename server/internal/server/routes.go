package server

import "os"

func osStat(path string) (os.FileInfo, error) { return os.Stat(path) }

func (s *Server) registerRoutes() {
	// Public / auth
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /metrics", s.handlePrometheus)
	s.mux.HandleFunc("GET /api/admin/metrics", s.handleAdminMetrics)
	s.mux.HandleFunc("GET /api/admin/status", s.handleAdminMetrics)
	s.mux.HandleFunc("POST /api/auth/register", s.handleRegister)
	s.mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	s.mux.HandleFunc("GET /api/auth/me", s.handleMe)
	s.mux.HandleFunc("POST /api/auth/send-code", s.handleSendEmailCode)
	s.mux.HandleFunc("POST /api/auth/reset-password", s.handleResetPassword)
	s.mux.HandleFunc("POST /api/account/email", s.handleBindEmail)
	s.mux.HandleFunc("POST /api/account/password", s.handleChangePassword)
	s.mux.HandleFunc("GET /api/config", s.handleClientConfig)

	// Files
	s.mux.HandleFunc("GET /api/files", s.handleListFiles)
	s.mux.HandleFunc("POST /api/folders", s.handleCreateFolder)
	s.mux.HandleFunc("GET /api/files/{id}/path", s.handleFilePath)
	s.mux.HandleFunc("PATCH /api/files/{id}", s.handleRenameFile)
	s.mux.HandleFunc("POST /api/files/{id}/move", s.handleMoveFile)
	s.mux.HandleFunc("POST /api/files/{id}/copy", s.handleCopyFile)
	s.mux.HandleFunc("POST /api/files/{id}/hide", s.handleHideFile)
	s.mux.HandleFunc("POST /api/files/{id}/unhide", s.handleUnhideFile)
	s.mux.HandleFunc("POST /api/files/{id}/trash", s.handleTrashFile)
	s.mux.HandleFunc("POST /api/files/{id}/access-password", s.handleSetFolderPassword)
	s.mux.HandleFunc("DELETE /api/files/{id}/access-password", s.handleClearFolderPassword)
	s.mux.HandleFunc("POST /api/files/{id}/access-password/unlock", s.handleUnlockFolder)
	s.mux.HandleFunc("GET /api/files/{id}/download", s.handleDownload)
	s.mux.HandleFunc("GET /api/files/{id}/thumbnail", s.handleThumbnail)
	s.mux.HandleFunc("GET /api/files/{id}/content", s.handleGetContent)
	s.mux.HandleFunc("PUT /api/files/{id}/content", s.handleSaveContent)
	s.mux.HandleFunc("DELETE /api/files/{id}/permanent", s.handleDeletePermanent)

	// Trash
	s.mux.HandleFunc("POST /api/trash/{id}/restore", s.handleRestoreFile)
	s.mux.HandleFunc("DELETE /api/trash/{id}", s.handleDeletePermanent)
	s.mux.HandleFunc("POST /api/trash/empty", s.handleEmptyTrash)

	// Upload pipeline
	s.mux.HandleFunc("POST /api/upload/check", s.handleUploadCheck)
	s.mux.HandleFunc("POST /api/upload/init", s.handleUploadInit)
	s.mux.HandleFunc("PUT /api/upload/{sid}/chunk/{index}", s.handleUploadChunk)
	s.mux.HandleFunc("GET /api/upload/{sid}/chunk/{index}", s.handleUploadChunkStatus)
	s.mux.HandleFunc("POST /api/upload/{sid}/complete", s.handleUploadComplete)
	s.mux.HandleFunc("DELETE /api/upload/{sid}", s.handleUploadAbort)

	// Shares
	s.mux.HandleFunc("POST /api/shares", s.handleCreateShare)
	s.mux.HandleFunc("GET /api/shares", s.handleListShares)
	s.mux.HandleFunc("DELETE /api/shares/{id}", s.handleDeleteShare)

	// Vault
	s.mux.HandleFunc("POST /api/vault/unlock", s.handleVaultUnlock)
	s.mux.HandleFunc("POST /api/vault/lock", s.handleVaultLock)
	s.mux.HandleFunc("GET /api/vault/status", s.handleVaultStatus)

	// Media extras
	s.mux.HandleFunc("POST /api/files/{id}/hls", s.handleHLSCreate)
	s.mux.HandleFunc("GET /api/hls/{sid}/{file}", s.handleHLSGet)

	// System
	s.mux.HandleFunc("GET /api/system/stats", s.handleSystemStats)
	s.mux.HandleFunc("GET /api/system/capabilities", s.handleCapabilities)
	s.mux.HandleFunc("POST /api/system/import", s.handleImportLocal)
	s.mux.HandleFunc("POST /api/system/reconcile", s.handleReconcileLocal)

	// Public share links
	s.mux.HandleFunc("GET /s/{token}", s.handleShareGet)
	s.mux.HandleFunc("POST /s/{token}", s.handleSharePost)

	// Embedded SPA
	s.mux.HandleFunc("/", s.handleSPA)
}
