package spec

// Online payments (payments:, a collection's pay:): what Validate checks of
// them. Added beside validate.go, additively.

// payments checks the app's payments: its provider.
func (v *validator) payments() {
	p := v.a.Payments
	if p == nil {
		return
	}
	switch p.Provider {
	case PaymentsRazorpay:
	case "":
		v.add("payments.provider", "Name the provider: payments: { provider: razorpay }.")
	default:
		v.add("payments.provider", "%s is not a payment provider the engine knows: the one there is is razorpay.", quote(p.Provider))
	}
}

// pay checks a collection's pay: who pays, the amount, the flow it moves
// and the states and steps it names.
func (v *validator) pay(path string, c *Collection, p *Pay) {
	by := p.By
	if len(by) == 0 && c.Checkout != nil {
		by = c.Checkout.By
	}
	v.by(join(path, "by"), by, true, "pay")
	for _, r := range by {
		if r == "system" || r == "anyone" {
			v.add(join(path, "by"), "%s cannot pay: a payment is a signed-in person's, so by names their role.", r)
		}
	}
	v.required(join(path, "amount"), p.Amount, "the amount a row is paid, an expression over it in rupees (amount: grand_total)")
	v.expr(join(path, "when"), p.When)
	v.message(join(path, "refused"), p.Refused)
	v.message(join(path, "description"), p.Description)
	if v.a.Currency != "" && v.a.Currency != "INR" {
		v.add(join(path, "amount"), "Online payments are taken in rupees: the app's currency is INR, not %s.", v.a.Currency)
	}

	if p.Flow == "" {
		v.add(join(path, "flow"), "Name the flow a payment moves (flow: payment_status): the engine takes it to paid when the money comes.")
		return
	}
	f := c.Flow(p.Flow)
	if f == nil {
		msg := quote(p.Flow) + " is no flow of " + c.Name + "."
		var names []string
		for _, x := range c.Flows {
			if x != nil {
				names = append(names, x.Name)
			}
		}
		if s := suggest(p.Flow, names); s != "" {
			msg += " Did you mean " + s + "?"
		}
		v.add(join(path, "flow"), "%s A payment moves a flow of the row: declare one (payment_status) with a state it waits in and the paid state.", msg)
		return
	}
	systemStep := func(key, state, what string) {
		kp := join(path, key)
		if state == "" {
			if key == "paid" {
				v.add(kp, "Name the state a payment takes the row to (paid: paid), a state of %s.", f.Name)
			}
			return
		}
		if !hasValue(f.States, state) {
			v.add(kp, "%s is no state of %s; its states are %s.", quote(state), f.Name, listWords(f.States))
			return
		}
		for _, t := range f.Transitions {
			if t == nil || t.To != state {
				continue
			}
			for _, tm := range transitionTerms(t) {
				if hasRole(tm.Roles, "system") && tm.After == "" {
					return
				}
			}
		}
		v.add(kp, "The engine takes %s to %s as the system when %s, so give %s a step to it by: system (from the state a row waits for payment in), as %s: { from: awaiting_payment, to: %s, by: system }.",
			f.Name, state, what, f.Name, state, state)
	}
	systemStep("paid", p.Paid, "a payment comes")
	systemStep("failed", p.Failed, "a payment fails")
	if p.Paid != "" && p.Paid == p.Failed {
		v.add(join(path, "failed"), "A failed payment takes the row to another state than a paid one.")
	}

	if p.Refund == "" {
		return
	}
	var t *Transition
	for _, x := range f.Transitions {
		if x != nil && x.Name == p.Refund {
			t = x
		}
	}
	if t == nil {
		var names []string
		for _, x := range f.Transitions {
			if x != nil {
				names = append(names, x.Name)
			}
		}
		msg := quote(p.Refund) + " is no step of " + f.Name + "."
		if s := suggest(p.Refund, names); s != "" {
			msg += " Did you mean " + s + "?"
		}
		v.add(join(path, "refund"), "%s The refund is the step of %s whose taking refunds the payment (refund: { from: %s, to: refunded, by: owner }).", msg, f.Name, orWord(p.Paid, "paid"))
		return
	}
	person := false
	for _, tm := range transitionTerms(t) {
		for _, r := range tm.Roles {
			if r != "system" {
				person = true
			}
		}
	}
	if !person {
		v.add(join(path, "refund"), "%s is the system's step; a refund is taken by a person (by: owner), who is shown it as a step of %s.", t.Name, f.Name)
	}
	if t.To == p.Paid {
		v.add(join(path, "refund"), "The refund step goes to %s, the paid state; give it a state of its own (to: refunded).", t.To)
	}
}

// transitionTerms are t's terms: its roles' own where `by` is a map, else
// its one set of terms.
func transitionTerms(t *Transition) []*Terms {
	if len(t.Terms) > 0 {
		return t.Terms
	}
	return []*Terms{{Roles: t.By, From: t.From, When: t.When, After: t.After}}
}

func orWord(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
