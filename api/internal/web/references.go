package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/reference"
	"github.com/og-inframan/rak/api/internal/store"
)

// Adapt an existing app (docs/plans/adapt-existing-app.md): the customer
// attaches a GitHub repository, RAK reads it into a digest the planner reads
// (rak_get_reference), and the planner adapts its features to the project: a
// plan at the start, a change in the middle. A private repository is read
// with a read-only token the customer makes for it, which is used for that
// one read and kept nowhere: not in the store, a message, a log or an
// answer.

// MaxReferenceNote is the longest a customer's note on a repository may be,
// in characters.
const MaxReferenceNote = 600

// ReferenceReader reads a repository (reference.Reader): a public one, or,
// with the customer's token, a private one.
type ReferenceReader interface {
	Read(ctx context.Context, repo reference.Repo, token string) (reference.Snapshot, error)
}

// referenceBody is the customer attaching a repository: its address, what
// they like about it, and, for a private one, the read-only token they made
// for it.
type referenceBody struct {
	URL   string `json:"url"`
	Note  string `json:"note"`
	Token string `json:"token"`
}

// referenceAsked is a reference body checked: the repository it names, the
// note, trimmed, and the customer's token ("" for none), which goes to the
// reader alone; or, for an upload (references_upload.go), the .zip and its
// file's name, read in memory and kept nowhere.
type referenceAsked struct {
	repo  reference.Repo
	note  string
	token string

	upload   []byte
	fileName string
}

// checkNote is the customer's note on an app, trimmed, or why it is refused.
func checkNote(raw string) (string, *refusal) {
	note := strings.TrimSpace(raw)
	if !utf8.ValidString(note) || utf8.RuneCountInString(note) > MaxReferenceNote {
		return "", refused(http.StatusBadRequest, "invalid_reference",
			"What you like about it can be %d characters at most.", MaxReferenceNote)
	}
	return note, nil
}

// checkReference is the reference body, or why it is refused, before GitHub
// is asked anything: an address that is not a GitHub repository's, a note
// too long, a repository of RAK's own organization, or a server that reads
// none.
func (s *Server) checkReference(body referenceBody) (referenceAsked, *refusal) {
	repo, err := reference.ParseURL(body.URL)
	if err != nil {
		return referenceAsked{}, refused(http.StatusBadRequest, "invalid_reference",
			"Paste the address of a GitHub repository, such as https://github.com/owner/app.")
	}
	note, why := checkNote(body.Note)
	if why != nil {
		return referenceAsked{}, why
	}
	token := strings.TrimSpace(body.Token)
	if token != "" && !reference.ValidToken(token) {
		return referenceAsked{}, refused(http.StatusBadRequest, "invalid_reference",
			"That isn't a GitHub token. Paste the token GitHub showed you when you made it: it starts with github_pat_.")
	}
	if org := strings.TrimSpace(s.cfg.OwnGitHubOrg); org != "" && strings.EqualFold(repo.Owner, org) {
		return referenceAsked{}, refused(http.StatusForbidden, "reference_refused",
			"That is one of the apps RAK built, which RAK keeps private. Attach a public repository of another app.")
	}
	if s.cfg.References == nil {
		return referenceAsked{}, refused(http.StatusServiceUnavailable, "reference_unavailable",
			"RAK can't read other apps just now. Tell the planner about the app instead.")
	}
	return referenceAsked{repo: repo, note: note, token: token}, nil
}

// readReference reads the repository, or the upload, and, in the middle of a
// project, the project's own app, into the reference and the customer's
// message attaching it, or why it is refused. A wait GitHub asks for is the
// refusal's retryAfter.
func (s *Server) readReference(ctx context.Context, pr store.Project, asked referenceAsked) (store.Reference, store.Message, *refusal, time.Duration, error) {
	var snap reference.Snapshot
	if asked.upload != nil {
		sn, why := s.readUploadSnapshot(pr, asked)
		if why != nil {
			return store.Reference{}, store.Message{}, why, 0, nil
		}
		snap = sn
	} else {
		sn, why, wait := s.readRepository(ctx, pr, asked)
		if why != nil {
			return store.Reference{}, store.Message{}, why, wait, nil
		}
		snap = sn
	}
	source, cardSource := store.ReferenceGitHub, ""
	if snap.Source == reference.SourceUpload {
		source, cardSource = store.ReferenceUpload, store.ReferenceUpload
	}
	ref := store.Reference{
		ProjectID: pr.ID, Source: source, Repo: snap.Repo, URL: snap.URL, Branch: snap.Branch, Commit: snap.Commit, License: snap.License,
		Description: cut(snap.Description, 300), Private: snap.Private, Files: snap.Files, Digest: snap.Digest, DigestCut: snap.DigestCut,
		Stage: stageOf(pr), AppRoutes: []string{},
	}
	if ref.Stage == store.ReferenceMidProject && pr.RepoFullName != "" && s.cfg.ProjectFiles != nil {
		now, err := reference.ReadApp(ctx, s.cfg.ProjectFiles, pr.RepoFullName, "main")
		if err != nil {
			s.log.Warn("the project's own app could not be read", "project", pr.ID, "error", err.Error())
		}
		if len(now.Routes) > 0 || now.Notes != "" {
			at := s.cfg.Now()
			ref.AppRoutes, ref.AppNotes, ref.AppReadAt = now.Routes, now.Notes, &at
		}
	}
	data, err := json.Marshal(store.ReferenceCard{Source: cardSource, Repo: snap.Repo, FileName: snap.UploadName, URL: snap.URL,
		Branch: snap.Branch, Commit: snap.Commit, License: snap.License, Private: snap.Private, Note: asked.note})
	if err != nil {
		return store.Reference{}, store.Message{}, nil, 0, err
	}
	msg := store.Message{ProjectID: pr.ID, Role: store.RoleUser, Kind: store.KindReference,
		Text: referenceWords(snap, ref.Stage, asked.note), Data: data}
	return ref, msg, nil, 0, nil
}

// readRepository reads the repository from GitHub, or says why it is
// refused, with how long GitHub asked RAK to wait.
func (s *Server) readRepository(ctx context.Context, pr store.Project, asked referenceAsked) (reference.Snapshot, *refusal, time.Duration) {
	snap, err := s.cfg.References.Read(ctx, asked.repo, asked.token)
	var busy *reference.BusyError
	switch {
	case errors.As(err, &busy):
		return snap, refused(http.StatusServiceUnavailable, "reference_unavailable",
			"GitHub asked RAK to wait before reading more. Try again in %s.", minutesWords(busy.RetryAfter)), busy.RetryAfter
	case errors.Is(err, reference.ErrNotFound):
		return snap, refused(http.StatusNotFound, "reference_not_found",
			"RAK can't see a repository at %s. Check the address. If the repository is private, give RAK a read-only token for it.",
			asked.repo.Address()), 0
	case errors.Is(err, reference.ErrTokenRefused):
		return snap, refused(http.StatusForbidden, "reference_token_refused",
			"GitHub didn't take that token: it may have expired or been deleted, or only part of it was pasted. Make a new one and paste it."), 0
	case errors.Is(err, reference.ErrTokenCannotRead):
		return snap, refused(http.StatusForbidden, "reference_token_no_access",
			"That token can't read %s. When you make it, choose Only select repositories, pick %s, and give it Contents: Read-only. "+
				"A repository of an organization may also need the organization to approve the token first.",
			asked.repo.Address(), cut(asked.repo.Name, 100)), 0
	case errors.Is(err, reference.ErrNoBranch):
		return snap, refused(http.StatusConflict, "reference_empty",
			"%s has no branch %s. Attach its main address instead.", asked.repo.Address(), cut(asked.repo.Branch, 60)), 0
	case errors.Is(err, reference.ErrEmpty):
		return snap, refused(http.StatusConflict, "reference_empty",
			"%s has no files yet, so there is nothing to adapt.", asked.repo.Address()), 0
	case err != nil:
		s.log.Warn("a repository could not be read", "project", pr.ID, "repo", asked.repo.FullName(), "error", err.Error())
		return snap, refused(http.StatusServiceUnavailable, "reference_unavailable",
			"RAK could not read %s from GitHub just now. Try again in a moment.", asked.repo.Address()), 0
	}
	if org := strings.TrimSpace(s.cfg.OwnGitHubOrg); org != "" {
		// GitHub's own name of it, after a rename or a transfer.
		if owner, _, _ := strings.Cut(snap.Repo, "/"); strings.EqualFold(owner, org) {
			return snap, refused(http.StatusForbidden, "reference_refused",
				"That is one of the apps RAK built, which RAK keeps private. Attach a public repository of another app."), 0
		}
	}
	return snap, nil, 0
}

// stageOf is where a project is, for a reference: at the start while nothing
// of it is built (a plan proposed, or a first build that failed, included),
// in the middle once it is being built or is live.
func stageOf(pr store.Project) store.ReferenceStage {
	switch pr.Status {
	case store.ProjectBuilding, store.ProjectLive, store.ProjectChanging:
		return store.ReferenceMidProject
	}
	return store.ReferenceAtStart
}

// referenceWords is the customer's message attaching a repository, as the
// planner reads it: the repository, what to do with it, and their note.
func referenceWords(snap reference.Snapshot, stage store.ReferenceStage, note string) string {
	ask := "Read it with rak_get_reference, then suggest how its pages and journeys could work for my business."
	if stage == store.ReferenceMidProject {
		ask = "Read it with rak_get_reference, compare its journeys with my app's, and plan the ones my app is missing."
	}
	words := fmt.Sprintf("I'd like my app to do what this one does: github.com/%s. %s", snap.Repo, ask)
	switch {
	case snap.Source == reference.SourceUpload:
		file := snap.UploadName
		if file == "" {
			file = "a .zip"
		}
		words = fmt.Sprintf("I'd like my app to do what this one does: %s, its code, which I uploaded as %s. %s", snap.Repo, file, ask)
	case snap.Private:
		words = fmt.Sprintf("I'd like my app to do what this one does: github.com/%s, a private repository I gave RAK access to. %s",
			snap.Repo, ask)
	}
	if note != "" {
		words += "\n\nWhat I like about it: " + note
	}
	return words
}

// writeReferenceRefusal answers a refusal of a reference, with how long to
// wait where GitHub asked.
func writeReferenceRefusal(w http.ResponseWriter, why *refusal, wait time.Duration) {
	if wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
	}
	why.write(w)
}
