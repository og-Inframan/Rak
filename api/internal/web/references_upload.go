package web

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/og-inframan/rak/api/internal/reference"
	"github.com/og-inframan/rak/api/internal/store"
)

// An app's code uploaded as a .zip (docs/plans/adapt-existing-app.md,
// Uploads), for a customer who would rather not connect GitHub. The message
// is a multipart form of the zip (file) and the customer's note (note),
// posted where every message is. The zip is read in memory into the same
// digest a repository's read makes, and kept nowhere: not in the store, a
// log or an answer. Only the files the digest reads are decompressed, each
// within the reader's limits.

// UploadsAtOnce is how many uploads one api process reads at a time: each is
// held in memory while it is read.
const UploadsAtOnce = 2

// maxUploadForm is what a form may carry beyond its zip: the note, the
// parts' headers and the boundaries.
const maxUploadForm = 64 << 10

// isUpload says the message is a multipart form: an upload.
func isUpload(r *http.Request) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && media == "multipart/form-data"
}

// takeUploadSlot holds one of the uploads read at a time, and answers how to
// give it back; false where every one is held.
func (s *Server) takeUploadSlot() (func(), bool) {
	select {
	case s.uploads <- struct{}{}:
		released := false
		return func() {
			if !released {
				released = true
				<-s.uploads
			}
		}, true
	default:
		return nil, false
	}
}

// uploadBusy is the refusal of an upload while every slot is held.
func uploadBusy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "15")
	refused(http.StatusServiceUnavailable, "reference_busy",
		"RAK is reading other uploads just now. Try again in a few seconds.").write(w)
}

// readUploadForm is the upload's zip, its file's name and the customer's
// note, read from the form, or why it is refused: a form that does not read,
// no zip, more than one, a zip larger than reference.MaxUploadBytes, a note
// too long, or a part that is neither.
func readUploadForm(w http.ResponseWriter, r *http.Request) (referenceAsked, *refusal) {
	r.Body = http.MaxBytesReader(w, r.Body, reference.MaxUploadBytes+maxUploadForm)
	unreadable := func() *refusal {
		return refused(http.StatusBadRequest, "invalid_reference", "RAK could not read the upload. Choose the .zip again and send it.")
	}
	tooLarge := func() *refusal {
		return refused(http.StatusRequestEntityTooLarge, "reference_too_large",
			"That .zip is larger than RAK reads: %d MB at most. Zip the app's code without its node_modules, builds and pictures.",
			reference.MaxUploadBytes>>20)
	}
	mr, err := r.MultipartReader()
	if err != nil {
		return referenceAsked{}, unreadable()
	}
	var asked referenceAsked
	var note string
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return referenceAsked{}, tooLarge()
		}
		if err != nil {
			return referenceAsked{}, unreadable()
		}
		switch part.FormName() {
		case "file":
			if asked.upload != nil {
				part.Close()
				return referenceAsked{}, refused(http.StatusBadRequest, "invalid_reference", "Upload one .zip of the app's code.")
			}
			data, err := io.ReadAll(io.LimitReader(part, reference.MaxUploadBytes+1))
			switch {
			case errors.As(err, &tooBig), len(data) > reference.MaxUploadBytes:
				part.Close()
				return referenceAsked{}, tooLarge()
			case err != nil:
				part.Close()
				return referenceAsked{}, unreadable()
			}
			asked.upload, asked.fileName = data, part.FileName()
		case "note":
			b, err := io.ReadAll(io.LimitReader(part, 8<<10+1))
			if err != nil {
				part.Close()
				return referenceAsked{}, unreadable()
			}
			if len(b) > 8<<10 {
				part.Close()
				return referenceAsked{}, refused(http.StatusBadRequest, "invalid_reference",
					"What you like about it can be %d characters at most.", MaxReferenceNote)
			}
			note = string(b)
		default:
			part.Close()
			return referenceAsked{}, refused(http.StatusBadRequest, "invalid_reference",
				"An upload is the .zip of the app's code, and what you like about it.")
		}
		part.Close()
	}
	if asked.upload == nil {
		return referenceAsked{}, refused(http.StatusBadRequest, "invalid_reference", "Choose the .zip of the app's code to upload.")
	}
	n, why := checkNote(note)
	if why != nil {
		return referenceAsked{}, why
	}
	asked.note = n
	return asked, nil
}

// readUploadSnapshot reads the upload into a snapshot, or says why it is
// refused.
func (s *Server) readUploadSnapshot(pr store.Project, asked referenceAsked) (reference.Snapshot, *refusal) {
	snap, err := reference.ReadZip(asked.upload, asked.fileName, reference.DefaultLimits)
	switch {
	case errors.Is(err, reference.ErrUploadTooLarge):
		return snap, refused(http.StatusRequestEntityTooLarge, "reference_too_large",
			"That .zip is larger than RAK reads: %d MB at most. Zip the app's code without its node_modules, builds and pictures.",
			reference.MaxUploadBytes>>20)
	case errors.Is(err, reference.ErrUploadNotZip):
		return snap, refused(http.StatusBadRequest, "invalid_reference",
			"RAK can't read that file as a .zip. Zip the app's folder again (on a Mac, Compress; on Windows, "+
				"Send to, Compressed folder) and upload that.")
	case errors.Is(err, reference.ErrUploadEmpty):
		return snap, refused(http.StatusConflict, "reference_empty",
			"That .zip has no files RAK can read, so there is nothing to adapt.")
	case err != nil:
		s.log.Warn("an upload could not be read", "project", pr.ID, "bytes", strconv.Itoa(len(asked.upload)), "error", err.Error())
		return snap, refused(http.StatusServiceUnavailable, "reference_unavailable", "RAK could not read the upload just now. Try again in a moment.")
	}
	return snap, nil
}
