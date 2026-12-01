package inframan

import (
	"context"
	"errors"
	"fmt"

	sdk "github.com/inframan-tech/inframan-go"
)

// An app's own keys (its owner's Razorpay account: web/app_payments.go) are
// kept as Inframan infrastructure secrets, which the app's inframan.yaml
// names in web's secrets: and Inframan puts in its environment at deploy
// time. A value passes through RAK's process once, on its way to Inframan,
// and is never kept, logged or answered.

// Secrets is Inframan's infrastructure secrets, as RAK keeps an app's keys
// there. NewSDK's Platform is one; tests use a fake.
type Secrets interface {
	// SetSecret keeps value under name on the infrastructure, replacing a
	// secret of that name.
	SetSecret(ctx context.Context, infrastructureID, name, value string) error
	// DeleteSecret forgets the secret of that name; none is nothing.
	DeleteSecret(ctx context.Context, infrastructureID, name string) error
}

// ErrSecretsNotAllowed is Inframan refusing RAK's service account its
// secrets: create_infra_secret and delete_infra_secret are a person's
// (console and CLI), not an agent's, and a service account calls only what
// an agent may.
var ErrSecretsNotAllowed = errors.New("inframan: RAK's service account may not keep the infrastructure's secrets " +
	"(create_infra_secret and delete_infra_secret are a person's capabilities on Inframan)")

var _ Secrets = (*sdkPlatform)(nil)

// secretsErr is err, read as ErrSecretsNotAllowed where Inframan refused
// the service account the capability; never the value it was sent.
func secretsErr(capability string, err error) error {
	var e *sdk.Error
	if errors.As(err, &e) {
		if e.Status == 403 || e.Code == "service_account_scope" {
			return fmt.Errorf("%w: %s answered %d %s", ErrSecretsNotAllowed, capability, e.Status, e.Code)
		}
		return fmt.Errorf("inframan: %s: %d %s: %s", capability, e.Status, e.Code, e.Message)
	}
	return fmt.Errorf("inframan: %s could not be reached: %w", capability, err)
}

func (p *sdkPlatform) SetSecret(ctx context.Context, infrastructureID, name, value string) error {
	if infrastructureID == "" || name == "" || value == "" {
		return errors.New("inframan: a secret needs its infrastructure, its name and its value")
	}
	err := p.c.Call(ctx, "create_infra_secret", map[string]any{
		"infrastructure_id": infrastructureID, "name": name, "value": value}, nil)
	if err != nil {
		return secretsErr("create_infra_secret", err)
	}
	return nil
}

func (p *sdkPlatform) DeleteSecret(ctx context.Context, infrastructureID, name string) error {
	var listed struct {
		Secrets []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"secrets"`
	}
	if err := p.c.Call(ctx, "list_infra_secrets", map[string]any{"infrastructure_id": infrastructureID}, &listed); err != nil {
		return secretsErr("list_infra_secrets", err)
	}
	for _, s := range listed.Secrets {
		if s.Name != name {
			continue
		}
		if err := p.c.Call(ctx, "delete_infra_secret", map[string]any{
			"infrastructure_id": infrastructureID, "secret_id": s.ID}, nil); err != nil {
			return secretsErr("delete_infra_secret", err)
		}
	}
	return nil
}
