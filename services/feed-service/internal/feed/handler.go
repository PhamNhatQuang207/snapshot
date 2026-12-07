package feed

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/PhamNhatQuang207/snapshot/pkg/auth"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type handler struct {
	store  Store
	posts  PostHydrator
	logger *slog.Logger
}

// NewHandler returns the feed-service HTTP API, including health endpoints.
// The feed route needs a valid login token and always returns the caller's own feed.
func NewHandler(store Store, posts PostHydrator, verifier *auth.Verifier, logger *slog.Logger) http.Handler {
	h := &handler{
		store:  store,
		posts:  posts,
		logger: logger,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)
	mux.Handle("GET /api/feed", verifier.Require(http.HandlerFunc(h.getFeed)))
	return mux
}

func (h *handler) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *handler) readyz(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Ping(r.Context()); err != nil {
		h.logger.WarnContext(r.Context(), "readiness check failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "redis unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (h *handler) getFeed(w http.ResponseWriter, r *http.Request) {
	// Always the caller's own feed; a user_id in the query is ignored.
	caller, _ := auth.FromContext(r.Context())
	userID := caller.Subject

	ids, err := h.store.ListPostIDs(r.Context(), userID, DefaultFeedLimit)
	if err != nil {
		h.internalError(w, r, err)
		return
	}
	if len(ids) == 0 {
		writeJSON(w, http.StatusOK, map[string][]Post{"posts": {}})
		return
	}

	hydrated, err := h.posts.GetPosts(r.Context(), ids)
	if err != nil {
		if isTimeoutErr(err) {
			h.logger.WarnContext(r.Context(), "upstream post-service timed out", "err", err)
			writeError(w, http.StatusGatewayTimeout, "upstream post-service timed out")
			return
		}
		h.logger.ErrorContext(r.Context(), "upstream post-service failed", "err", err)
		writeError(w, http.StatusBadGateway, "upstream post-service unavailable")
		return
	}

	byID := make(map[string]Post, len(hydrated))
	for _, p := range hydrated {
		byID[p.ID] = p
	}
	ordered := make([]Post, 0, len(hydrated))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if p, ok := byID[id]; ok {
			ordered = append(ordered, p)
		}
	}
	writeJSON(w, http.StatusOK, map[string][]Post{"posts": ordered})
}

func isTimeoutErr(err error) bool {
	return status.Code(err) == codes.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded)
}

func (h *handler) internalError(w http.ResponseWriter, r *http.Request, err error) {
	h.logger.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "method", r.Method, "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

func writeError(w http.ResponseWriter, statusCode int, msg string) {
	writeJSON(w, statusCode, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, statusCode int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(v)
}
