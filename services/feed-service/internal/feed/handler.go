package feed

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const maxBodyBytes = 16 << 10

type handler struct {
	store     Store
	followers FollowerFetcher
	posts     PostHydrator
	logger    *slog.Logger
}

// NewHandler returns the feed-service HTTP API, including health endpoints.
func NewHandler(store Store, followers FollowerFetcher, posts PostHydrator, logger *slog.Logger) http.Handler {
	h := &handler{
		store:     store,
		followers: followers,
		posts:     posts,
		logger:    logger,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)
	mux.HandleFunc("GET /api/feed", h.getFeed)
	mux.HandleFunc("POST /api/feed/fanout", h.fanout)
	return mux
}

func (h *handler) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *handler) readyz(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Ping(r.Context()); err != nil {
		h.logger.Warn("readiness check failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "redis unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (h *handler) getFeed(w http.ResponseWriter, r *http.Request) {
	userID := strings.TrimSpace(r.URL.Query().Get("user_id"))
	if userID == "" {
		writeError(w, http.StatusBadRequest, "user_id is required")
		return
	}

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
			h.logger.Warn("upstream post-service timed out", "err", err)
			writeError(w, http.StatusGatewayTimeout, "upstream post-service timed out")
			return
		}
		h.logger.Error("upstream post-service failed", "err", err)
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

// fanout is a temporary Milestone 2A trigger called after creating a post;
// Milestone 2B replaces this with an SNS/SQS event consumer.
func (h *handler) fanout(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AuthorID string `json:"author_id"`
		PostID   string `json:"post_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	authorID := strings.TrimSpace(req.AuthorID)
	postID := strings.TrimSpace(req.PostID)
	if authorID == "" || postID == "" {
		writeError(w, http.StatusBadRequest, "author_id and post_id are required")
		return
	}

	followerIDs, err := h.followers.GetFollowers(r.Context(), authorID)
	if err != nil {
		switch {
		case status.Code(err) == codes.InvalidArgument:
			writeError(w, http.StatusBadRequest, "invalid author_id")
		case isTimeoutErr(err):
			h.logger.Warn("upstream user-service timed out", "err", err)
			writeError(w, http.StatusGatewayTimeout, "upstream user-service timed out")
		default:
			h.logger.Error("upstream user-service failed", "err", err)
			writeError(w, http.StatusBadGateway, "upstream user-service unavailable")
		}
		return
	}

	if err := h.store.PushToFeeds(r.Context(), followerIDs, postID, MaxFeedLen); err != nil {
		h.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"fanned_out_to": len(followerIDs)})
}

func isTimeoutErr(err error) bool {
	return status.Code(err) == codes.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded)
}

func (h *handler) internalError(w http.ResponseWriter, r *http.Request, err error) {
	h.logger.Error("request failed", "path", r.URL.Path, "method", r.Method, "err", err)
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
