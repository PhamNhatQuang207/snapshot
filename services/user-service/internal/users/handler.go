package users

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/PhamNhatQuang207/snapshot/pkg/auth"
	"github.com/google/uuid"
)

const publishTimeout = 2 * time.Second

type handler struct {
	store     Store
	publisher EventPublisher
	logger    *slog.Logger
}

// NewHandler returns the user-service HTTP API, including health endpoints. Routes that act as
// the caller need a valid login token; reading profiles and follower lists stays public.
func NewHandler(store Store, publisher EventPublisher, verifier *auth.Verifier, logger *slog.Logger) http.Handler {
	h := &handler{store: store, publisher: publisher, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)
	mux.HandleFunc("GET /api/users", h.listUsers)
	mux.HandleFunc("GET /api/users/{id}", h.getUser)
	mux.HandleFunc("GET /api/users/{id}/followers", h.listFollowers)
	mux.Handle("GET /api/me", verifier.Require(http.HandlerFunc(h.me)))
	mux.Handle("POST /api/users/{id}/follow", verifier.Require(http.HandlerFunc(h.follow)))
	mux.Handle("DELETE /api/users/{id}/follow", verifier.Require(http.HandlerFunc(h.unfollow)))
	return mux
}

func (h *handler) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *handler) readyz(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Ping(r.Context()); err != nil {
		h.logger.WarnContext(r.Context(), "readiness check failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (h *handler) listUsers(w http.ResponseWriter, r *http.Request) {
	list, err := h.store.ListUsers(r.Context(), ListLimit)
	if err != nil {
		h.internalError(w, r, err)
		return
	}
	if list == nil {
		list = []User{}
	}
	writeJSON(w, http.StatusOK, map[string][]User{"users": list})
}

// me returns the caller's profile, creating it the first time this login is seen.
func (h *handler) me(w http.ResponseWriter, r *http.Request) {
	if u, ok := h.ensureCaller(w, r); ok {
		writeJSON(w, http.StatusOK, u)
	}
}

// ensureCaller makes sure the token's user has a profile. On failure it has already written
// the error response and returns false.
func (h *handler) ensureCaller(w http.ResponseWriter, r *http.Request) (User, bool) {
	id, _ := auth.FromContext(r.Context())
	username, displayName, err := ProfileFromToken(id.Username)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return User{}, false
	}
	u, err := h.store.EnsureUser(r.Context(), id.Subject, username, displayName)
	if err != nil {
		if errors.Is(err, ErrUsernameTaken) {
			writeError(w, http.StatusConflict, err.Error())
			return User{}, false
		}
		h.internalError(w, r, err)
		return User{}, false
	}
	return u, true
}

func (h *handler) getUser(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, ErrInvalidID.Error())
		return
	}
	u, err := h.store.GetUser(r.Context(), id)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidID):
			writeError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		default:
			h.internalError(w, r, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (h *handler) listFollowers(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, ErrInvalidID.Error())
		return
	}
	ids, err := h.store.ListFollowerIDs(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrInvalidID) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		h.internalError(w, r, err)
		return
	}
	if ids == nil {
		ids = []string{}
	}
	writeJSON(w, http.StatusOK, map[string][]string{"follower_ids": ids})
}

func (h *handler) follow(w http.ResponseWriter, r *http.Request) {
	followeeID := strings.TrimSpace(r.PathValue("id"))
	// The follower is always the caller; any follower_id in the request is ignored.
	caller, ok := h.ensureCaller(w, r)
	if !ok {
		return
	}
	followerID := caller.ID
	createdAt, created, err := h.store.Follow(r.Context(), followerID, followeeID)
	if err != nil {
		h.writeFollowError(w, r, err)
		return
	}
	if created {
		event := NewUserFollowed(uuid.NewString(), followerID, followeeID, createdAt)
		// Decouple from client disconnect after the DB commit, bounded to 2s total including SDK retries.
		pubCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), publishTimeout)
		defer cancel()
		if err := h.publisher.Publish(pubCtx, event); err != nil {
			h.logger.ErrorContext(pubCtx, "publish follow event failed", "event_id", event.ID, "event_type", event.Type, "err", err)
		} else {
			h.logger.InfoContext(pubCtx, "follow event published", "event_id", event.ID, "event_type", event.Type)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) unfollow(w http.ResponseWriter, r *http.Request) {
	followeeID := strings.TrimSpace(r.PathValue("id"))
	caller, _ := auth.FromContext(r.Context())
	followerID := caller.Subject
	if err := h.store.Unfollow(r.Context(), followerID, followeeID); err != nil {
		h.writeFollowError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) writeFollowError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrInvalidID), errors.Is(err, ErrSelfFollow):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	default:
		h.internalError(w, r, err)
	}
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
