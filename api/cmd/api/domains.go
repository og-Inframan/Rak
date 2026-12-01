package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	sdk "github.com/inframan-tech/inframan-go"

	"github.com/og-inframan/rak/api/internal/config"
	"github.com/og-inframan/rak/api/internal/domains"
	"github.com/og-inframan/rak/api/internal/githubapp"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/store"
)

// domainKeeper keeps the projects' own domains (internal/domains): on
// Inframan's infrastructure every project runs on, as RAK's service account,
// written into each project's repository through RAK's GitHub App. Nil where
// the orchestrator's settings are incomplete, or RAK's GitHub App is not set
// up: the card then says own domains are not set up here.
func domainKeeper(cfg config.Config, st *store.Postgres, gh githubapp.GitHub, log *slog.Logger) *domains.Keeper {
	if !cfg.EngineReady() || gh == nil {
		log.Warn("own domains are not set up: they need the orchestrator's settings and RAK's GitHub App")
		return nil
	}
	tokens := sdk.GoogleWorkloadIdentity(cfg.Inframan.URL, cfg.Inframan.InstanceID)
	if cfg.Inframan.Token != "" {
		tokens = sdk.StaticToken(cfg.Inframan.Token)
	}
	client, err := sdk.New(cfg.Inframan.URL,
		sdk.WithInstance(cfg.Inframan.InstanceID),
		sdk.WithTokenSource(tokens),
		sdk.WithUserAgent("rak-api"))
	if err != nil {
		log.Error("own domains are not set up: Inframan's client could not be made", "error", err.Error())
		return nil
	}
	var reserved []string
	for _, u := range []string{cfg.PublicURL, cfg.KitPublicURL, config.DefaultPublicURL} {
		if d := domains.Reserved(u); d != "" {
			reserved = append(reserved, d)
		}
	}
	return domains.New(domains.Config{
		InfrastructureID: cfg.Inframan.InfrastructureID,
		Branch:           "main",
		Reserved:         reserved,
		Log:              log,
	}, st, inframan.NewDomains(client), gh)
}

// runDomains runs the keeper until ctx ends, started again a minute after a
// panic: it is never the end of the web API.
func runDomains(ctx context.Context, k *domains.Keeper, log *slog.Logger) {
	for {
		func() {
			defer func() {
				if v := recover(); v != nil {
					log.Error("the own domains' keeper stopped; starting it again", "error", fmt.Sprint(v))
				}
			}()
			_ = k.Run(ctx)
		}()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}
