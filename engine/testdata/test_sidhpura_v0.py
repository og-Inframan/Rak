#!/usr/bin/env python3
"""Sidhpura's key flows against the engine running its app.yaml.

    ./run.sh ../../docs/plans/rak-engine/sidhpura.app.yaml 8091 &
    python3 test_sidhpura.py http://127.0.0.1:8091

Every expectation is what Apni Dukaan's Go backend does today (60c7c19):
the same totals, fees, refusals, stock, statuses and scopes.
"""
import sys

import requests

BASE = sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:8091"
PASSWORD = "Passw0rd!x9"
results = []


def check(name, ok, detail=""):
    results.append((name, bool(ok)))
    print(("PASS " if ok else "FAIL ") + name + ("" if ok else f"  -- {detail}"))


class Client:
    def __init__(self, token=None):
        self.token = token

    def call(self, method, path, body=None, params=None):
        h = {"Authorization": self.token} if self.token else {}
        r = requests.request(method, BASE + path, json=body, params=params, headers=h, timeout=30)
        try:
            data = r.json()
        except ValueError:
            data = r.text
        return r.status_code, data

    def get(self, path, **params):
        return self.call("GET", path, params=params)

    def post(self, path, body=None):
        return self.call("POST", path, body or {})

    def patch(self, path, body):
        return self.call("PATCH", path, body)

    def delete(self, path):
        return self.call("DELETE", path)

    # PocketBase's own CRUD
    def list(self, coll, flt="", sort=""):
        code, d = self.get(f"/api/collections/{coll}/records", filter=flt, sort=sort, perPage=200)
        return d.get("items", []) if code == 200 else []

    def create(self, coll, body):
        return self.post(f"/api/collections/{coll}/records", body)

    def update(self, coll, rid, body):
        return self.patch(f"/api/collections/{coll}/records/{rid}", body)

    # the engine's routes
    def flow(self, coll, rid, flow, t, body=None):
        return self.post(f"/api/engine/{coll}/{rid}/flows/{flow}/{t}", body)

    def action(self, coll, rid, a, body=None):
        return self.post(f"/api/engine/{coll}/{rid}/actions/{a}", body)

    def checkout(self, body):
        return self.post("/api/engine/orders/checkout", body)


def user(email, name, phone):
    anon = Client()
    anon.create("users", {"email": email, "password": PASSWORD, "passwordConfirm": PASSWORD, "name": name, "phone": phone})
    code, d = anon.post("/api/collections/users/auth-with-password", {"identity": email, "password": PASSWORD})
    assert code == 200, d
    return Client(d["token"])


def msg(d):
    return d.get("message", "") if isinstance(d, dict) else str(d)


def main():
    anon = Client()
    _, d = anon.post("/api/collections/_superusers/auth-with-password", {"identity": "admin@test.in", "password": PASSWORD})
    root = Client(d["token"])

    owner = user("owner@test.in", "Owner", "9000000001")
    keeper = user("keeper@test.in", "Tanya Keeper", "9876543210")
    keeper2 = user("keeper2@test.in", "Gupta Keeper", "9876500000")
    cust = user("cust@test.in", "Ramesh", "9811111111")
    cust2 = user("cust2@test.in", "Suresh", "9822222222")

    # ── roles ──
    check("owner is owner", "owner" in owner.get("/api/engine/me")[1]["roles"])
    check("a customer is a customer, with a profile made at first sign-in",
          cust.get("/api/engine/me")[1]["profile"])

    # ── catalog (GET /api/catalog) ──
    _, cat = anon.get("/api/engine/views/catalog")
    check("catalog: 8 categories, 1 shop, 12 products", (len(cat["categories"]), len(cat["shops"]), len(cat["products"])) == (8, 1, 12))
    rb = next(p for p in cat["products"] if p["name"] == "Red Bull")
    check("catalog: a product's shop is its slug, its category its slug, its pack computed",
          (rb["shop"], rb["category"], rb["pack"]) == ("tanya-agency", "beverages", "bottle"), rb)

    # ── shops ──
    tanya = owner.list("shops", "slug='tanya-agency'")[0]
    code, _ = owner.update("shops", tanya["id"], {"opens_at": "00:00", "closes_at": "23:59", "upi_id": "tanya@upi"})
    check("owner sets Tanya's hours and UPI ID", code == 200)
    code, gupta = owner.create("shops", {"name": "Gupta Kirana", "address": "Station Road", "area": "Sidhpura — Station Road",
                                         "opens_at": "00:00", "closes_at": "23:59"})
    check("owner adds a shop; its slug is made from its name", code == 200 and gupta.get("slug") == "gupta-kirana", gupta)
    code, d = owner.create("shops", {"name": "Gupta Kirana", "address": "x", "area": "y", "opens_at": "00:00", "closes_at": "23:59"})
    check("a second shop of the name gets slug -2", d.get("slug") == "gupta-kirana-2", d)
    code, d = owner.create("shops", {"name": "Bad", "address": "x", "area": "y", "pickup_available": False, "delivery_available": False})
    check("a shop with neither pickup nor delivery is refused with the Go code's sentence",
          code == 400 and msg(d) == "Keep at least one of pickup and delivery on.", d)
    code, d = keeper.create("shops", {"name": "Mine", "address": "x", "area": "y"})
    check("only the owner adds shops", code != 200, d)

    code, _ = owner.create("shopkeepers", {"shop": tanya["id"], "name": "Tanya Keeper", "phone": "98765 43210", "email": "keeper@test.in"})
    check("owner adds Tanya's shopkeeper", code == 200)
    owner.create("shopkeepers", {"shop": gupta["id"], "name": "Gupta Keeper", "phone": "9876500000", "email": "keeper2@test.in"})
    code, d = owner.create("shopkeepers", {"shop": gupta["id"], "name": "Dup", "phone": "+91 98765 43210"})
    check("a mobile number already a shopkeeper's is refused", code == 409 and msg(d) == "That mobile number is already a shopkeeper.", d)
    check("keeper's scope is Tanya", keeper.get("/api/engine/me")[1]["scope"].get("shop") == tanya["id"])

    code, d = keeper.update("shops", tanya["id"], {"name": "Hacked", "upi_id": "tanya@okaxis", "opens_at": "00:00", "closes_at": "23:59"})
    check("a shopkeeper changes their shop's UPI ID, and not its name",
          code == 200 and d.get("name") == "Tanya Agency" and d.get("upi_id") == "tanya@okaxis", d)
    code, d = keeper2.update("shops", tanya["id"], {"upi_id": "evil@upi"})
    check("a shopkeeper cannot change another shop", code != 200, d)

    # ── products ──
    code, atta = keeper.create("products", {"shop": tanya["id"], "name": "Aashirvaad Atta", "unit": "5 kg", "price": 250, "mrp": 270, "stock_count": 10})
    check("a shopkeeper adds a product; its category comes from its name", code == 200, atta)
    _, cat = anon.get("/api/engine/views/catalog")
    a = next(p for p in cat["products"] if p["name"] == "Aashirvaad Atta")
    check("…as groceries-staples, packed as a carton", (a["category"], a["pack"]) == ("groceries-staples", "carton"), a)
    code, d = keeper.create("products", {"shop": tanya["id"], "name": "Cheap", "unit": "1", "price": 50, "mrp": 40})
    check("an MRP under the price is refused", code == 400 and msg(d) == "The MRP cannot be less than the price.", d)
    code, d = keeper.create("products", {"shop": tanya["id"], "name": "Free", "unit": "1", "price": 0})
    check("a price of 0 is refused", code == 400 and msg(d) == "Enter a price above ₹0.", d)
    code, d = keeper.create("products", {"shop": gupta["id"], "name": "Sneaky", "unit": "1", "price": 5})
    check("a shopkeeper cannot add to another shop", code != 200, d)
    code, parle = keeper2.create("products", {"shop": gupta["id"], "name": "Parle-G", "unit": "250 g", "price": 10, "stock_count": 50})
    check("Gupta's shopkeeper adds Parle-G, a snack", code == 200)

    ids = {p["name"]: p["id"] for p in anon.list("products")}
    code, d = keeper.action("products", ids["Red Bull"], "adjust_stock", {"delta": -100})
    check("stock moved by a step never goes below 0", code == 200 and d.get("stock_count") == 0, d)
    keeper.action("products", ids["Red Bull"], "adjust_stock", {"delta": 8})
    code, d = keeper2.action("products", ids["Red Bull"], "adjust_stock", {"delta": 5})
    check("another shop's shopkeeper cannot move its stock", code != 200, d)

    # ── profile and addresses ──
    me = cust.get("/api/engine/me")[1]
    profile = cust.get(f"/api/collections/customers/records/{me['profile']}")[1]
    check("the profile was made from the sign-in", (profile["name"], profile["phone"]) == ("Ramesh", "+919811111111"), profile)
    code, d = cust.update("customers", profile["id"], {"language": "english"})
    check("a language other than Hinglish or Hindi is refused", code == 400 and msg(d) == "Choose Hinglish or Hindi.", d)
    check("another customer's profile is not readable", cust2.get(f"/api/collections/customers/records/{me['profile']}")[0] == 404)

    code, d = cust.create("addresses", {"label": "Home", "house_street": "H 12", "area": "Nearby village (type name)"})
    check("a village address with no village name is refused", code == 400 and msg(d) == "Please type the name of your village.", d)
    code, home = cust.create("addresses", {"label": "Home", "house_street": "H 12, Gali 3", "area": "Nearby village (type name)", "village": "Bhoganpur", "landmark": "Near temple"})
    check("the first address is the default", code == 200 and home.get("is_default") is True, home)
    code, work = cust.create("addresses", {"label": "Work", "house_street": "Shop 4", "area": "Sidhpura (town)"})
    check("the second is not", code == 200 and work.get("is_default") is False, work)
    code, d = cust.create("addresses", {"label": "Home", "house_street": "x", "area": "Delhi"})
    check("an area not in the owner's list is refused", code == 400 and msg(d) == "Choose an area from the list.", d)
    cust.update("addresses", work["id"], {"is_default": True})
    rows = {a["id"]: a["is_default"] for a in cust.list("addresses")}
    check("making one the default unsets the other", rows == {home["id"]: False, work["id"]: True}, rows)
    cust.delete(f"/api/collections/addresses/records/{work['id']}")
    rows = {a["id"]: a["is_default"] for a in cust.list("addresses")}
    check("deleting the default makes the oldest the default", rows == {home["id"]: True}, rows)
    for i in range(9):
        cust.create("addresses", {"label": "Other", "custom_label": f"#{i}", "house_street": f"H {i}", "area": "Sidhpura (town)"})
    code, d = cust.create("addresses", {"label": "Other", "house_street": "H 99", "area": "Sidhpura (town)"})
    check("an 11th address is refused", code == 409 and msg(d) == "You can save up to 10 addresses. Delete one first.", d)
    check("another customer sees none of them", cust2.list("addresses") == [])

    code, _ = cust.create("wishlist", {"product": ids["Sprite"]})
    check("wishlist: add a product", code == 200 and len(cust.list("wishlist")) == 1)

    # ── checkout ──
    base = {"shop": "tanya-agency", "customer_name": "Ramesh", "customer_phone": "9811111111"}
    code, o1 = cust.checkout(dict(base, fulfilment="delivery", address=home["id"], payment_method="cod",
                                  items=[{"product": ids["Thums Up"], "qty": 1}, {"product": ids["Thums Up"], "qty": 1}]))
    check("checkout: order AD-1001 placed", code == 201 and o1.get("order_code") == "AD-1001", o1)
    o1 = cust.list("orders", f"order_code='AD-1001'")[0]
    check("₹80 of items: delivery ₹20, total ₹100", (o1["items_total"], o1["delivery_fee"], o1["grand_total"]) == (80, 20, 100), o1)
    check("pending, COD due, a village's promise of 30–45 minutes",
          (o1["status"], o1["payment_status"], o1["promise_min"], o1["promise_max"]) == ("pending", "cod_due", 30, 45), o1)
    check("the address copied onto the order", o1["address_text"] == "H 12, Gali 3, Near temple, Bhoganpur, 207246", o1["address_text"])
    check("a 4-digit delivery code", len(o1["delivery_otp"]) == 4 and o1["delivery_otp"].isdigit())
    stock = lambda n: next(p["stock_count"] for p in anon.list("products") if p["name"] == n)
    check("stock taken: Thums Up 48 → 46", stock("Thums Up") == 46)
    items = cust.list("order_items", f"order='{o1['id']}'")
    check("the two lines of one product merged into one, its price kept", [(i["name"], i["quantity"], i["price"]) for i in items] == [("Thums Up", 2, 40)], items)
    check("history: pending", [e["status"] for e in cust.list("order_events", f"order='{o1['id']}'")] == ["pending"])

    code, d = cust.checkout(dict(base, fulfilment="pickup", payment_method="cod", items=[{"product": ids["Red Bull"], "qty": 200}, {"product": ids["Amul Kool Kesar"], "qty": 1}]))
    check("short stock is named, the quantity capped at 99",
          code == 409 and msg(d) in ("Sorry, only 8 of Red Bull left; Amul Kool Kesar is out of stock. Please update your cart.",
                                     "Sorry, Amul Kool Kesar is out of stock; only 8 of Red Bull left. Please update your cart."), d)
    code, d = cust.checkout(dict(base, fulfilment="pickup", payment_method="cod", items=[{"product": ids["Parle-G"], "qty": 1}]))
    check("another shop's product is refused", code == 409 and msg(d) == "An item in your cart is no longer available. Please check your cart.", d)
    code, d = cust.checkout(dict(base, shop="gupta-kirana", fulfilment="pickup", payment_method="upi", items=[{"product": ids["Parle-G"], "qty": 1}]))
    check("UPI where the shop has no UPI ID is refused", code == 409 and msg(d) == "This shop does not take UPI yet. Choose Cash on Delivery.", d)
    owner.update("shops", gupta["id"], {"is_open": False})
    code, d = cust.checkout(dict(base, shop="gupta-kirana", fulfilment="pickup", payment_method="cod", items=[{"product": ids["Parle-G"], "qty": 1}]))
    check("a closed shop is refused", code == 409 and msg(d) == "Gupta Kirana is closed right now. Orders open again at 00:00.", d)
    code, d = cust.checkout(dict(base, fulfilment="delivery", payment_method="cod", items=[{"product": ids["Sprite"], "qty": 1}]))
    check("delivery with no address is refused", code == 409 and msg(d) == "Choose a delivery address.", d)
    code, d = cust2.checkout(dict(base, fulfilment="delivery", address=home["id"], payment_method="cod", items=[{"product": ids["Sprite"], "qty": 1}]))
    check("someone else's address is refused", code == 400 and msg(d) == "Choose one of your saved addresses.", d)
    code, d = cust.checkout(dict(base, fulfilment="pickup", payment_method="cod", cancelled_by="system", promise_min=1, items=[{"product": ids["Sprite"], "qty": 1}]))
    o_extra = cust.list("orders", f"order_code='{d.get('order_code')}'")[0]
    check("checkout takes no field a flow or the engine sets", (o_extra["cancelled_by"], o_extra["promise_min"]) == ("", 10), o_extra)

    # ── the customer's cancel ──
    check("another customer cannot see the order", cust2.list("orders", "order_code='AD-1001'") == [])
    code, _ = cust2.flow("orders", "AD-1001", "status", "cancel")
    check("…nor cancel it", code == 404)
    code, d = cust.flow("orders", "ad-1001", "status", "cancel")
    check("the customer cancels a pending order",
          code == 200 and (d["status"], d["cancelled_by"], d["cancel_reason"]) == ("cancelled", "customer", "Cancelled by customer"), d)
    check("its stock is back: Thums Up 48", stock("Thums Up") == 48)
    check("history: pending, cancelled", [e["status"] for e in d["order_events"]] == ["pending", "cancelled"], d.get("order_events"))

    # ── UPI: claim, confirm, cancel after paying, refund ──
    code, o2 = cust.checkout(dict(base, fulfilment="pickup", payment_method="upi", items=[{"product": ids["Sprite"], "qty": 3}]))
    o2 = cust.list("orders", f"order_code='{o2['order_code']}'")[0]
    check("UPI pickup: no fee, ₹120, UPI pending, 10–15 minutes",
          (o2["delivery_fee"], o2["grand_total"], o2["payment_status"], o2["promise_min"]) == (0, 120, "upi_pending", 10), o2)
    code, d = cust.flow("orders", o2["order_code"], "payment_status", "claim", {"utr": "ab"})
    check("a UTR too short is refused", code == 400 and msg(d) == "The UTR is 6 to 30 letters and digits. Leave it empty if you do not have it.", d)
    code, d = cust.flow("orders", o2["order_code"], "payment_status", "claim", {"utr": "abc 123456"})
    check("'Maine pay kar diya' with a UTR", code == 200 and (d["payment_status"], d["upi_reference"]) == ("upi_claimed", "ABC123456"), d)
    code, _ = keeper2.flow("orders", o2["id"], "status", "confirm")
    check("another shop's shopkeeper cannot confirm it", code == 404)
    code, d = keeper.flow("orders", o2["id"], "status", "confirm")
    check("the shopkeeper confirms", code == 200 and d["status"] == "confirmed", d)
    code, d = cust.flow("orders", o2["order_code"], "status", "cancel")
    check("an unpaid UPI order, confirmed, may still be cancelled: a refund falls due",
          code == 200 and (d["status"], d["payment_status"]) == ("cancelled", "refund_due"), d)
    code, d = keeper.flow("orders", o2["id"], "payment_status", "refunded")
    check("the shopkeeper marks it refunded", code == 200 and d["payment_status"] == "refunded", d)
    code, d = keeper.flow("orders", o2["id"], "payment_status", "refunded")
    check("…once", code == 409 and msg(d) == "No refund is due on this order.", d)

    # ── the seller's steps ──
    code, o3 = cust.checkout(dict(base, fulfilment="delivery", address=home["id"], payment_method="cod", items=[{"product": ids["Bisleri Water"], "qty": 5}]))
    o3 = cust.list("orders", f"order_code='{o3['order_code']}'")[0]
    check("₹100 of items delivers free", (o3["delivery_fee"], o3["grand_total"]) == (0, 100), o3)
    for t in ["confirm", "pack"]:
        keeper.flow("orders", o3["id"], "status", t)
    code, d = keeper.flow("orders", o3["id"], "status", "ready")
    check("a delivery order is not Ready for Pickup", code == 409 and msg(d) == "This order cannot move to that status now.", d)
    code, d = cust.flow("orders", o3["order_code"], "status", "cancel")
    check("a packed order cannot be cancelled by the customer",
          code == 409 and msg(d) == "This order can no longer be cancelled. Please call the shop.", d)
    keeper.flow("orders", o3["id"], "status", "dispatch")
    code, d = keeper.flow("orders", o3["id"], "status", "deliver")
    check("dispatched and delivered", code == 200 and [e["status"] for e in d["order_events"]] == ["pending", "confirmed", "packed", "out_for_delivery", "delivered"], d)
    code, d = keeper.flow("orders", o3["id"], "status", "cancel", {"reason": "late"})
    check("a delivered order cannot be cancelled by the shop", code == 409, d)
    code, d = keeper.action("orders", o3["id"], "bill_sent")
    check("bill sent on WhatsApp is recorded", code == 200 and d.get("whatsapp_bill_sent_at"), d)

    # ── the shop's cancel, and the 30-minute UPI expiry ──
    code, o4 = cust.checkout(dict(base, fulfilment="delivery", address=home["id"], payment_method="upi", items=[{"product": ids["Maaza Mango"], "qty": 1}]))
    code, o5 = cust.checkout(dict(base, fulfilment="pickup", payment_method="cod", items=[{"product": ids["Frooti"], "qty": 2}]))
    code, o6 = cust.checkout(dict(base, fulfilment="pickup", payment_method="cod", items=[{"product": ids["Limca"], "qty": 1}]))
    check("Maaza 30 → 29 while the UPI order is unpaid", stock("Maaza Mango") == 29)
    code, d = root.post("/api/engine/_timers", {"advance_minutes": 29})
    check("after 29 minutes nothing expires", d.get("done") == 0, d)
    code, d = root.post("/api/engine/_timers", {"advance_minutes": 31})
    check("after 31 minutes the unpaid UPI order is cancelled, and only it", d.get("done") == 1, d)
    o4 = cust.list("orders", f"order_code='{o4['order_code']}'")[0]
    check("…by the system, saying why", (o4["status"], o4["cancelled_by"], o4["cancel_reason"]) == ("cancelled", "system", "UPI payment not received in 30 minutes"), o4)
    check("…and Maaza is back to 30", stock("Maaza Mango") == 30)
    code, d = keeper.flow("orders", o5["order_code"], "status", "cancel", {"reason": "  "})
    check("the shop must say why it cancels", code == 400 and msg(d) == "Write a reason for cancelling.", d)
    code, d = keeper.flow("orders", o5["order_code"], "status", "cancel", {"reason": "Frooti khatam"})
    check("the shop cancels with a reason", code == 200 and (d["cancelled_by"], d["cancel_reason"]) == ("shop", "Frooti khatam"), d)

    # ── the seller's lists, dashboard and export ──
    check("Tanya's shopkeeper sees Tanya's orders", len(keeper.list("orders")) == 7, len(keeper.list("orders")))
    check("Gupta's shopkeeper sees none of them", keeper2.list("orders") == [], keeper2.list("orders"))
    check("a customer sees only their own orders", cust2.list("orders") == [])
    _, dash = owner.get("/api/engine/reports/dashboard")
    want = {"today_orders": 3, "today_sales": 100, "cod_to_collect": 80, "upi_received": 0, "new_orders": 2}
    got = {k: dash.get(k) for k in want}
    check("the owner's dashboard: today's orders, sales, cash to collect, UPI received, new orders", got == want, got)
    check("low stock: Amul (0)", [(x["name"], x["stock_count"]) for x in dash["low_stock"]] == [("Amul Kool Kesar", 0)], dash["low_stock"])
    shops = {s["name"]: (s["today_orders"], s["today_sales"]) for s in dash["shops"]}
    check("each shop's totals, for the owner", shops.get("Tanya Agency") == (3, 100) and shops.get("Gupta Kirana") == (0, 0), shops)
    _, d2 = keeper2.get("/api/engine/reports/dashboard")
    check("Gupta's shopkeeper's dashboard counts only Gupta, and lists no shops",
          (d2["today_orders"], d2["low_stock"], d2["shops"]) == (0, [], []), d2)
    code, d = keeper.get("/api/engine/reports/dashboard")
    check("Tanya's shopkeeper's dashboard", code == 200 and d["today_orders"] == 3 and d["shops"] == [], d)
    import datetime
    day = (datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(hours=5, minutes=30)).strftime("%Y-%m-%d")
    code, csv = owner.get("/api/engine/exports/orders", **{"from": day, "to": day})
    lines = csv.strip("﻿").strip().split("\r\n") if isinstance(csv, str) else []
    check("the CSV export: a header and 7 orders", code == 200 and len(lines) == 8, csv if code != 200 else len(lines))
    check("…its items written as the Go code writes them", any("5 x Bisleri Water (1 L)" in l for l in lines), lines[:3])
    code, d = owner.get("/api/engine/exports/orders", **{"from": day, "to": "2020-01-01"})
    check("a range backwards is refused", code == 400 and msg(d) == "Choose a from and a to date, the first not after the second.", d)
    code, _ = cust.get("/api/engine/reports/dashboard")
    check("a customer has no dashboard", code == 403)

    passed = sum(1 for _, ok in results if ok)
    print(f"\n{passed} of {len(results)} passed")
    sys.exit(0 if passed == len(results) else 1)


if __name__ == "__main__":
    main()
