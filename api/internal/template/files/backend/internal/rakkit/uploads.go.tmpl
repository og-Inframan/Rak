package rakkit

import "net/http"

// uploadTicket is POST /api/uploads/ticket, for a signed-in user (and one
// Config.CanUpload allows, where it is set): the kit's ticket for one image,
// {"ticket", "upload_url", "expires_at", "max_bytes"}. The browser posts the
// image to upload_url as multipart field "file" (ImageUpload does).
func (k *kit) uploadTicket(w http.ResponseWriter, r *http.Request) {
	u, ok, err := k.sessionUser(r)
	if err != nil {
		k.log.Warn("rakkit: could not read the session", "error", err)
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Uploads are not available right now. Try again in a minute.")
		return
	}
	if !ok {
		writeError(w, http.StatusUnauthorized, "signed_out", "Sign in to upload images.")
		return
	}
	if k.cfg.CanUpload != nil && !k.cfg.CanUpload(r, u) {
		writeError(w, http.StatusForbidden, "forbidden", "You can't upload images here.")
		return
	}
	k.answerTicket(w, r)
}

// answerTicket asks the kit for a ticket and answers it as it came.
func (k *kit) answerTicket(w http.ResponseWriter, r *http.Request) {
	if !k.configured() {
		notConfigured(w)
		return
	}
	raw, err := k.client.mediaTicket(r.Context())
	if err != nil {
		k.writeKitError(w, "media/tickets", err)
		return
	}
	writeJSON(w, http.StatusOK, raw)
}
