package api

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"time"

	"bitriver-live/internal/auth"
	"bitriver-live/internal/domain"
	"bitriver-live/internal/service"
)

const approvalCookie = "__Host-bitriver_store"

func (h *Handler) handleDonationStore(ch domain.Channel, w http.ResponseWriter, r *http.Request) {
	actor, ok := h.requireAuthenticatedUser(w, r)
	if !ok {
		return
	}
	if actor.ID != ch.OwnerID {
		WriteError(w, http.StatusForbidden, errors.New("only the channel owner can manage donations"))
		return
	}
	session := ExtractToken(r)
	stores, enabled := h.Donations.(service.StoreConnections)
	if r.Method == http.MethodGet {
		info := service.ConnectionInfo{Phase: "disabled"}
		if enabled {
			info = stores.Info(ch, session)
			if info.Phase != "managed" {
				enrolled, valid := h.storeMFAStatus(w, actor.ID)
				if !valid {
					return
				}
				if !enrolled {
					info = service.ConnectionInfo{Phase: "enrollment"}
				}
			}
		} else if h.Donations != nil && len(h.Donations.Methods(ch)) > 0 {
			info.Phase = "managed"
		}
		WriteJSON(w, http.StatusOK, info)
		return
	}
	if r.Method != http.MethodPost {
		WriteMethodNotAllowed(w, r, http.MethodGet, http.MethodPost)
		return
	}
	if !enabled {
		WriteError(w, http.StatusNotFound, service.ErrDonationDisabled)
		return
	}
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/json" {
		WriteError(w, http.StatusUnsupportedMediaType, errors.New("expected application/json"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	var req struct {
		Action    string `json:"action"`
		Server    string `json:"server"`
		Reference string `json:"reference"`
		Code      string `json:"code"`
	}
	if err := DecodeJSON(r, &req); err != nil {
		WriteError(w, http.StatusBadRequest, service.ErrConnectionInvalid)
		return
	}
	switch req.Action {
	case "begin":
		enrolled, valid := h.storeMFAStatus(w, actor.ID)
		if !valid {
			return
		}
		if !enrolled {
			WriteError(w, http.StatusForbidden, errors.New("set up your authenticator at sign-in first"))
			return
		}
		if !h.allowMFAAttempt(w, r, "store-start:"+actor.ID) {
			return
		}
		approval, err := stores.Begin(ch, session, req.Server)
		if err != nil {
			storeError(w, err)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: approvalCookie, Value: approval.Browser, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteNoneMode, MaxAge: 600})
		WriteJSON(w, http.StatusOK, approval)
		return
	case "activate", "disconnect":
		if !h.confirmRecipientChange(w, r, actor.ID, req.Code) {
			return
		}
	case "cancel":
	default:
		WriteError(w, http.StatusBadRequest, service.ErrConnectionInvalid)
		return
	}
	if err := stores.Update(ch, session, req.Action, req.Reference); err != nil {
		storeError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, stores.Info(ch, session))
}

func (h *Handler) storeMFAStatus(w http.ResponseWriter, userID string) (bool, bool) {
	settings, exists, err := h.authUsersService().GetMFASettings(userID)
	if err != nil {
		WriteError(w, http.StatusServiceUnavailable, errors.New("authenticator unavailable"))
		return false, false
	}
	return exists && settings.Enabled, true
}

func storeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrDonationBusy):
		writeDonationError(w, err)
	case errors.Is(err, service.ErrConnectionInvalid):
		WriteError(w, http.StatusConflict, service.ErrConnectionInvalid)
	default:
		WriteError(w, http.StatusServiceUnavailable, errors.New("could not save donation settings"))
	}
}

// Use the same account-wide attempt budget and atomic update as MFA login.
// A session or a recovery code alone cannot change the payment recipient.
func (h *Handler) confirmRecipientChange(w http.ResponseWriter, r *http.Request, userID, code string) bool {
	if !h.allowMFAAttempt(w, r, userID) {
		return false
	}
	prev, exists, err := h.authUsersService().GetMFASettings(userID)
	if err != nil {
		WriteError(w, http.StatusServiceUnavailable, errors.New("authenticator unavailable"))
		return false
	}
	now := time.Now().UTC()
	if !exists || !prev.Enabled || !auth.VerifyFreshTOTP(prev.Secret, code, now, prev.LastUsedAt) {
		WriteError(w, http.StatusForbidden, errors.New("enter a new authenticator code"))
		return false
	}
	next := prev
	next.LastUsedAt = &now
	return h.commitMFA(w, prev, &next)
}

// BTCPayApproval handles a top-level form navigation from the approved
// origin. This route never uses a login cookie or activates a recipient.
func (h *Handler) BTCPayApproval(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	reject := func() {
		http.Error(w, "Connection not verified. Return to Creator and restart the connection.", http.StatusBadRequest)
	}
	stores, enabled := h.Donations.(service.StoreConnections)
	cookie, err := r.Cookie(approvalCookie)
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	state := r.URL.Query()["state"]
	if !enabled || r.Method != http.MethodPost || err != nil || media != "application/x-www-form-urlencoded" || len(state) != 1 || len(r.Header.Values("Origin")) != 1 {
		reject()
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if r.ParseForm() != nil || len(r.PostForm["apiKey"]) != 1 {
		reject()
		return
	}
	origin := r.Header.Get("Origin")
	// BTCPay can suppress the referrer on its top-level return form. Never
	// accept an opaque origin from fetch, a frame or an unbound callback.
	if origin == "null" && (r.Header.Get("Sec-Fetch-Mode") != "navigate" || r.Header.Get("Sec-Fetch-Dest") != "document") {
		reject()
		return
	}
	if err := stores.Approve(r.Context(), state[0], cookie.Value, origin, r.PostForm.Get("apiKey")); err != nil {
		reject()
		return
	}
	http.SetCookie(w, &http.Cookie{Name: approvalCookie, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteNoneMode, MaxAge: -1})
	fmt.Fprintln(w, "Lightning checkout verified. No payment was sent. Close this tab and confirm the store in Creator.")
}
