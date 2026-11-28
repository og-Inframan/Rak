package engine

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// An engine app's image is made FROM rak-engine's (docs/plans/engine-switch.md):
// the image RAK's own engine service serves, read from Inframan as RAK reads
// everything of it, and written into each app's root Dockerfile pinned by its
// digest, so an app's image is the engine it was given until RAK gives it
// another.

// Caller is Inframan's API as the SDK's client calls it (sdk.Client's Call).
type Caller interface {
	Call(ctx context.Context, name string, args map[string]any, out any) error
}

// ImageOptions say where RAK's engine service is.
type ImageOptions struct {
	// InfrastructureID is the infrastructure RAK's own application runs on
	// (RAK_INFRASTRUCTURE_ID: Prod, as every app's).
	InfrastructureID string
	// Application is RAK's own application ("rak") and Service its engine
	// service ("engine").
	Application string
	Service     string
	// TTL is how long an image read is kept before it is read again (5
	// minutes): a release of the engine reaches apps given a server after it
	// within that.
	TTL time.Duration
	// Now is the clock (time.Now).
	Now func() time.Time
}

// ErrNotReleased is RAK's engine service not serving yet: no such service in
// RAK's application, or none of its releases serving.
var ErrNotReleased = errors.New("engine: RAK's engine service is not released yet")

// NotReleasedError says which of the engine's parts is missing.
type NotReleasedError struct{ Why string }

func (e *NotReleasedError) Error() string {
	return "engine: RAK's engine service is not released yet: " + e.Why
}
func (e *NotReleasedError) Is(target error) bool { return target == ErrNotReleased }

// Images reads the engine's image through Inframan, keeping it TTL.
type Images struct {
	c Caller
	o ImageOptions

	mu        sync.Mutex
	serviceID string
	image     string
	readAt    time.Time
}

// NewImages reads the engine's image with c.
func NewImages(c Caller, o ImageOptions) *Images {
	if o.Application == "" {
		o.Application = "rak"
	}
	if o.Service == "" {
		o.Service = "engine"
	}
	if o.TTL <= 0 {
		o.TTL = 5 * time.Minute
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Images{c: c, o: o}
}

// Names are where the engine is looked for: RAK's application and its engine
// service, as NewImages has them.
func (i *Images) Names() ImageOptions {
	return ImageOptions{Application: i.o.Application, Service: i.o.Service}
}

// digestRe is an image pinned by its digest: a repository, a tag or none,
// then @sha256: and 64 hex digits.
var digestRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._:/-]*[a-z0-9](:[A-Za-z0-9_][A-Za-z0-9._-]{0,127})?@sha256:[0-9a-f]{64}$`)

// Pinned says image names its digest: what a Dockerfile's FROM takes so a
// tag pushed again never changes what an app is built from.
func Pinned(image string) bool { return digestRe.MatchString(image) }

// Image is the image engine apps are built FROM: the engine service's
// serving deployment's, pinned by its digest. An error that is ErrNotReleased
// says the service is not serving yet.
func (i *Images) Image(ctx context.Context) (string, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	now := i.o.Now()
	if i.image != "" && now.Sub(i.readAt) < i.o.TTL {
		return i.image, nil
	}
	if i.serviceID == "" {
		id, err := i.findService(ctx)
		if err != nil {
			return "", err
		}
		i.serviceID = id
	}
	image, err := i.serving(ctx)
	if err != nil {
		return "", err
	}
	i.image, i.readAt = image, now
	return image, nil
}

// findService is the engine service's ID in RAK's application.
func (i *Images) findService(ctx context.Context) (string, error) {
	var apps []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Status   string `json:"status"`
		Services []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"services"`
	}
	args := map[string]any{"status": "active"}
	if i.o.InfrastructureID != "" {
		args["infrastructure_id"] = i.o.InfrastructureID
	}
	if err := i.c.Call(ctx, "list_applications", args, &apps); err != nil {
		return "", fmt.Errorf("engine: RAK's applications could not be read: %w", err)
	}
	found := false
	for _, a := range apps {
		if a.Name != i.o.Application || (a.Status != "" && a.Status != "active") {
			continue
		}
		found = true
		for _, s := range a.Services {
			if s.Name == i.o.Service && s.ID != "" {
				return s.ID, nil
			}
		}
	}
	if !found {
		return "", &NotReleasedError{Why: fmt.Sprintf("Inframan has no active application %s", i.o.Application)}
	}
	return "", &NotReleasedError{Why: fmt.Sprintf("the application %s has no service %s", i.o.Application, i.o.Service)}
}

// serving is the image the engine service's serving deployment runs.
func (i *Images) serving(ctx context.Context) (string, error) {
	var svc struct {
		ActiveDeploymentID string `json:"active_deployment_id"`
	}
	if err := i.c.Call(ctx, "get_service", map[string]any{"service_id": i.serviceID}, &svc); err != nil {
		return "", fmt.Errorf("engine: the engine service could not be read: %w", err)
	}
	if svc.ActiveDeploymentID == "" {
		return "", &NotReleasedError{Why: fmt.Sprintf("the service %s has no release serving", i.o.Service)}
	}
	var d struct {
		ImageURL string `json:"image_url"`
	}
	if err := i.c.Call(ctx, "get_deployment", map[string]any{"deployment_id": svc.ActiveDeploymentID}, &d); err != nil {
		return "", fmt.Errorf("engine: the engine service's serving deployment could not be read: %w", err)
	}
	image := strings.TrimSpace(d.ImageURL)
	if image == "" {
		return "", &NotReleasedError{Why: fmt.Sprintf("the service %s's serving deployment names no image", i.o.Service)}
	}
	if !Pinned(image) {
		return "", fmt.Errorf("engine: the engine service serves %q, which is not pinned by its digest", image)
	}
	return image, nil
}
