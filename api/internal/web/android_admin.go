package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/og-inframan/rak/api/internal/store"
)

// A live app's Android app, from the admin console: the card's routes, for
// any project, built as its owner builds it (the first build makes its
// signing key and fixes its package for good), whatever the owner's plan.
// An admin's build and download are each kept in the audit log, the file's
// address under /api/admin, where an admin's session reads it.

type adminActingKey struct{}

// adminActing says an admin acts on the request's project, from the admin
// console.
func adminActing(ctx context.Context) bool {
	v, _ := ctx.Value(adminActingKey{}).(bool)
	return v
}

// androidRoutesOf is where the request's Android routes are: the admin
// console's, or the project's owner's.
func androidRoutesOf(ctx context.Context) string {
	if adminActing(ctx) {
		return "/api/admin/projects/"
	}
	return "/api/projects/"
}

// adminProject loads the {projectId} project for an admin's request (s.admin
// has checked who asks), as ownProject does for its owner's.
func (s *Server) adminProject(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pr, err := s.store.Project(r.Context(), r.PathValue("projectId"))
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "There is no such project.")
			return
		}
		if err != nil {
			s.failed(w, "a project could not be read", err)
			return
		}
		ctx := context.WithValue(r.Context(), projectKey{}, pr)
		next(w, r.WithContext(context.WithValue(ctx, adminActingKey{}, true)))
	}
}
