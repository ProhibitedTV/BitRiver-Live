package api

import (
	"errors"
	"mime"
	"net/http"

	"bitriver-live/internal/domain"
	"bitriver-live/internal/service"
)

// Invoice status uses POST so the private receipt stays out of URLs and access logs.
func (h *Handler) handleDonationInvoices(channel domain.Channel, rest []string, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if len(rest) == 1 && rest[0] == "store" {
		h.handleDonationStore(channel, w, r)
		return
	}
	status := len(rest) == 1 && rest[0] == "status"
	if (len(rest) != 0 && !status) || h.Donations == nil || len(h.Donations.Methods(channel)) == 0 {
		WriteError(w, http.StatusNotFound, service.ErrDonationDisabled)
		return
	}
	if r.Method == http.MethodGet && !status {
		actor, ok := h.requireAuthenticatedUser(w, r)
		if !ok {
			return
		}
		if actor.ID != channel.OwnerID {
			WriteError(w, http.StatusForbidden, errors.New("only the channel owner can read donations"))
			return
		}
		receipts, err := h.Donations.Recent(r.Context(), channel)
		if err != nil {
			writeDonationError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"receipts": receipts})
		return
	}
	if r.Method != http.MethodPost {
		WriteError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/json" {
		WriteError(w, http.StatusUnsupportedMediaType, errors.New("expected application/json"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if status {
		var input struct {
			Receipt string `json:"receipt"`
		}
		if !DecodeAndValidate(w, r, &input) {
			return
		}
		state, err := h.Donations.Status(r.Context(), channel, input.Receipt)
		if err != nil {
			writeDonationError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, state)
		return
	}
	var input struct {
		Method string `json:"method"`
		Sats   int64  `json:"sats"`
	}
	if !DecodeAndValidate(w, r, &input) {
		return
	}
	invoice, err := h.Donations.Issue(r.Context(), channel, input.Method, input.Sats)
	if err != nil {
		writeDonationError(w, err)
		return
	}
	WriteJSON(w, http.StatusCreated, invoice)
}

func writeDonationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrDonationInvalid):
		WriteError(w, http.StatusBadRequest, service.ErrDonationInvalid)
	case errors.Is(err, service.ErrDonationBusy):
		WriteError(w, http.StatusTooManyRequests, service.ErrDonationBusy)
	case errors.Is(err, service.ErrDonationDisabled):
		WriteError(w, http.StatusNotFound, service.ErrDonationDisabled)
	default:
		WriteError(w, http.StatusBadGateway, service.ErrDonationUnavailable)
	}
}
