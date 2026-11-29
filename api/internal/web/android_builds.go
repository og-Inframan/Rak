package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/og-inframan/rak/api/internal/android"
	"github.com/og-inframan/rak/api/internal/store"
)

// An Android app's builds (docs/plans/android-app.md, Builds): the card asks
// for one, the api packages it on its own, apart from the request, and keeps
// its file a day (android_builds), so a page refreshed or closed while it
// builds loses nothing: the card shows the build under way when it comes
// back, and its file to download once it is ready.

const (
	// androidBeatEvery is how often a build under way says it still is,
	// and androidStaleAfter how long one that stopped saying so is taken
	// for gone (the api restarted under it): failed, for its owner to build
	// again.
	androidBeatEvery  = 20 * time.Second
	androidStaleAfter = 90 * time.Second
	// androidFileKept is how long a ready build's file is kept.
	androidFileKept = 24 * time.Hour
	// androidJobTimeout is the most a build may take, its waits for the
	// Android service included: it builds one app at a time, about a
	// minute each.
	androidJobTimeout = 15 * time.Minute
	// androidBusyWait is how long a build waits before it asks the service
	// again, while the service builds another app.
	androidBusyWait = 20 * time.Second
)

// androidJobFailed is why a build failed where nothing better is known.
const androidJobFailed = "Something went wrong at RAK while it built your Android app. Build it again in a moment."

// androidBuildView is a build as the card reads it. App is the project's
// app it is of ("" its main app). DownloadURL is where its file is, while
// it is kept; "" where none is.
type androidBuildView struct {
	ID          string     `json:"id"`
	App         string     `json:"app"`
	Kind        string     `json:"kind"`
	Status      string     `json:"status"`
	VersionCode int        `json:"version_code"`
	VersionName string     `json:"version_name"`
	Filename    string     `json:"filename"`
	Size        int64      `json:"size"`
	Error       string     `json:"error,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	DownloadURL string     `json:"download_url,omitempty"`
}

func androidBuildViewOf(ctx context.Context, b store.AndroidBuild) androidBuildView {
	v := androidBuildView{
		ID: b.ID, App: b.App, Kind: b.Kind, Status: string(b.Status), VersionCode: b.VersionCode, VersionName: b.VersionName,
		Filename: b.Filename, Size: b.Size, Error: b.Error, CreatedAt: b.CreatedAt, FinishedAt: b.FinishedAt,
	}
	if b.Status == store.AndroidReady && b.HasFile {
		v.ExpiresAt = b.ExpiresAt
		v.DownloadURL = androidRoutesOf(ctx) + b.ProjectID + "/android/builds/" + b.ID + "/file"
		if b.App != "" {
			v.DownloadURL += "?app=" + url.QueryEscape(b.App)
		}
	}
	return v
}

// androidBuildsOf are the newest builds of each kind of the project's app
// t, APK first; none where they cannot be read (logged: the card works
// without them).
func (s *Server) androidBuildsOf(ctx context.Context, pr store.Project, t androidTarget) []androidBuildView {
	out := []androidBuildView{}
	if s.android.builds == nil {
		return out
	}
	now := s.cfg.Now()
	builds, err := s.android.builds.LatestAndroidBuilds(ctx, pr.ID, t.Name, now.Add(-androidStaleAfter), now)
	if err != nil {
		s.log.Warn("a project's Android builds could not be read", "project", pr.ID, "app", t.Name, "error", err.Error())
		return out
	}
	for _, kind := range []string{string(android.APK), string(android.AAB)} {
		for _, b := range builds {
			if b.Kind == kind {
				out = append(out, androidBuildViewOf(ctx, b))
			}
		}
	}
	return out
}

// androidOtherBuildOf is the project's build under way of another of its
// apps than t, while one is: the project builds one at a time, so t's waits
// for it. Nil where none is (or it cannot be read: logged).
func (s *Server) androidOtherBuildOf(ctx context.Context, pr store.Project, t androidTarget) *androidBuildView {
	if s.android.builds == nil || len(pr.Apps) == 0 {
		// A project of one app builds no other's.
		return nil
	}
	b, err := s.android.builds.AndroidBuildUnderWay(ctx, pr.ID, s.cfg.Now().Add(-androidStaleAfter))
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil
	case err != nil:
		s.log.Warn("a project's Android build under way could not be read", "project", pr.ID, "error", err.Error())
		return nil
	case b.App == t.Name:
		return nil
	}
	v := androidBuildViewOf(ctx, b)
	return &v
}

// handleAndroidBuildStart starts a build of the app: 202 with it, or 200
// with the one under way where the project builds one already (one at a
// time, whichever of its apps it is of: the card's other_build says so). It
// answers at once; the card follows the build on GET.
func (s *Server) handleAndroidBuildStart(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr, t := projectOf(r), targetOf(r)
	var body struct {
		Kind android.Kind `json:"kind"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !body.Kind.Valid() {
		writeError(w, http.StatusBadRequest, "invalid_kind", "kind is apk, to try the app on a phone, or aab, for Google Play.")
		return
	}
	if s.refuseAndroid(ctx, w, pr, t) {
		return
	}
	app, err := s.androidAppMade(ctx, pr, t)
	if err != nil {
		s.failed(w, "a project's Android app could not be kept", err)
		return
	}
	now := s.cfg.Now()
	b, started, err := s.android.builds.StartAndroidBuild(ctx, store.AndroidBuild{
		ProjectID: pr.ID, App: t.Name, Kind: string(body.Kind), VersionCode: app.VersionCode, VersionName: app.VersionName,
	}, now.Add(-androidStaleAfter))
	if err != nil {
		s.failed(w, "a project's Android build could not be started", err)
		return
	}
	status := http.StatusOK
	if started {
		status = http.StatusAccepted
		s.startAndroidJob(b, pr, t)
	}
	if adminActing(ctx) {
		d := map[string]any{"kind": b.Kind, "build": b.ID, "started": started, "version": b.VersionName}
		if b.App != "" {
			d["app"] = b.App
		}
		details, _ := json.Marshal(d)
		s.auditAfter(ctx, store.AuditEntry{Action: "android.build", UserID: pr.UserID, ProjectID: pr.ID, Details: details})
	}
	writeJSON(w, status, map[string]any{
		"android": s.androidAnswer(ctx, pr, t, "", app, ""),
		"build":   androidBuildViewOf(ctx, b),
		"started": started,
	})
}

// startAndroidJob packages b, of the project's app t, on its own, apart from
// the request that asked for it.
func (s *Server) startAndroidJob(b store.AndroidBuild, pr store.Project, t androidTarget) {
	k := s.android
	k.jobs.Add(1)
	go func() {
		defer k.jobs.Done()
		s.runAndroidJob(b, pr, t)
	}()
	s.log.Info("android build started", "project", pr.ID, "app", b.App, "build", b.ID, "kind", b.Kind, "version_code", b.VersionCode)
}

// runAndroidJob packages the build and keeps its file, or why it failed. It
// beats while it runs, waits its turn behind the other builds of this
// process, and asks again while the service builds another app.
func (s *Server) runAndroidJob(b store.AndroidBuild, pr store.Project, t androidTarget) {
	k := s.android
	ctx, cancel := context.WithTimeout(context.Background(), androidJobTimeout)
	defer cancel()
	go func() {
		t := time.NewTicker(k.beatEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := k.builds.BeatAndroidBuild(ctx, b.ID); err != nil && ctx.Err() == nil {
					s.log.Warn("an Android build could not beat", "build", b.ID, "error", err.Error())
				}
			}
		}
	}()
	// The end is written whatever ctx came to.
	end := context.WithoutCancel(ctx)
	fail := func(why string) {
		if _, err := k.builds.FailAndroidBuild(end, b.ID, why); err != nil && !errors.Is(err, store.ErrNotFound) {
			s.log.Error("an Android build's failure could not be kept", "build", b.ID, "error", err.Error())
		}
	}

	select {
	case k.turn <- struct{}{}:
		defer func() { <-k.turn }()
	case <-ctx.Done():
		fail("RAK was busy making other Android apps for too long. Build yours again in a minute.")
		return
	}
	started := s.cfg.Now()
	for {
		out, err := s.packageAndroid(ctx, pr, t, android.Kind(b.Kind))
		var p *androidProblem
		if errors.As(err, &p) && p.busy() {
			select {
			case <-time.After(k.busyWait):
				continue
			case <-ctx.Done():
				fail("RAK was busy making other Android apps for too long. Build yours again in a minute.")
				return
			}
		}
		if err != nil {
			why := androidJobFailed
			if p != nil {
				why = p.message
			} else {
				s.log.Error("an Android build failed", "project", pr.ID, "app", b.App, "build", b.ID, "error", err.Error())
			}
			fail(why)
			return
		}
		ready, err := k.builds.FinishAndroidBuild(end, b.ID, out.file, s.cfg.Now().Add(androidFileKept))
		if err != nil {
			s.log.Error("an Android build's file could not be kept", "project", pr.ID, "app", b.App, "build", b.ID, "error", err.Error())
			fail(androidJobFailed)
			return
		}
		s.log.Info("android app built", "project", pr.ID, "app", b.App, "build", b.ID, "kind", b.Kind, "package", out.app.PackageID,
			"version_code", out.app.VersionCode, "bytes", ready.Size, "took", s.cfg.Now().Sub(started).String())
		return
	}
}

// handleAndroidBuildFile is a ready build's file, while it is kept: of the
// app ?app= names (the main app's where none), as its download address says.
func (s *Server) handleAndroidBuildFile(w http.ResponseWriter, r *http.Request) {
	pr, t := projectOf(r), targetOf(r)
	if s.android.builds == nil {
		writeError(w, http.StatusNotFound, "not_found", "This download is no longer kept: build the app again.")
		return
	}
	b, data, err := s.android.builds.AndroidBuildFile(r.Context(), pr.ID, t.Name, r.PathValue("build"), s.cfg.Now())
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "This download is no longer kept: build the app again.")
		return
	case err != nil:
		s.failed(w, "an Android build's file could not be read", err)
		return
	}
	contentType := b.ContentType
	if contentType == "" {
		contentType = android.Kind(b.Kind).ContentType()
	}
	if adminActing(r.Context()) {
		d := map[string]any{"kind": b.Kind, "build": b.ID, "file": b.Filename}
		if b.App != "" {
			d["app"] = b.App
		}
		details, _ := json.Marshal(d)
		s.auditAfter(r.Context(), store.AuditEntry{Action: "android.download", UserID: pr.UserID, ProjectID: pr.ID, Details: details})
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+b.Filename+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
