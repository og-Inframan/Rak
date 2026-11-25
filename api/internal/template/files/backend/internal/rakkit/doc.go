// Package rakkit is the app's side of RAK Kit: Google sign-in, sign-in by a
// one-time code sent by SMS to an Indian mobile number, and image uploads.
// RAK runs the kit once for every app it builds; this package talks to it and
// keeps the app's own users and sessions in the app's own database.
//
// Use it for every sign-in and every upload. Never build sign-in, passwords,
// SMS codes or file uploads of your own, and never call RAK Kit from the
// frontend except through the components in frontend/src/rak.
//
// # Mounting
//
// main.go mounts it once, on the mux every route is on, before the app's own
// routes:
//
//	mux := http.NewServeMux()
//	rakkit.Mount(mux, pool, rakkit.ConfigFromEnv())
//
// Mount creates its tables (users and sessions) if they are not there. They
// are rakkit's: never create, drop or rename a table of either name, and add
// no column to them. An app's own table that belongs to a person refers to
// users(id), which is a uuid:
//
//	CREATE TABLE IF NOT EXISTS orders (
//	    id bigserial PRIMARY KEY,
//	    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
//	    ...
//	);
//
// Run such migrations after Mount, or call rakkit.Migrate(ctx, pool) before
// them.
//
// Its settings come from the api service's environment, which RAK writes into
// inframan.yaml: RAK_KIT_URL and RAK_KIT_KEY (leave both as RAK wrote them),
// and APP_PUBLIC_URL, optional, the app's own https origin. Without
// RAK_KIT_URL or RAK_KIT_KEY (on a laptop, say) the app still runs, and
// sign-in and uploads answer that they are not set up.
//
// # The routes it serves
//
// The frontend calls them through frontend/src/rak (GoogleButton,
// PhoneSignIn, ImageUpload, useUser); there is nothing to add to them.
//
//	GET  /api/auth/google/start?next=/path   sends the browser to Google
//	GET  /api/auth/google/callback           back from Google, then to next
//	POST /api/auth/otp/send    {"phone"}         sends a 6-digit code by SMS
//	POST /api/auth/otp/verify  {"phone", "code"} signs in on the right code
//	GET  /api/auth/me                        the signed-in user, or 401
//	POST /api/auth/logout                    ends the session (204)
//	POST /api/uploads/ticket                 a ticket to upload one image
//
// Every error is {"error": a sentence a person can read, "code": a word}:
// show the sentence. A Google sign-in that did not finish comes back to next
// with ?signin_error=cancelled, expired, failed or unavailable, which
// GoogleButton shows (with RAK Kit's own words for a failure, where it gave
// any).
//
// # The signed-in user in the app's own routes
//
// RequireUser answers 401 for a visitor who is not signed in; CurrentUser
// says who it is:
//
//	mux.Handle("POST /api/orders", rakkit.RequireUser(http.HandlerFunc(createOrder)))
//
//	func createOrder(w http.ResponseWriter, r *http.Request) {
//	    u, _ := rakkit.CurrentUser(r) // always there behind RequireUser
//	    ... INSERT INTO orders (user_id, ...) VALUES ($1, ...) with u.ID
//	}
//
// A route that serves everyone but does more for a signed-in person calls
// CurrentUser alone and checks its second result. A user has an ID (a uuid),
// and a name, email, phone (+91XXXXXXXXXX) and picture URL, each "" where the
// way they signed in gave none: a phone sign-in has no name or email, so ask
// for a name in the app's own form where the app needs one.
//
// A person who signs in with Google and by phone is one user where the two
// meet: signing in by phone while signed in with Google adds the phone to
// that user, and the other way round, and a Google sign-in whose verified
// email is already a user's is that user.
//
// Admin pages that use the admin PIN are not users: the PIN is the app's own.
//
// # Uploads
//
// ImageUpload asks POST /api/uploads/ticket, which answers only a signed-in
// user, then sends the image straight to RAK Kit, which keeps it and answers
// its public URL, width and height. Keep the URL in the app's own table (a
// text column). To narrow who may upload, set Config.CanUpload:
//
//	cfg := rakkit.ConfigFromEnv()
//	cfg.CanUpload = func(r *http.Request, u rakkit.User) bool { return isStaff(r.Context(), u.ID) }
//	rakkit.Mount(mux, pool, cfg)
//
// For uploads by the admin PIN, with no user, mount TicketHandler on a route
// of the app's own behind its PIN check, and point ImageUpload's ticketUrl at
// it (sending the PIN in its ticketHeaders):
//
//	mux.Handle("POST /api/admin/uploads/ticket", requireAdminPIN(rakkit.TicketHandler()))
//
// # Cross-site requests
//
// Its POST routes refuse a request a browser says came from another site
// (net/http's CrossOriginProtection): the frontend's own calls, which are
// relative paths under /api, always pass. The session cookie is HttpOnly,
// Secure and SameSite=Lax, so the frontend never sees it; fetch sends it on
// its own for same-origin calls.
package rakkit
