package store

import (
	"context"
	"time"
)

// Online payments of a project's app (web/app_payments.go): its owner's own
// Razorpay account connected on the project page. RAK keeps only that it is
// connected, the keys' mode and when; the keys are Inframan's, as the
// infrastructure's secrets the app's web service names, and never pass
// through RAK's database, logs or chat.
//
// AppPayments is not part of Store, as AndroidApps is not. Postgres has it.
type AppPayments interface {
	// AppPayment is the project's connection; ErrNotFound where it has none.
	AppPayment(ctx context.Context, projectID string) (AppPayment, error)
	// SetAppPayment keeps the project's connection as p says it: made, or
	// connected again (its mode and its time, now).
	SetAppPayment(ctx context.Context, p AppPayment) (AppPayment, error)
	// DeleteAppPayment forgets the project's connection; none is nothing.
	DeleteAppPayment(ctx context.Context, projectID string) error
}

// AppPayment is a project's app's payments connection, as kept.
type AppPayment struct {
	ProjectID string
	// Provider is razorpay, the one there is.
	Provider string
	// Mode is the keys': test (no money moves) or live.
	Mode        string
	ConnectedAt time.Time
	UpdatedAt   time.Time
}
