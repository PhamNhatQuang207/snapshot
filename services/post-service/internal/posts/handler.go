package posts

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/PhamNhatQuang207/snapshot/pkg/auth"
	"github.com/google/uuid"
)

// maxBodyBytes bounds request bodies; a 2200-rune caption is at most ~9 KiB of UTF-8.
const maxBodyBytes = 16 << 10

type handler struct {
	store  Store
	media  MediaStore
	logger *slog.Logger
}

// NewHandler returns the post-service HTTP API, including health endpoints.
// Reading posts is public; uploading media and creating posts need a valid login token.
func NewHandler(store Store, media MediaStore, verifier *auth.Verifier, logger *slog.Logger) http.Handler {
	h := &handler{store: store, media: media, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)
	mux.HandleFunc("GET /api/posts", h.list)
	mux.Handle("POST /api/posts", verifier.Require(http.HandlerFunc(h.create)))
	mux.Handle("POST /api/posts/upload-url", verifier.Require(http.HandlerFunc(h.uploadURL)))
	return mux
}

// healthz is the liveness probe: the process is up. It never touches the database,
// so a database outage does not make Kubernetes restart healthy pods.
func (h *handler) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// readyz is the readiness probe: only send traffic here if the database answers.
func (h *handler) readyz(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Ping(r.Context()); err != nil {
		h.logger.WarnContext(r.Context(), "readiness check failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	posts, err := h.store.ListRecent(r.Context(), ListLimit)
	if err != nil {
		h.internalError(w, r, err)
		return
	}
	if posts == nil {
		posts = []Post{}
	}
	writeJSON(w, http.StatusOK, map[string][]Post{"posts": posts})
}

func (h *handler) uploadURL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ContentType string `json:"content_type"`
		SizeBytes   int64  `json:"size_bytes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	ext, err := ValidateUploadRequest(req.ContentType, req.SizeBytes)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	caller, _ := auth.FromContext(r.Context())
	mediaKey := fmt.Sprintf("media/uploads/%s/%s%s", caller.Subject, uuid.NewString(), ext)
	url, err := h.media.PresignUpload(r.Context(), mediaKey, strings.TrimSpace(req.ContentType), req.SizeBytes)
	if err != nil {
		h.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"upload_url": url,
		"media_key":  mediaKey,
	})
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Caption  string `json:"caption"`
		MediaKey string `json:"media_key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	caption := normalizeCaption(req.Caption)
	if err := ValidateCaption(caption); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// The author is always the caller; an author_id in the body is ignored.
	caller, _ := auth.FromContext(r.Context())
	mediaKey := strings.TrimSpace(req.MediaKey)
	if mediaKey != "" {
		if err := ValidateMediaKey(caller.Subject, mediaKey); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		ok, err := h.media.Exists(r.Context(), mediaKey)
		if err != nil {
			h.internalError(w, r, err)
			return
		}
		if !ok {
			writeError(w, http.StatusBadRequest, "uploaded media not found")
			return
		}
	}
	post, err := h.store.Create(r.Context(), caller.Subject, caption, mediaKey)
	if err != nil {
		h.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, post)
}

func (h *handler) internalError(w http.ResponseWriter, r *http.Request, err error) {
	h.logger.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "method", r.Method, "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
