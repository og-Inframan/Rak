package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/og-inframan/rak/engine/expr"
	"github.com/og-inframan/rak/engine/filter"
	"github.com/og-inframan/rak/engine/payments"
	"github.com/og-inframan/rak/engine/spec"
	"github.com/og-inframan/rak/engine/store"
)

// Online payments (payments:, a collection's pay:; FORMAT.md's Payments).
// The app's owner connects their own Razorpay account on RAK's project
// page; RAK writes `payments: { provider: razorpay }` and puts the keys in
// the server's environment (Options.Payments). A collection's pay says who
// pays a row, its amount (worked out here, never sent by the person), when
// it may be paid, and the flow the money moves: the engine takes the step
// to Paid as the system once Razorpay says the money came (Checkout's
// signed answer, checked and read back, or the webhook), to Failed when a
// payment failed, and the step Refund, a person's, refunds the payment
// before it is taken.
//
// What each payment is, is kept in an engine collection of its own,
// PaymentsCollection: the row it is of, Razorpay's order, the amount in
// paise, its status and Razorpay's payment and refund. It has no access, so
// no person reads it but through the routes here, and the app's own rows
// say what the payment did by their flow. A payment is idempotent by its
// status: a webhook told twice, or after Checkout's answer, finds it paid
// and does nothing.

// PaymentsCollection is the engine's own collection of payments, which no
// app collection can be named (a name starts with a letter).
const PaymentsCollection = "_payments"

// The statuses of a payment kept.
const (
	PaymentCreated   = "created"   // an order made, not paid yet
	PaymentPaid      = "paid"      // the money came
	PaymentFailed    = "failed"    // the last try failed; the order may be paid again
	PaymentRefunding = "refunding" // a refund asked for, Razorpay not answered yet
	PaymentRefunded  = "refunded"  // refunded
)

// Codes of a payment's refusals.
const (
	CodePaymentsOff     = "payments_off"     // 409: the app takes no payment online now
	CodePaymentProvider = "payment_provider" // 502: Razorpay refused or did not answer
)

// The sentences.
const (
	msgPaymentsOff  = "Online payment is not set up for this app yet."
	msgNotPaid      = "This is not paid online."
	msgPaidAlready  = "This is paid already."
	msgNotPayable   = "This cannot be paid online now."
	msgNothingToPay = "There is nothing to pay."
	msgBadPayment   = "The payment could not be verified. If money left your account, it is refunded by Razorpay; try again."
	msgProviderDown = "Razorpay did not answer. Try again in a minute."
)

// paymentsCollection is PaymentsCollection's definition.
func paymentsCollection() *spec.Collection {
	text := func(n string) *spec.Field { return &spec.Field{Name: n, Type: spec.TypeText} }
	return &spec.Collection{
		Name: PaymentsCollection,
		Fields: []*spec.Field{
			text("of_collection"), text("of_row"), text("provider"), text("mode"),
			{Name: "order_id", Type: spec.TypeText, Unique: true},
			{Name: "amount_paise", Type: spec.TypeInt},
			text("currency"), text("status"), text("payment_id"), text("method"),
			text("refund_id"), text("error"),
			{Name: "paid_at", Type: spec.TypeTimestamp},
			{Name: "refunded_at", Type: spec.TypeTimestamp},
		},
		Timestamps: true,
	}
}

// paysOnline says some collection of app is paid for online.
func paysOnline(app *spec.App) bool {
	for _, c := range app.Collections {
		if c != nil && c.Pay != nil {
			return true
		}
	}
	return false
}

// storedApp is the app as its store keeps it: its collections, and the
// engine's payments where a collection is paid for online.
func (e *Engine) storedApp() *spec.App {
	if !paysOnline(e.App) {
		return e.App
	}
	cp := *e.App
	cp.Collections = append(append([]*spec.Collection{}, e.App.Collections...), paymentsCollection())
	return &cp
}

// PaymentsOn says the app takes payment online now: it declares payments,
// a collection is paid for, and the provider's keys were given.
func (e *Engine) PaymentsOn() bool {
	p := e.App.Payments
	return p != nil && p.Provider == spec.PaymentsRazorpay && e.pay != nil && paysOnline(e.App)
}

// PaymentsDoc is how the app takes payment online, as the schema and GET
// /api/_payments say it (added, additive).
type PaymentsDoc struct {
	// Enabled says a person may pay online now.
	Enabled  bool   `json:"enabled"`
	Provider string `json:"provider,omitempty"`
	// Mode is the keys' mode: test (no money moves) or live.
	Mode string `json:"mode,omitempty"`
	// Reason is why it is not enabled: not_declared (the app declares no
	// payments: RAK writes it as the owner connects Razorpay) or
	// not_connected (no keys in the server's environment).
	Reason string `json:"reason,omitempty"`
	// Collections are the collections paid for online, each with who pays.
	Collections []PayDoc `json:"collections"`
}

// PayDoc is a collection paid for online.
type PayDoc struct {
	Collection string   `json:"collection"`
	By         []string `json:"by"`
	Flow       string   `json:"flow"`
	Paid       string   `json:"paid"`
	Failed     string   `json:"failed,omitempty"`
	Refund     string   `json:"refund,omitempty"`
}

// Payments is how the app takes payment online; nil where it declares
// none and no collection is paid for.
func (e *Engine) Payments() *PaymentsDoc {
	if e.App.Payments == nil && !paysOnline(e.App) {
		return nil
	}
	d := &PaymentsDoc{Collections: []PayDoc{}}
	if e.App.Payments != nil {
		d.Provider = e.App.Payments.Provider
	}
	for _, c := range e.App.Collections {
		if c == nil || c.Pay == nil {
			continue
		}
		d.Collections = append(d.Collections, PayDoc{Collection: c.Name, By: payBy(c), Flow: c.Pay.Flow,
			Paid: c.Pay.Paid, Failed: c.Pay.Failed, Refund: c.Pay.Refund})
	}
	switch {
	case e.App.Payments == nil:
		d.Reason = "not_declared"
	case e.pay == nil:
		d.Reason = "not_connected"
	case len(d.Collections) == 0:
		d.Reason = "nothing_paid"
	default:
		d.Enabled = true
		d.Mode = e.pay.Mode()
	}
	return d
}

// payBy is who may pay c's rows: its pay's by, else its checkout's.
func payBy(c *spec.Collection) []string {
	if len(c.Pay.By) > 0 {
		return c.Pay.By
	}
	if c.Checkout != nil {
		return c.Checkout.By
	}
	return nil
}

// PaymentStart is what Checkout is opened with: POST
// /api/c/<collection>/<id>/pay's answer. Amount is in paise.
type PaymentStart struct {
	Provider    string        `json:"provider"`
	Mode        string        `json:"mode"`
	KeyID       string        `json:"key_id"`
	OrderID     string        `json:"order_id"`
	Amount      int64         `json:"amount"`
	Currency    string        `json:"currency"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Prefill     PaymentPerson `json:"prefill"`
}

// PaymentPerson is who pays, as Checkout is told them.
type PaymentPerson struct {
	Name    string `json:"name,omitempty"`
	Email   string `json:"email,omitempty"`
	Contact string `json:"contact,omitempty"`
}

// PaymentProof is Checkout's answer: Razorpay's order, its payment and the
// signature over both.
type PaymentProof struct {
	OrderID   string `json:"razorpay_order_id"`
	PaymentID string `json:"razorpay_payment_id"`
	Signature string `json:"razorpay_signature"`
}

// payColl is coll where it is paid for online, with the payments on and me
// one who may pay.
func (e *Engine) payColl(me Me, coll string) (*spec.Collection, error) {
	c, err := e.flColl(coll)
	if err != nil {
		return nil, err
	}
	if c.Pay == nil {
		return nil, Refuse(404, CodeNotFound, msgNotPaid)
	}
	if !e.PaymentsOn() {
		return nil, Refuse(409, CodePaymentsOff, msgPaymentsOff)
	}
	if !meHoldsAny(me, payBy(c)) {
		return nil, flForbidden(flMsgNotAllowed)
	}
	return c, nil
}

// Pay starts the online payment of the row of coll idOrKey names, as me:
// Razorpay's order for the row's amount, which the server works out, and
// what Checkout is opened with. A row with an order of that amount not yet
// paid is given the same order, so a second tab pays the same one.
func (e *Engine) Pay(ctx context.Context, me Me, coll, idOrKey string) (PaymentStart, error) {
	c, err := e.payColl(me, coll)
	if err != nil {
		return PaymentStart{}, err
	}
	var start PaymentStart
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		row, err := e.Find(ctx, tx, me, c, idOrKey)
		if err != nil {
			return err
		}
		if row, err = flLockRow(ctx, tx, c, row); err != nil {
			return err
		}
		scope := e.Scope(ctx, tx, me, c, row, Record{})
		if c.Pay.When != "" {
			ok, err := e.Expr.Bool(exprSource(c.Pay.When), scope)
			if err != nil {
				return err
			}
			if !ok {
				return flConflict(e.message(c.Pay.Refused, scope, msgNotPayable))
			}
		}
		amount, err := e.payAmount(c, scope)
		if err != nil {
			return err
		}
		id := flString(row["id"])
		kept, err := e.paymentsOf(ctx, tx, c, id)
		if err != nil {
			return err
		}
		var reuse store.Row
		for _, p := range kept {
			switch flString(p["status"]) {
			case PaymentPaid, PaymentRefunding, PaymentRefunded:
				return flConflict(msgPaidAlready)
			case PaymentCreated, PaymentFailed:
				if n, _ := flInt(p["amount_paise"]); n == amount && reuse == nil && flString(p["mode"]) == e.pay.Mode() {
					reuse = p
				}
			}
		}
		description := e.message(c.Pay.Description, scope, Humanize(singular(c.Name)))
		start = PaymentStart{
			Provider: e.pay.Provider(), Mode: e.pay.Mode(), KeyID: e.pay.KeyID(),
			Amount: amount, Currency: currencyOf(e.App), Name: e.appTitle(), Description: description,
			Prefill: PaymentPerson{Name: me.User.Name, Email: me.User.Email, Contact: me.User.Phone},
		}
		if reuse != nil {
			start.OrderID = flString(reuse["order_id"])
			return nil
		}
		// Razorpay's order is made in the row's lock, so two tabs paying
		// at once make one: the second waits, and is given the first's.
		order, err := e.pay.CreateOrder(ctx, payments.OrderRequest{
			Amount: amount, Currency: start.Currency, Receipt: id,
			Notes: map[string]string{"app": e.App.Name, "collection": c.Name, "row": id},
		})
		if err != nil {
			return providerRefusal(err)
		}
		if _, err := tx.Insert(ctx, PaymentsCollection, store.Row{
			"of_collection": c.Name, "of_row": id, "provider": e.pay.Provider(), "mode": e.pay.Mode(),
			"order_id": order.ID, "amount_paise": amount, "currency": start.Currency, "status": PaymentCreated,
		}); err != nil {
			return err
		}
		start.OrderID = order.ID
		return nil
	})
	if err != nil {
		return PaymentStart{}, e.Refused(err)
	}
	return start, nil
}

// payAmount is c's pay amount over scope, in paise, above zero: worked out
// from the row, never sent.
func (e *Engine) payAmount(c *spec.Collection, scope expr.Scope) (int64, error) {
	v, err := e.Expr.Value(exprSource(c.Pay.Amount), scope)
	if err != nil {
		return 0, err
	}
	rupees, ok := flFloat(v)
	if !ok {
		return 0, fmt.Errorf("core: %s's pay amount is %T, not money", c.Name, v)
	}
	paise := payments.Paise(rupees)
	if paise <= 0 {
		return 0, flConflict(msgNothingToPay)
	}
	return paise, nil
}

// VerifyPayment takes Checkout's answer for the row of coll idOrKey names,
// as me: the signature checked, the payment read back from Razorpay (an
// authorized one captured), and the row's flow taken to its paid state. It
// answers the row.
func (e *Engine) VerifyPayment(ctx context.Context, me Me, coll, idOrKey string, proof PaymentProof) (Record, error) {
	c, err := e.payColl(me, coll)
	if err != nil {
		return nil, err
	}
	if !e.pay.VerifyPayment(proof.OrderID, proof.PaymentID, proof.Signature) {
		return nil, Refuse(400, CodeInvalid, msgBadPayment)
	}
	var rowID string
	var kept store.Row
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		row, err := e.Find(ctx, tx, me, c, idOrKey)
		if err != nil {
			return err
		}
		rowID = flString(row["id"])
		kept, err = tx.GetBy(ctx, PaymentsCollection, "order_id", proof.OrderID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && (flString(kept["of_collection"]) != c.Name || flString(kept["of_row"]) != rowID)) {
			return Refuse(400, CodeInvalid, msgBadPayment)
		}
		return err
	})
	if err != nil {
		return nil, e.Refused(err)
	}
	if st := flString(kept["status"]); st != PaymentPaid && st != PaymentRefunding && st != PaymentRefunded {
		p, err := e.capturedPayment(ctx, kept, proof.PaymentID)
		if err != nil {
			return nil, err
		}
		if err := e.markPaid(ctx, kept, p); err != nil {
			return nil, e.Refused(err)
		}
	}
	return e.Get(ctx, me, c.Name, rowID)
}

// capturedPayment is Razorpay's payment id of the order kept, read back
// and captured where it is only authorized: its order and amount must be
// the kept order's.
func (e *Engine) capturedPayment(ctx context.Context, kept store.Row, id string) (payments.Payment, error) {
	p, err := e.pay.Payment(ctx, id)
	if err != nil {
		return payments.Payment{}, providerRefusal(err)
	}
	amount, _ := flInt(kept["amount_paise"])
	if p.OrderID != flString(kept["order_id"]) || p.Amount != amount {
		e.logf(slog.LevelWarn, "rak-engine: a payment is not of its order", "payment", p.ID, "order", flString(kept["order_id"]))
		return payments.Payment{}, Refuse(400, CodeInvalid, msgBadPayment)
	}
	switch p.Status {
	case payments.PaymentCaptured:
		return p, nil
	case payments.PaymentAuthorized:
		cp, err := e.pay.Capture(ctx, p.ID, p.Amount, p.Currency)
		if err != nil {
			// Captured meanwhile (the webhook, or Razorpay's own capture):
			// read it again.
			if again, err2 := e.pay.Payment(ctx, id); err2 == nil && again.Status == payments.PaymentCaptured {
				return again, nil
			}
			return payments.Payment{}, providerRefusal(err)
		}
		return cp, nil
	case payments.PaymentFailed:
		msg := "The payment failed."
		if d := strings.TrimSpace(p.ErrorDescription); d != "" {
			msg = "The payment failed: " + strings.TrimRight(d, ".") + "."
		}
		return payments.Payment{}, Refuse(409, CodeConflict, msg)
	}
	return payments.Payment{}, Refuse(409, CodeConflict, "The payment has not gone through yet. Try again in a moment.")
}

// markPaid keeps the payment kept as paid by p and takes its row's flow to
// the pay's paid state, as the system. A payment paid already is left.
func (e *Engine) markPaid(ctx context.Context, kept store.Row, p payments.Payment) error {
	return e.DB.Tx(ctx, func(tx store.Tx) error {
		cur, c, row, err := e.lockPayment(ctx, tx, kept)
		if err != nil || cur == nil {
			return err
		}
		switch flString(cur["status"]) {
		case PaymentPaid, PaymentRefunding, PaymentRefunded:
			return nil
		}
		if _, err := tx.Update(ctx, PaymentsCollection, flString(cur["id"]), store.Row{
			"status": PaymentPaid, "payment_id": p.ID, "method": p.Method, "error": "", "paid_at": e.flNow(),
		}); err != nil {
			return err
		}
		if row == nil {
			return nil
		}
		return e.payStep(ctx, tx, c, row, c.Pay.Paid)
	})
}

// markFailed keeps a failed try of the payment kept, and takes its row's
// flow to the pay's failed state where it names one. A payment paid is
// never failed by a try after it.
func (e *Engine) markFailed(ctx context.Context, kept store.Row, p payments.Payment) error {
	return e.DB.Tx(ctx, func(tx store.Tx) error {
		cur, c, row, err := e.lockPayment(ctx, tx, kept)
		if err != nil || cur == nil {
			return err
		}
		if st := flString(cur["status"]); st != PaymentCreated && st != PaymentFailed {
			return nil
		}
		reason := strings.TrimSpace(p.ErrorDescription)
		if reason == "" {
			reason = "The payment failed."
		}
		if _, err := tx.Update(ctx, PaymentsCollection, flString(cur["id"]), store.Row{
			"status": PaymentFailed, "payment_id": p.ID, "method": p.Method, "error": cutText(reason, 300),
		}); err != nil {
			return err
		}
		if row == nil || c.Pay.Failed == "" {
			return nil
		}
		return e.payStep(ctx, tx, c, row, c.Pay.Failed)
	})
}

// markRefunded keeps the payment kept as refunded by f, and takes its row's
// flow to the refund step's state as the system where it is not there (a
// refund made from Razorpay's dashboard), where a system step goes there.
func (e *Engine) markRefunded(ctx context.Context, kept store.Row, f payments.Refund) error {
	return e.DB.Tx(ctx, func(tx store.Tx) error {
		cur, c, row, err := e.lockPayment(ctx, tx, kept)
		if err != nil || cur == nil {
			return err
		}
		if flString(cur["status"]) == PaymentRefunded {
			return nil
		}
		if _, err := tx.Update(ctx, PaymentsCollection, flString(cur["id"]), store.Row{
			"status": PaymentRefunded, "refund_id": f.ID, "refunded_at": e.flNow(), "error": "",
		}); err != nil {
			return err
		}
		if row == nil || c.Pay.Refund == "" {
			return nil
		}
		fl := c.Flow(c.Pay.Flow)
		if t := flTransition(fl, c.Pay.Refund); t != nil && flString(row[fl.Name]) != t.To {
			return e.payStep(ctx, tx, c, row, t.To)
		}
		return nil
	})
}

// lockPayment locks the payment kept and its row, and reads both again:
// nil where the payment is gone; row nil where its row is gone, or its
// collection is no longer paid for online.
func (e *Engine) lockPayment(ctx context.Context, tx store.Tx, kept store.Row) (cur store.Row, c *spec.Collection, row store.Row, err error) {
	c = e.App.Collection(flString(kept["of_collection"]))
	rowID := flString(kept["of_row"])
	if c != nil && c.Pay != nil {
		// The row first, as Pay and a refund lock it, so none waits on another.
		if err := tx.Lock(ctx, c.Name, []string{rowID}); err != nil {
			return nil, nil, nil, err
		}
	}
	id := flString(kept["id"])
	if err := tx.Lock(ctx, PaymentsCollection, []string{id}); err != nil {
		return nil, nil, nil, err
	}
	cur, err = tx.Get(ctx, PaymentsCollection, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, nil, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	if c == nil || c.Pay == nil {
		return cur, nil, nil, nil
	}
	row, err = tx.Get(ctx, c.Name, rowID)
	if errors.Is(err, store.ErrNotFound) {
		return cur, c, nil, nil
	}
	return cur, c, row, err
}

// payStep takes c's pay flow of row to state as the system, where one of
// its system steps goes there from where the row is (as an on_enter
// transition effect does); where none does, the row stays.
func (e *Engine) payStep(ctx context.Context, tx store.Tx, c *spec.Collection, row store.Row, state string) error {
	if state == "" || flString(row[c.Pay.Flow]) == state {
		return nil
	}
	fl := c.Flow(c.Pay.Flow)
	if fl == nil {
		return nil
	}
	s := stepOf{me: System, role: "system", c: c, fl: fl, at: e.flNow()}
	moved, err := e.effectStep(ctx, tx, s, row, &spec.EffectTransition{Flow: fl.Name, To: state})
	if err != nil {
		return err
	}
	if flString(moved[fl.Name]) != state {
		e.logf(slog.LevelWarn, "rak-engine: a payment could not move its row: no system step goes there from where it is",
			"collection", c.Name, "row", flString(row["id"]), "flow", fl.Name, "from", flString(row[fl.Name]), "to", state)
	}
	return nil
}

// paymentsOf are the payments kept of c's row id, newest first.
func (e *Engine) paymentsOf(ctx context.Context, tx store.Tx, c *spec.Collection, id string) ([]store.Row, error) {
	return tx.Find(ctx, PaymentsCollection, store.Query{
		Where: filter.AndOf(filter.EqOf("of_collection", c.Name), filter.EqOf("of_row", id)),
		Order: []store.Order{{Field: "created_at", Desc: true}},
	})
}

// PaymentWebhook takes a webhook of the provider's: body as it came, its
// signature header. A body that is not the provider's is a refusal; an
// event of an order the app did not make, or one it has heard, changes
// nothing. An error that is not a refusal is the provider's to send again.
func (e *Engine) PaymentWebhook(ctx context.Context, body []byte, signature string) error {
	if !e.PaymentsOn() {
		return Refuse(404, CodePaymentsOff, msgPaymentsOff)
	}
	if !e.pay.VerifyWebhook(body, signature) {
		return Refuse(400, CodeInvalid, "The webhook's signature is not Razorpay's for this app's webhook secret.")
	}
	ev, err := payments.ParseEvent(body)
	if err != nil {
		return Refuse(400, CodeInvalid, "The webhook's body is not Razorpay's.")
	}
	find := func(field, value string) (store.Row, error) {
		if value == "" {
			return nil, nil
		}
		var kept store.Row
		err := e.DB.Tx(ctx, func(tx store.Tx) error {
			var err error
			kept, err = tx.GetBy(ctx, PaymentsCollection, field, value)
			if errors.Is(err, store.ErrNotFound) {
				kept, err = nil, nil
			}
			return err
		})
		return kept, err
	}
	switch ev.Event {
	case "payment.captured", "payment.authorized", "order.paid":
		if ev.Payment == nil {
			return nil
		}
		kept, err := find("order_id", ev.Payment.OrderID)
		if err != nil || kept == nil {
			return err
		}
		if st := flString(kept["status"]); st == PaymentPaid || st == PaymentRefunding || st == PaymentRefunded {
			return nil
		}
		p := *ev.Payment
		if p.Status != payments.PaymentCaptured {
			// Authorized: captured here, as Checkout's answer would be.
			if p, err = e.capturedPayment(ctx, kept, p.ID); err != nil {
				var r *Refusal
				if errors.As(err, &r) && r.Status < 500 {
					e.logf(slog.LevelWarn, "rak-engine: a webhook's payment was not taken", "payment", ev.Payment.ID, "why", r.Message)
					return nil
				}
				return err
			}
		}
		if amount, _ := flInt(kept["amount_paise"]); p.Amount != amount {
			e.logf(slog.LevelWarn, "rak-engine: a captured payment is not its order's amount", "payment", p.ID, "amount", p.Amount, "order_amount", amount)
		}
		return e.markPaid(ctx, kept, p)
	case "payment.failed":
		if ev.Payment == nil {
			return nil
		}
		kept, err := find("order_id", ev.Payment.OrderID)
		if err != nil || kept == nil {
			return err
		}
		return e.markFailed(ctx, kept, *ev.Payment)
	case "refund.processed":
		if ev.Refund == nil {
			return nil
		}
		kept, err := find("payment_id", ev.Refund.PaymentID)
		if err != nil || kept == nil {
			return err
		}
		return e.markRefunded(ctx, kept, *ev.Refund)
	case "refund.failed":
		if ev.Refund == nil {
			return nil
		}
		kept, err := find("payment_id", ev.Refund.PaymentID)
		if err != nil || kept == nil {
			return err
		}
		e.logf(slog.LevelWarn, "rak-engine: Razorpay could not refund a payment", "payment", ev.Refund.PaymentID, "refund", ev.Refund.ID)
		return e.DB.Tx(ctx, func(tx store.Tx) error {
			_, err := tx.Update(ctx, PaymentsCollection, flString(kept["id"]), store.Row{
				"error": "Razorpay could not refund it (" + ev.Refund.ID + "): refund it from Razorpay's dashboard."})
			return err
		})
	}
	return nil
}

// refundStep says t is c's pay's refund, a person's step that refunds the
// row's online payment before it is taken.
func refundStep(c *spec.Collection, fl *spec.Flow, t *spec.Transition) bool {
	return c.Pay != nil && c.Pay.Refund != "" && fl.Name == c.Pay.Flow && t.Name == c.Pay.Refund
}

// refundFirst refunds the online payment of the row of c idOrKey names,
// before me takes t, its pay's refund: where the step may be taken now
// (its terms, from and when, as Transition picks them), and the row was
// paid online. A row with no online payment (cash, a UPI QR) is refunded by
// hand, and its step taken as any is. The refund is asked of Razorpay
// outside the database's transaction, the payment held as refunding while
// it is, so two people never refund it twice.
func (e *Engine) refundFirst(ctx context.Context, me Me, c *spec.Collection, fl *spec.Flow, t *spec.Transition, idOrKey string, in Record) error {
	ts := stepTermsOf(t)
	var kept store.Row
	err := e.DB.Tx(ctx, func(tx store.Tx) error {
		row, err := e.Find(ctx, tx, me, c, idOrKey)
		if err != nil {
			return err
		}
		if row, err = flLockRow(ctx, tx, c, row); err != nil {
			return err
		}
		tm, role, err := e.pickStepTerms(ctx, tx, me, c, row, ts)
		if err != nil {
			return err
		}
		s := stepOf{me: me, role: role, c: c, fl: fl, t: t, tm: tm, at: e.flNow()}
		ok, err := e.stepHolds(ctx, tx, s, row, in)
		if err != nil {
			return err
		}
		if !ok {
			return flConflict(e.message(s.refused(), e.stepScope(ctx, tx, s, row, in), flMsgNotPossible))
		}
		all, err := e.paymentsOf(ctx, tx, c, flString(row["id"]))
		if err != nil {
			return err
		}
		for _, p := range all {
			switch flString(p["status"]) {
			case PaymentRefunding:
				return flConflict("A refund of this is under way already.")
			case PaymentPaid:
				if kept == nil {
					kept = p
				}
			}
		}
		if kept == nil {
			return nil
		}
		if !e.PaymentsOn() {
			return Refuse(409, CodePaymentsOff, "This was paid online, and online payments are not set up now: refund it from Razorpay's dashboard.")
		}
		_, err = tx.Update(ctx, PaymentsCollection, flString(kept["id"]), store.Row{"status": PaymentRefunding})
		return err
	})
	if err != nil || kept == nil {
		return err
	}
	amount, _ := flInt(kept["amount_paise"])
	f, rerr := e.pay.Refund(ctx, flString(kept["payment_id"]), amount, flString(kept["id"]),
		map[string]string{"app": e.App.Name, "collection": c.Name, "row": flString(kept["of_row"])})
	set := store.Row{"status": PaymentRefunded, "refund_id": f.ID, "refunded_at": e.flNow(), "error": ""}
	if rerr != nil {
		set = store.Row{"status": PaymentPaid, "error": cutText("Refund: "+rerr.Error(), 300)}
	}
	err = e.DB.Tx(ctx, func(tx store.Tx) error {
		_, err := tx.Update(ctx, PaymentsCollection, flString(kept["id"]), set)
		return err
	})
	if rerr != nil {
		return providerRefusal(rerr)
	}
	return err
}

// providerRefusal is the refusal of the provider's error: its own words
// where it refused, a 502 either way.
func providerRefusal(err error) error {
	var r *Refusal
	if errors.As(err, &r) {
		return r
	}
	var api *payments.APIError
	if errors.As(err, &api) {
		return Refuse(502, CodePaymentProvider, "Razorpay did not take it: "+api.Sentence())
	}
	return Refuse(502, CodePaymentProvider, msgProviderDown)
}

// currencyOf is the app's currency, INR where unset.
func currencyOf(app *spec.App) string {
	if app.Currency == "" {
		return "INR"
	}
	return app.Currency
}

// appTitle is the app's name as Checkout shows it.
func (e *Engine) appTitle() string {
	return Humanize(strings.ReplaceAll(e.App.Name, "-", "_"))
}

// singular is a collection's name for one of its rows: orders is order.
func singular(name string) string {
	switch {
	case strings.HasSuffix(name, "ies"):
		return strings.TrimSuffix(name, "ies") + "y"
	case strings.HasSuffix(name, "ses"):
		return strings.TrimSuffix(name, "es")
	case strings.HasSuffix(name, "s") && !strings.HasSuffix(name, "ss"):
		return strings.TrimSuffix(name, "s")
	}
	return name
}

func cutText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
