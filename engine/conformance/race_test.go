package conformance

import (
	"fmt"
	"sync"
	"testing"
)

// TestCheckoutRace: checkouts racing for the last units of a product. The
// Go code locks the products (FOR UPDATE, in product order) and takes the
// stock in the transaction that places the order, so exactly as many
// orders are placed as there are units, the rest are told the product is
// out of stock, and stock never goes below 0. pg only: mem runs one
// transaction at a time, so nothing races there.
func TestCheckoutRace(t *testing.T) {
	eachBackend(t, func(t *testing.T, b backend) {
		if b.name != "pg" {
			check(t, nil, "race", "(pg only)", func(c *C) {
				c.Skipf("pg only: store/mem runs one transaction at a time, so checkouts cannot race on it")
			})
			return
		}
		s := boot(t, b)
		var tanyaID string
		products := map[string]string{}
		check(t, s, "setup", "Tanya open, the racing products, the racers", func(c *C) {
			tanya := c.one(owner, "shops", "slug", "tanya-agency")
			if tanya == nil {
				c.Fatalf("setup: no shop slug=tanya-agency")
			}
			tanyaID = str(tanya, "id")
			if r := c.patch(owner, pRow("shops", tanyaID), J{"opens_at": "00:00", "closes_at": "23:59"}); r.status != 200 {
				c.Fatalf("setup: Tanya's hours: %s", r)
			}
			for _, name := range []string{"Last Unit", "Few Units", "Pair A", "Pair B"} {
				r := c.post(owner, pColl("products"), J{"shop": tanyaID, "name": name, "unit": "1", "price": 10, "stock_count": 100})
				if !r.created() {
					c.Fatalf("setup: %s: %s", name, r)
				}
				products[name] = str(r.obj(), "id")
			}
			for _, p := range racers(10) {
				if r := c.get(p, "/api/me"); r.status != 200 || str(r.obj(), "profile") == "" {
					c.Fatalf("setup: %s's first sign-in: %s", p.label, r)
				}
			}
		})
		ready := func(c *C) { c.need(len(products) == 4, "the racing products (setup)") }

		// race runs one checkout per racer, all let go at once, and answers
		// each racer's answer.
		race := func(c *C, ps []*person, cartOf func(i int) []J) []*resp {
			c.T.Helper()
			out := make([]*resp, len(ps))
			errs := make([]error, len(ps))
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i, p := range ps {
				wg.Add(1)
				go func(i int, p *person) {
					defer wg.Done()
					<-start
					out[i], errs[i] = s.send(p, "POST", checkoutPath, J{"shop": "tanya-agency", "customer_name": p.name,
						"customer_phone": p.phone[3:], "fulfilment": "pickup", "payment_method": "cod", "items": cartOf(i)})
				}(i, p)
			}
			close(start)
			wg.Wait()
			for i, err := range errs {
				if err != nil {
					c.Fatalf("racer %d: %v", i, err)
				}
				if out[i].status == 501 {
					c.Skipf("not built: flows (checkout answers 501)")
				}
			}
			return out
		}
		setStock := func(c *C, name string, n int) {
			c.T.Helper()
			if r := c.patch(owner, pRow("products", products[name]), J{"stock_count": n}); r.status != 200 {
				c.Fatalf("setting %s's stock to %d: %s", name, n, r)
			}
		}
		stockOf := func(c *C, name string) float64 {
			c.T.Helper()
			n, _ := num(c.get(owner, pRow("products", products[name])).obj(), "stock_count")
			return n
		}
		judge := func(c *C, name string, rs []*resp, units int) {
			c.T.Helper()
			won := 0
			for _, r := range rs {
				switch {
				case r.status == 201:
					won++
				case r.status == 409 && r.msg() == "Sorry, "+name+" is out of stock. Please update your cart.":
				default:
					c.Errorf("a racer was answered neither 201 nor the out-of-stock 409: %s", r)
				}
			}
			c.want(won == units, "%d of %d racers placed an order for %d units", won, len(rs), units)
			c.want(stockOf(c, name) == 0, "%s's stock is %v after the race, want 0", name, stockOf(c, name))
		}

		check(t, s, "race", "two checkouts racing for the last unit: exactly one succeeds", func(c *C) {
			ready(c)
			for round := 0; round < 5; round++ {
				setStock(c, "Last Unit", 1)
				rs := race(c, racers(2), func(int) []J { return []J{{"product": products["Last Unit"], "qty": 1}} })
				judge(c, "Last Unit", rs, 1)
			}
		})
		check(t, s, "race", "ten checkouts racing for the last unit: exactly one succeeds", func(c *C) {
			ready(c)
			setStock(c, "Last Unit", 1)
			rs := race(c, racers(10), func(int) []J { return []J{{"product": products["Last Unit"], "qty": 1}} })
			judge(c, "Last Unit", rs, 1)
		})
		check(t, s, "race", "ten checkouts racing for three units: exactly three succeed", func(c *C) {
			ready(c)
			setStock(c, "Few Units", 3)
			rs := race(c, racers(10), func(int) []J { return []J{{"product": products["Few Units"], "qty": 1}} })
			judge(c, "Few Units", rs, 3)
		})
		check(t, s, "race", "carts naming two products in opposite orders never deadlock", func(c *C) {
			ready(c)
			setStock(c, "Pair A", 100)
			setStock(c, "Pair B", 100)
			a, bb := J{"product": products["Pair A"], "qty": 1}, J{"product": products["Pair B"], "qty": 1}
			rs := race(c, racers(10), func(i int) []J {
				if i%2 == 0 {
					return []J{a, bb}
				}
				return []J{bb, a}
			})
			for _, r := range rs {
				c.want(r.status == 201, "a racer: %s", r)
			}
			c.want(stockOf(c, "Pair A") == 90 && stockOf(c, "Pair B") == 90, "stock after: %v, %v; want 90, 90", stockOf(c, "Pair A"), stockOf(c, "Pair B"))
		})
	})
}

// racers are n customers, signed in as people of their own.
func racers(n int) []*person {
	out := make([]*person, n)
	for i := range out {
		out[i] = &person{label: fmt.Sprintf("racer %d", i), email: fmt.Sprintf("racer%d@test.in", i),
			name: fmt.Sprintf("Racer %d", i), phone: fmt.Sprintf("+9181000000%02d", i)}
	}
	return out
}
