package users

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
)

const maxBodyBytes = 16 << 10

type handler struct {
	store  Store
	logger *slog.Logger
}

// NewHandler returns the user-service HTTP API, including health endpoints.
func NewHandler(store Store, logger *slog.Logger) http.Handler {
	h := &handler{store: store, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)
	mux.HandleFunc("GET /api/users", h.listUsers)
	mux.HandleFunc("POST /api/users", h.createUser)
	mux.HandleFunc("GET /api/users/{id}", h.getUser)
	mux.HandleFunc("GET /api/users/{id}/followers", h.listFollowers)
	mux.HandleFunc("POST /api/users/{id}/follow", h.follow)
	mux.HandleFunc("DELETE /api/users/{id}/follow", h.unfollow)
	return mux
}

func (h *handler) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *handler) readyz(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Ping(r.Context()); err != nil {
		h.logger.Warn("readiness check failed", "err", err)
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

func (h *handler) createUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	username := normalizeUsername(req.Username)
	if err := ValidateUsername(username); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	displayName := normalizeDisplayName(req.DisplayName, username)
	if err := ValidateDisplayName(displayName); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	u, err := h.store.CreateUser(r.Context(), username, displayName)
	if err != nil {
		if errors.Is(err, ErrUsernameTaken) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		h.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, u)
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
	var req struct {
		FollowerID string `json:"follower_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	followerID := strings.TrimSpace(req.FollowerID)
	if followeeID == "" || followerID == "" {
		writeError(w, http.StatusBadRequest, "follower_id is required")
		return
	}
	if err := h.store.Follow(r.Context(), followerID, followeeID); err != nil {
		h.writeFollowError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) unfollow(w http.ResponseWriter, r *http.Request) {
	followeeID := strings.TrimSpace(r.PathValue("id"))
	followerID := strings.TrimSpace(r.URL.Query().Get("follower_id"))
	if followerID == "" && r.ContentLength > 0 {
		var req struct {
			FollowerID string `json:"follower_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		followerID = strings.TrimSpace(req.FollowerID)
	}
	if followeeID == "" || followerID == "" {
		writeError(w, http.StatusBadRequest, "follower_id is required")
		return
	}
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
	h.logger.Error("request failed", "path", r.URL.Path, "method", r.Method, "err", err)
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
