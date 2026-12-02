package store

import (
	"context"
	"errors"
	"time"
)

// An Android app of a live app (docs/plans/android-app.md): the web app
// opened full screen by Chrome, a Trusted Web Activity, packaged by RAK's
// Android service. A project has one of each of its apps at most
// (docs/plans/several-apps.md): its main app's (app "") and one of each of
// its other apps (app their name), each kept from the first time its owner
// saves its settings or downloads a file of it, and deleted with the
// project.
//
// AndroidApps is not part of Store, as WhatsApp is not: the stores only for
// tests of other things need none of it. Postgres has it.
type AndroidApps interface {
	// AndroidApp is the Android app of the project's app ("" its main
	// app); ErrNotFound before one is kept.
	AndroidApp(ctx context.Context, projectID, app string) (AndroidApp, error)
	// AndroidAppsOf are every Android app the project keeps: its main
	// app's first, then its other apps' by their names.
	AndroidAppsOf(ctx context.Context, projectID string) ([]AndroidApp, error)
	// CreateAndroidApp keeps the Android app of a's project and app with a's
	// package, names and version (1 and "1.0.0" where they are zero), where
	// it has none: the one it has already is returned where it has, and
	// made false. A package another Android app has is ErrPackageTaken.
	CreateAndroidApp(ctx context.Context, a AndroidApp) (app AndroidApp, made bool, err error)
	// UpdateAndroidApp writes what e sets of the app's Android app. A
	// package other than the one it has once it is locked is
	// ErrPackageLocked, and one another Android app has ErrPackageTaken. A
	// Play fingerprint that changes clears AssetLinksSHA: the file committed
	// no longer says what RAK has.
	UpdateAndroidApp(ctx context.Context, projectID, app string, e AndroidEdit) (AndroidApp, error)
	// BumpAndroidVersion raises the Android app's version: next is given the
	// version it has and says the one it is to have, in one transaction.
	BumpAndroidVersion(ctx context.Context, projectID, app string, next func(code int, name string) (int, string, error)) (AndroidApp, error)
	// SetAndroidKeystore keeps the upload key (sealed) and its certificate's
	// fingerprint, where the Android app has none yet; the app as it is is
	// returned either way, and set says whether these were kept (false where
	// another key was kept first, which the app returned has).
	SetAndroidKeystore(ctx context.Context, projectID, app string, keystore, password []byte, sha256 string) (kept AndroidApp, set bool, err error)
	// LockAndroidPackage fixes the Android app's package from at, where it
	// is not fixed already.
	LockAndroidPackage(ctx context.Context, projectID, app string, at time.Time) (AndroidApp, error)
	// SetAndroidAssetLinks keeps the commit that wrote assetlinks.json, for
	// the fingerprints the Android app has: where those changed since forKey
	// was read (a Play fingerprint pasted meanwhile), it is not kept and
	// false is returned.
	SetAndroidAssetLinks(ctx context.Context, projectID, app, sha, forKey string) (bool, error)
	// SetAndroidIcon keeps the icon the Android app was built with now: a
	// fingerprint of its logo, or "letter" (AndroidApp.Icon).
	SetAndroidIcon(ctx context.Context, projectID, app, icon string) (AndroidApp, error)
}

// ErrPackageLocked is a package changed once a file of the app has been
// downloaded: Play never takes another package for an app.
var ErrPackageLocked = errors.New("store: the Android app's package is fixed")

// ErrPackageTaken is a package another Android app has: another project's,
// or another of the project's apps'.
var ErrPackageTaken = errors.New("store: another app has the Android package")

// AndroidApp is the Android app of one of a project's apps, as kept.
type AndroidApp struct {
	ProjectID string
	// App is the project's app it is of: "" for its main app, else one of
	// the project's apps' names (store.App).
	App string
	// PackageID is its Play Store package (live.inframan.apnidukaan).
	PackageID string
	// AppName is the store's and the system's name (50 characters at most),
	// LauncherName the one under its icon (30).
	AppName      string
	LauncherName string
	VersionCode  int
	VersionName  string
	// Keystore and KeystorePassword are the upload key, sealed; nil before
	// the first download. UploadSHA256 is its certificate's fingerprint.
	Keystore         []byte
	KeystorePassword []byte
	UploadSHA256     string
	// PlaySHA256 is Play's app signing key's fingerprint, once pasted.
	PlaySHA256 string
	// LockedAt is when the first file was downloaded; nil before.
	LockedAt *time.Time
	// AssetLinksSHA is the commit that last wrote assetlinks.json naming the
	// fingerprints the app has; "" where none has since they changed.
	AssetLinksSHA string
	// Icon is what icon its newest build was given: a fingerprint of the
	// live app's logo, or "letter" where it had none and the service drew
	// the name's first letter; "" before a build since RAK kept it.
	Icon      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Locked says the package is fixed.
func (a AndroidApp) Locked() bool { return a.LockedAt != nil }

// Fingerprints are the certificates' SHA-256 the app's site names: the
// upload key's and Play's, each once, in that order.
func (a AndroidApp) Fingerprints() []string {
	var out []string
	for _, f := range []string{a.UploadSHA256, a.PlaySHA256} {
		if f != "" && (len(out) == 0 || out[0] != f) {
			out = append(out, f)
		}
	}
	return out
}

// AssetLinksKey is what the app's assetlinks.json says, in short: its
// package and fingerprints.
func (a AndroidApp) AssetLinksKey() string {
	key := a.PackageID
	for _, f := range a.Fingerprints() {
		key += " " + f
	}
	return key
}

// AndroidEdit is what UpdateAndroidApp writes: each field set is written,
// each nil left.
type AndroidEdit struct {
	PackageID    *string
	AppName      *string
	LauncherName *string
	PlaySHA256   *string
}

// An Android build (docs/plans/android-app.md, Builds): an APK or AAB of
// one of the project's Android apps, packaged on the server apart from the
// page that asked for it, its file kept for its owner to download. A project
// builds one at a time, whichever of its apps it is of. Like AndroidApps, it
// is Postgres's alone.
type AndroidBuilds interface {
	// StartAndroidBuild keeps a new build of b's project, app, kind and
	// version, building: started is false, and the build under way returned
	// (of whichever of the project's apps), where the project builds one
	// already. A build that stopped beating before staleBefore fails first
	// (StaleAndroidBuild), as the process that ran it has gone.
	StartAndroidBuild(ctx context.Context, b AndroidBuild, staleBefore time.Time) (build AndroidBuild, started bool, err error)
	// BeatAndroidBuild says the build is still being made.
	BeatAndroidBuild(ctx context.Context, id string) error
	// FinishAndroidBuild keeps the build's file, ready until expires; the
	// files of the earlier builds of its app and its kind are let go of.
	FinishAndroidBuild(ctx context.Context, id string, file AndroidFile, expires time.Time) (AndroidBuild, error)
	// FailAndroidBuild ends the build with why, its owner's sentence.
	FailAndroidBuild(ctx context.Context, id, why string) (AndroidBuild, error)
	// LatestAndroidBuilds are the newest build of each kind of the
	// project's app ("" its main app), without their files, a build that
	// stopped beating before staleBefore failed and every file expired by
	// now let go of first.
	LatestAndroidBuilds(ctx context.Context, projectID, app string, staleBefore, now time.Time) ([]AndroidBuild, error)
	// AndroidBuildUnderWay is the project's build under way, of whichever
	// of its apps, without its file, a build that stopped beating before
	// staleBefore failed first; ErrNotFound where none is.
	AndroidBuildUnderWay(ctx context.Context, projectID string, staleBefore time.Time) (AndroidBuild, error)
	// AndroidBuildFile is a ready build of the project's app, with its
	// file: ErrNotFound for another project's or another app's, one not
	// ready, or one whose file expired by now or was let go of.
	AndroidBuildFile(ctx context.Context, projectID, app, id string, now time.Time) (AndroidBuild, []byte, error)
}

// An Android build's status.
type AndroidBuildStatus string

const (
	AndroidBuilding AndroidBuildStatus = "building"
	AndroidReady    AndroidBuildStatus = "ready"
	AndroidFailed   AndroidBuildStatus = "failed"
)

// StaleAndroidBuild is why a build whose process stopped beating failed.
const StaleAndroidBuild = "RAK restarted while it built your Android app. Build it again."

// AndroidBuild is a build, as kept.
type AndroidBuild struct {
	ID        string
	ProjectID string
	// App is the project's app the build is of: "" for its main app.
	App         string
	Kind        string // apk or aab
	Status      AndroidBuildStatus
	VersionCode int
	VersionName string
	Filename    string
	ContentType string
	Size        int64
	// HasFile says its file is kept, to download.
	HasFile     bool
	Error       string
	HeartbeatAt time.Time
	CreatedAt   time.Time
	FinishedAt  *time.Time
	ExpiresAt   *time.Time
}

// AndroidFile is a build's file.
type AndroidFile struct {
	Name        string
	ContentType string
	Data        []byte
}
