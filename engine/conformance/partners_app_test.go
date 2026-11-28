package conformance

import (
	"fmt"
	"sync"
	"testing"
)

// partnersApp is a partner portal moved from a Go app (testdata).
const partnersApp = "../testdata/partners.app.yaml"

// The portal's people: applicants who signed in with Google (an email, no
// phone) or a phone code (a phone, no email).
var (
	mehta = &person{label: "Mehta (Google)", email: "mehta@gmail.com", name: "Mehta"}
	gupta = &person{label: "Gupta (Google)", email: "gupta@gmail.com", name: "Gupta"}
	ravi  = &person{label: "Ravi (phone)", phone: "+919822200001", name: "Ravi"}
	sunil = &person{label: "Sunil (Google)", email: "sunil@gmail.com", name: "Sunil"}
	nina  = &person{label: "Nina (Google)", email: "nina@gmail.com", name: "Nina"}
)

// TestPartnerPortal: what a Go app's partner portal does, over HTTP: a
// role matched by the RAK Kit user who applied and its row's status, its
// row's id in me.scope, an approval that makes a shop in the same step or
// links the one there is, a first-come claim refused in the app's words to
// whoever comes second, each partner's day, and who each person is to the
// portal.
func TestPartnerPortal(t *testing.T) {
	eachBackend(t, func(t *testing.T, b backend) {
		s := bootFile(t, b, partnersApp)
		var tanya, mehtaReq, guptaReq, raviReq, sunilReq, ninaReq string
		var o1, o2, o3 string
		state := func(c *C, p *person) string {
			c.T.Helper()
			r := c.get(p, "/api/reports/partner_me")
			c.want(r.ok(), "partner_me as %s: %s", p.label, r)
			return str(r.obj(), "state")
		}
		scope := func(c *C, p *person, k string) string {
			c.T.Helper()
			m, _ := c.get(p, "/api/me").obj()["scope"].(map[string]any)
			return str(m, k)
		}
		roles := func(c *C, p *person) string {
			c.T.Helper()
			return fmt.Sprint(c.get(p, "/api/me").obj()["roles"])
		}

		ok := check(t, s, "partners", "applicants apply, a second time refused", func(c *C) {
			r := c.post(owner, pColl("shops"), J{"name": "Tanya Agency"})
			c.want(r.created(), "Tanya: %s", r)
			tanya = str(r.obj(), "id")
			c.want(state(c, mehta) == "new", "Mehta is new")
			c.want(roles(c, mehta) == "[member anyone]", "Mehta's roles: %s", roles(c, mehta))
			apply := func(p *person, body J) string {
				c.T.Helper()
				r := c.post(p, pColl("partner_accounts"), body)
				c.want(r.created() && str(r.obj(), "status") == "pending" && str(r.obj(), "user") != "", "%s applies: %s", p.label, r)
				return str(r.obj(), "id")
			}
			mehtaReq = apply(mehta, J{"role": "shopkeeper", "name": "Mehta", "phone": "98111 22222 (shop)", "shop_name": "Mehta Store"})
			guptaReq = apply(gupta, J{"role": "shopkeeper", "name": "Gupta", "phone": "98", "shop": tanya})
			raviReq = apply(ravi, J{"role": "delivery", "name": "Ravi", "phone": "9822200001"})
			sunilReq = apply(sunil, J{"role": "delivery", "name": "Sunil", "phone": "98"})
			ninaReq = apply(nina, J{"role": "delivery", "name": "Nina", "phone": "98"})
			r = c.post(mehta, pColl("partner_accounts"), J{"role": "delivery", "name": "Mehta", "phone": "98"})
			c.shape(r, 409, "user")
			c.want(r.msg() == "You have already applied. We will call you soon.", "%s", r)
			r = c.post(&person{label: "a stranger", email: "x@gmail.com"}, pColl("partner_accounts"), J{"role": "shopkeeper", "name": "X", "phone": "1"})
			c.shape(r, 400, "")
			c.want(r.msg() == "Name your shop, or choose the shop you keep.", "%s", r)
		})
		ck := func(name string, fn func(c *C)) {
			check(t, s, "partners", name, func(c *C) {
				c.need(ok, "the applications")
				fn(c)
			})
		}

		ck("each applicant reads their own request alone, whatever its status", func(c *C) {
			mine := c.list(mehta, "partner_accounts")
			c.want(len(mine) == 1 && str(mine[0], "id") == mehtaReq, "Mehta's: %v", mine)
			r := c.get(mehta, pRow("partner_accounts", raviReq))
			c.shape(r, 404, "")
			c.want(len(c.list(owner, "partner_accounts")) == 5, "the owner reads every request")
			c.want(state(c, mehta) == "pending" && state(c, owner) == "owner", "pending, and the owner")
			r = c.post(owner, pFlow("partner_accounts", ninaReq, "status", "reject"), J{})
			c.shape(r, 400, "reason")
			c.want(r.msg() == "Write why the request is turned down.", "%s", r)
			r = c.post(owner, pFlow("partner_accounts", ninaReq, "status", "reject"), J{"reason": "No bike yet"})
			c.want(r.ok() && str(r.obj(), "status") == "rejected", "rejected: %s", r)
			r = c.get(nina, "/api/reports/partner_me")
			acct := objs(r.obj()["account"])
			c.want(str(r.obj(), "state") == "rejected" && len(acct) == 1 && str(acct[0], "reject_reason") == "No bike yet", "%s", r)
			c.want(roles(c, nina) == "[member anyone]", "a rejected applicant is no partner: %s", roles(c, nina))
		})

		ck("an approval makes a new shopkeeper's shop, or links the one they keep", func(c *C) {
			before := len(c.list(anyone, "shops"))
			r := c.post(owner, pFlow("partner_accounts", mehtaReq, "status", "approve"), J{})
			c.want(r.ok() && str(r.obj(), "status") == "approved", "Mehta approved: %s", r)
			shopID := str(r.obj(), "shop")
			shop := c.get(anyone, pRow("shops", shopID)).obj()
			c.want(str(shop, "name") == "Mehta Store" && str(shop, "slug") == "mehta-store" && shop["is_open"] == false &&
				str(shop, "opens_at") == "07:00" && str(shop, "closes_at") == "22:00", "the shop made: %v", shop)
			c.want(len(c.list(anyone, "shops")) == before+1, "one shop made")
			c.want(roles(c, mehta) == "[shopkeeper member anyone]", "Mehta keeps a shop: %s", roles(c, mehta))
			c.want(scope(c, mehta, "shop") == shopID && scope(c, mehta, "partner") == mehtaReq, "Mehta's scope")
			c.want(state(c, mehta) == "shopkeeper", "who Mehta is")
			r = c.patch(mehta, pRow("shops", shopID), J{"is_open": true})
			c.want(r.ok() && r.obj()["is_open"] == true, "Mehta opens their shop: %s", r)
			r = c.patch(mehta, pRow("shops", tanya), J{"is_open": false})
			c.want(r.refused(), "not Tanya's: %s", r)

			r = c.post(owner, pFlow("partner_accounts", mehtaReq, "status", "approve"), J{})
			c.shape(r, 409, "")
			c.want(r.msg() == "This request is already approved.", "%s", r)
			r = c.post(owner, pFlow("partner_accounts", guptaReq, "status", "approve"), J{})
			c.want(r.ok() && str(r.obj(), "shop") == tanya, "Gupta keeps Tanya: %s", r)
			c.want(len(c.list(anyone, "shops")) == before+1, "no shop made for Gupta")
			c.want(scope(c, gupta, "shop") == tanya, "Gupta's scope")
			for _, req := range []string{raviReq, sunilReq} {
				r = c.post(owner, pFlow("partner_accounts", req, "status", "approve"), J{})
				c.want(r.ok() && str(r.obj(), "shop") == "", "a delivery partner: %s", r)
			}
			c.want(len(c.list(anyone, "shops")) == before+1, "no shop for a delivery partner")
			c.want(roles(c, ravi) == "[delivery member anyone]" && scope(c, ravi, "partner") == raviReq, "Ravi delivers: %s", roles(c, ravi))
		})

		ck("a delivery partner goes online, takes an order first come, moves it and delivers it", func(c *C) {
			r := c.post(ravi, pAction("partner_accounts", raviReq, "set_online"), J{"online": true})
			c.want(r.ok() && r.obj()["online"] == true, "Ravi online: %s", r)
			r = c.post(sunil, pAction("partner_accounts", raviReq, "set_online"), J{"online": false})
			c.want(r.status == 404, "not Sunil's switch: %s", r)
			order := func(fulfilment, pay string, total float64) string {
				r := c.post(owner, pColl("orders"), J{"shop": tanya, "customer_name": "Ramesh", "fulfilment": fulfilment, "payment_method": pay, "grand_total": total})
				c.want(r.created(), "an order: %s", r)
				id := str(r.obj(), "id")
				r = c.post(owner, pFlow("orders", id, "status", "pack"), J{})
				c.want(r.ok(), "packed: %s", r)
				return id
			}
			o1, o2, o3 = order("delivery", "cod", 120), order("delivery", "upi", 80), order("pickup", "cod", 50)
			waiting := c.list(sunil, "orders", "filter", "open")
			c.want(len(waiting) == 2, "what waits: %v", waiting)
			got := c.get(ravi, pRow("orders", o1)).obj()
			can, _ := got["_can"].(map[string]any)
			c.want(fmt.Sprint(can["actions"]) == "[take]", "Ravi may take it: %v", can)

			r = c.post(ravi, pAction("orders", o1, "take"), J{})
			c.want(r.ok() && str(r.obj(), "delivery_partner") == raviReq && str(r.obj(), "taken_at") != "", "Ravi takes it: %s", r)
			r = c.post(sunil, pAction("orders", o1, "take"), J{})
			c.shape(r, 409, "")
			c.want(r.msg() == "Another partner has taken this order.", "%s", r)
			got = c.get(sunil, pRow("orders", o1)).obj()
			can, _ = got["_can"].(map[string]any)
			c.want(fmt.Sprint(can["actions"]) == "[]", "Sunil is not offered Ravi's order: %v", can)
			r = c.post(sunil, pAction("orders", o3, "take"), J{})
			c.want(r.status == 404, "a pickup is no partner's: %s", r)
			r = c.post(nina, pAction("orders", o2, "take"), J{})
			c.shape(r, 403, "")

			r = c.post(sunil, pFlow("orders", o1, "status", "out"), J{})
			c.shape(r, 409, "")
			c.want(r.msg() == "This order is not yours: take it first.", "%s", r)
			r = c.post(ravi, pFlow("orders", o1, "status", "out"), J{})
			c.want(r.ok() && str(r.obj(), "status") == "out_for_delivery", "out: %s", r)
			r = c.post(sunil, pFlow("orders", o1, "status", "delivered"), J{})
			c.want(r.status == 404, "Ravi's order out for delivery is not Sunil's to see: %s", r)
			r = c.post(ravi, pFlow("orders", o1, "status", "delivered"), J{})
			c.want(r.ok() && str(r.obj(), "delivered_at") != "", "delivered: %s", r)
		})

		ck("each partner's deliveries today, every partner's for the owner, and the owner's tab of one", func(c *C) {
			c.need(o1 != "", "the orders")
			mine := c.list(ravi, "orders", "filter", "mine")
			c.want(len(mine) == 1 && str(mine[0], "id") == o1, "Ravi's own: %v", mine)
			tab := c.list(owner, "orders", "delivery_partner", raviReq)
			c.want(len(tab) == 1 && str(tab[0], "id") == o1, "the owner's tab of Ravi: %v", tab)
			today := c.list(owner, "orders", "filter", "today")
			c.want(len(today) == 1, "taken today: %v", today)

			r := c.get(ravi, "/api/reports/deliveries")
			c.want(r.ok() && isNum(r.obj(), "taken_today", 1) && isNum(r.obj(), "delivered_today", 1) && isNum(r.obj(), "cod_cash_today", 120), "Ravi's day: %s", r)
			c.want(len(objs(r.obj()["today"])) == 1 && len(objs(r.obj()["partners"])) == 0, "Ravi's list, and no partners list: %s", r)
			r = c.get(sunil, "/api/reports/deliveries")
			c.want(r.ok() && isNum(r.obj(), "taken_today", 0) && isNum(r.obj(), "cod_cash_today", 0), "Sunil's day: %s", r)
			r = c.get(owner, "/api/reports/deliveries")
			ps := objs(r.obj()["partners"])
			c.want(r.ok() && len(ps) == 2 && str(ps[0], "name") == "Ravi" && isNum(ps[0], "delivered_today", 1) && isNum(ps[0], "cod_cash_today", 120) && ps[0]["online"] == true,
				"the owner's partners: %s", r)
			r = c.get(owner, "/api/reports/deliveries", "partner", sunilReq)
			c.want(r.ok() && isNum(r.obj(), "taken_today", 0), "the owner's tab of Sunil: %s", r)
			r = c.get(ravi, "/api/views/delivery_board")
			board := objs(r.obj()["orders"])
			c.want(r.ok() && len(board) == 2, "Ravi's board: what waits, and his today: %s", r)
			r = c.get(sunil, "/api/views/delivery_board")
			c.want(r.ok() && len(objs(r.obj()["orders"])) == 1, "Sunil's board: %s", r)
			r = c.get(mehta, "/api/views/delivery_board")
			c.want(r.status == 403, "a shopkeeper's: %s", r)
		})

		ck("the schema says whose rows they are and what a step makes", func(c *C) {
			doc := c.get(nina, "/api/_schema").obj()
			var own bool
			for _, cd := range objs(doc["collections"]) {
				if str(cd, "name") != "partner_accounts" {
					continue
				}
				own = cd["own"] == true
				for _, f := range objs(cd["fields"]) {
					if str(f, "name") == "user" {
						c.want(str(f, "type") == "user" && f["readonly"] == true, "the user field: %v", f)
					}
				}
			}
			c.want(own, "an applicant's requests are their own")
			c.want(doc["me"].(map[string]any)["staff"] == false, "an applicant is no staff")
			doc = c.get(owner, "/api/_schema").obj()
			found := false
			for _, cd := range objs(doc["collections"]) {
				for _, fl := range objs(cd["flows"]) {
					for _, tr := range objs(fl["transitions"]) {
						if str(tr, "name") == "approve" {
							found = fmt.Sprint(tr["creates"]) == "[shops]"
						}
					}
				}
			}
			c.want(found, "approve makes a shop")
		})

		if b.name == "pg" {
			ck("partners racing for one order: one has it, the rest are told", func(c *C) {
				id := ""
				r := c.post(owner, pColl("orders"), J{"shop": tanya, "customer_name": "Race", "fulfilment": "delivery", "payment_method": "cod", "grand_total": 10})
				c.want(r.created(), "%s", r)
				id = str(r.obj(), "id")
				c.want(c.post(owner, pFlow("orders", id, "status", "pack"), J{}).ok(), "packed")
				var racing []*person
				for i := 0; i < 8; i++ {
					p := &person{label: fmt.Sprintf("rider %d", i), email: fmt.Sprintf("rider%d@gmail.com", i), name: fmt.Sprintf("Rider %d", i)}
					r := c.post(p, pColl("partner_accounts"), J{"role": "delivery", "name": p.name, "phone": "9"})
					c.want(r.created(), "%s", r)
					c.want(c.post(owner, pFlow("partner_accounts", str(r.obj(), "id"), "status", "approve"), J{}).ok(), "approved")
					racing = append(racing, p)
				}
				out := make([]*resp, len(racing))
				start := make(chan struct{})
				var wg sync.WaitGroup
				for i, p := range racing {
					wg.Add(1)
					go func(i int, p *person) {
						defer wg.Done()
						<-start
						out[i], _ = s.send(p, "POST", pAction("orders", id, "take"), J{})
					}(i, p)
				}
				close(start)
				wg.Wait()
				won := 0
				for _, r := range out {
					switch {
					case r == nil:
						c.Errorf("a racer had no answer")
					case r.ok():
						won++
					case r.status == 409 && r.msg() == "Another partner has taken this order.":
					default:
						c.Errorf("a racer: %s", r)
					}
				}
				c.want(won == 1, "one has it: %d", won)
			})
		}
	})
}
