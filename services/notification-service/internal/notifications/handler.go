package notifications

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/PhamNhatQuang207/snapshot/pkg/auth"
)

const listTimeout = 3 * time.Second

type handler struct {
	store  Store
	logger *slog.Logger
}

// NewHandler returns the notification-service HTTP API, including health endpoints.
// The inbox route needs a valid login token and always returns the caller's own inbox.
func NewHandler(store Store, verifier *auth.Verifier, logger *slog.Logger) http.Handler {
	h := &handler{store: store, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)
	mux.Handle("GET /api/notifications", verifier.Require(http.HandlerFunc(h.listNotifications)))
	return mux
}

// Health and readiness do not touch DynamoDB so an AWS outage does not mark both pods unready.
func (h *handler) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *handler) readyz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (h *handler) listNotifications(w http.ResponseWriter, r *http.Request) {
	// Always the caller's own inbox; a user_id in the query is ignored.
	caller, _ := auth.FromContext(r.Context())
	userID := caller.Subject

	ctx, cancel := context.WithTimeout(r.Context(), listTimeout)
	defer cancel()

	list, err := h.store.List(ctx, userID, ListLimit)
	if err != nil {
		h.logger.ErrorContext(ctx, "list notifications failed", "user_id", userID, "err", err)
		writeError(w, http.StatusServiceUnavailable, "notifications unavailable")
		return
	}
	if list == nil {
		list = []Notification{}
	}
	writeJSON(w, http.StatusOK, map[string][]Notification{"notifications": list})
}

func writeError(w http.ResponseWriter, statusCode int, msg string) {
	writeJSON(w, statusCode, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, statusCode int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(v)
}
