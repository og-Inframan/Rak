package config

import (
	"fmt"
	"strings"
)

// releaseWebhook reads RAK_RELEASE_WEBHOOK_SECRET, the bearer token of
// Inframan's release webhook (internal/whatsnew), with what is wrong added to
// problems: a secret too short turns what's new off, and never stops RAK.
// Unset is off too, which the api says as it starts.
func releaseWebhook(getenv Getenv, problems []string) (string, []string) {
	secret := strings.TrimSpace(getenv("RAK_RELEASE_WEBHOOK_SECRET"))
	if secret != "" && len(secret) < MinSecretLen {
		return "", append(problems, fmt.Sprintf("RAK_RELEASE_WEBHOOK_SECRET is %d characters; it must be %d at least "+
			"(openssl rand -hex 32): what's new is off", len(secret), MinSecretLen))
	}
	return secret, problems
}
