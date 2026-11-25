package store

import (
	"context"
	"errors"
)

// errTrackA is what the contract's new methods answer until track A writes
// them (docs/plans/design-flow.md). Track A deletes this file.
var errTrackA = errors.New("store: not written yet (design flow, track A)")

func (p *Postgres) MessageByID(ctx context.Context, projectID string, id int64) (Message, error) {
	return Message{}, errTrackA
}

func (p *Postgres) DesignHTML(ctx context.Context, projectID string, messageID int64) (string, error) {
	return "", errTrackA
}

func (p *Postgres) ChooseSpecPalette(ctx context.Context, specID string, pal Palette) (Spec, error) {
	return Spec{}, errTrackA
}

func (p *Postgres) QueueDesignBuild(ctx context.Context, specID string, d ChosenDesign) (Spec, Build, error) {
	return Spec{}, Build{}, errTrackA
}

func (p *Postgres) NextAcceptedChange(ctx context.Context, projectID string) (ChangeRequest, error) {
	return ChangeRequest{}, errTrackA
}

func (p *Postgres) PrewarmBuild(ctx context.Context, projectID string) (Build, bool, error) {
	return Build{}, false, errTrackA
}
