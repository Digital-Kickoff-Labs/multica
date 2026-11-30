package handler

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/multica-ai/multica/server/internal/pushnotify"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

type pushDeviceRequest struct {
	Token    string `json:"token"`
	Platform string `json:"platform"`
}

func decodePushDeviceRequest(w http.ResponseWriter, r *http.Request) (pushDeviceRequest, bool) {
	var req pushDeviceRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return req, false
	}
	req.Token = strings.TrimSpace(req.Token)
	if !pushnotify.IsExpoPushToken(req.Token) {
		writeError(w, http.StatusBadRequest, "invalid push token")
		return req, false
	}
	return req, true
}

// RegisterPushDevice stores the caller's mobile push token. Registering a
// token another account holds moves it to the caller.
func (h *Handler) RegisterPushDevice(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	req, ok := decodePushDeviceRequest(w, r)
	if !ok {
		return
	}
	if req.Platform != "ios" && req.Platform != "android" {
		writeError(w, http.StatusBadRequest, "platform must be ios or android")
		return
	}
	if err := h.Queries.UpsertPushDevice(r.Context(), db.UpsertPushDeviceParams{
		Token:    req.Token,
		UserID:   parseUUID(userID),
		Platform: req.Platform,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to register push device")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// UnregisterPushDevice removes the caller's push token, e.g. on sign-out.
// Removing a token the caller does not hold is a no-op.
func (h *Handler) UnregisterPushDevice(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	req, ok := decodePushDeviceRequest(w, r)
	if !ok {
		return
	}
	if err := h.Queries.DeletePushDeviceForUser(r.Context(), db.DeletePushDeviceForUserParams{
		Token:  req.Token,
		UserID: parseUUID(userID),
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to unregister push device")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
