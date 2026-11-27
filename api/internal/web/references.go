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
// attaches a public GitHub repository, RAK reads it into a digest the
// planner reads (rak_get_reference), and the planner adapts its features to
// the project: a plan at the start, a change in the middle.

// MaxReferenceNote is the longest a customer's note on a repository may be,
// in characters.
const MaxReferenceNote = 600

// ReferenceReader reads a public repository (reference.Reader).
type ReferenceReader interface {
	Read(ctx context.Context, repo reference.Repo) (reference.Snapshot, error)
}

// referenceBody is the customer attaching a repository: its address, and what
// they like about it.
type referenceBody struct {
	URL  string `json:"url"`
	Note string `json:"note"`
}

// referenceAsked is a reference body checked: the repository it names and
// the note, trimmed.
type referenceAsked struct {
	repo reference.Repo
	note string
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
	note := strings.TrimSpace(body.Note)
	if !utf8.ValidString(note) || utf8.RuneCountInString(note) > MaxReferenceNote {
		return referenceAsked{}, refused(http.StatusBadRequest, "invalid_reference",
			"What you like about it can be %d characters at most.", MaxReferenceNote)
	}
	if org := strings.TrimSpace(s.cfg.OwnGitHubOrg); org != "" && strings.EqualFold(repo.Owner, org) {
		return referenceAsked{}, refused(http.StatusForbidden, "reference_refused",
			"That is one of the apps RAK built, which RAK keeps private. Attach a public repository of another app.")
	}
	if s.cfg.References == nil {
		return referenceAsked{}, refused(http.StatusServiceUnavailable, "reference_unavailable",
			"RAK can't read other apps just now. Tell the planner about the app instead.")
	}
	return referenceAsked{repo: repo, note: note}, nil
}

// readReference reads the repository and, in the middle of a project, the
// project's own app, into the reference and the customer's message attaching
// it, or why it is refused. A wait GitHub asks for is the refusal's
// retryAfter.
func (s *Server) readReference(ctx context.Context, pr store.Project, asked referenceAsked) (store.Reference, store.Message, *refusal, time.Duration, error) {
	snap, err := s.cfg.References.Read(ctx, asked.repo)
	var busy *reference.BusyError
	switch {
	case errors.As(err, &busy):
		return store.Reference{}, store.Message{}, refused(http.StatusServiceUnavailable, "reference_unavailable",
			"GitHub asked RAK to wait before reading more. Try again in %s.", minutesWords(busy.RetryAfter)), busy.RetryAfter, nil
	case errors.Is(err, reference.ErrNotFound):
		return store.Reference{}, store.Message{}, refused(http.StatusNotFound, "reference_not_found",
			"RAK can't find a public repository at %s. Check the address, and that the repository is public: RAK reads public repositories only.",
			asked.repo.Address()), 0, nil
	case errors.Is(err, reference.ErrNoBranch):
		return store.Reference{}, store.Message{}, refused(http.StatusConflict, "reference_empty",
			"%s has no branch %s. Attach its main address instead.", asked.repo.Address(), cut(asked.repo.Branch, 60)), 0, nil
	case errors.Is(err, reference.ErrEmpty):
		return store.Reference{}, store.Message{}, refused(http.StatusConflict, "reference_empty",
			"%s has no files yet, so there is nothing to adapt.", asked.repo.Address()), 0, nil
	case err != nil:
		s.log.Warn("a repository could not be read", "project", pr.ID, "repo", asked.repo.FullName(), "error", err.Error())
		return store.Reference{}, store.Message{}, refused(http.StatusServiceUnavailable, "reference_unavailable",
			"RAK could not read %s from GitHub just now. Try again in a moment.", asked.repo.Address()), 0, nil
	}
	if org := strings.TrimSpace(s.cfg.OwnGitHubOrg); org != "" {
		// GitHub's own name of it, after a rename or a transfer.
		if owner, _, _ := strings.Cut(snap.Repo, "/"); strings.EqualFold(owner, org) {
			return store.Reference{}, store.Message{}, refused(http.StatusForbidden, "reference_refused",
				"That is one of the apps RAK built, which RAK keeps private. Attach a public repository of another app."), 0, nil
		}
	}
	ref := store.Reference{
		ProjectID: pr.ID, Repo: snap.Repo, URL: snap.URL, Branch: snap.Branch, Commit: snap.Commit, License: snap.License,
		Description: cut(snap.Description, 300), Files: snap.Files, Digest: snap.Digest, DigestCut: snap.DigestCut,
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
	data, err := json.Marshal(store.ReferenceCard{Repo: snap.Repo, URL: snap.URL, Branch: snap.Branch, Commit: snap.Commit,
		License: snap.License, Note: asked.note})
	if err != nil {
		return store.Reference{}, store.Message{}, nil, 0, err
	}
	msg := store.Message{ProjectID: pr.ID, Role: store.RoleUser, Kind: store.KindReference,
		Text: referenceWords(snap, ref.Stage, asked.note), Data: data}
	return ref, msg, nil, 0, nil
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
