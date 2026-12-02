package api

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// A site is a built frontend served as RAK apps serve theirs (the
// template's internal/web): every file read once, as the server starts; a
// built file under assets/ kept a year and a missing one a 404; the page
// itself asked again each time (no-cache), so a release reaches everyone;
// any other path that is no file is the page's own, which its router reads
// (index.html, 200). The app's frontend is one, at /; the auto-admin is
// another, at /admin.

// placeholderAdmin is what /admin shows until the engine embeds the
// auto-admin's build.
//
//go:embed placeholder
var placeholderAdmin embed.FS

// PlaceholderAdmin is the page served at /admin where Options.AdminFS is
// nil.
func PlaceholderAdmin() fs.FS {
	sub, err := fs.Sub(placeholderAdmin, "placeholder")
	if err != nil {
		panic(err) // embedded, so it is there
	}
	return sub
}

// file is a page's file, ready to serve: its bytes, gzipped where that is
// worth it, and its type and ETag.
type file struct {
	body, gz    []byte
	ctype, etag string
}

// minGzip is the smallest file sent gzipped, as nginx's gzip_min_length.
const minGzip = 1024

func newFile(name string, body []byte) *file {
	f := &file{body: body}
	if f.ctype = mime.TypeByExtension(path.Ext(name)); f.ctype == "" {
		f.ctype = http.DetectContentType(body)
	}
	sum := sha256.Sum256(body)
	f.etag = `"` + hex.EncodeToString(sum[:8]) + `"`
	if len(body) >= minGzip && compressible(f.ctype) {
		var b bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
		_, _ = zw.Write(body)
		_ = zw.Close()
		if b.Len() < len(body) {
			f.gz = b.Bytes()
		}
	}
	return f
}

// compressible is a type gzip makes smaller: text, scripts, JSON and SVG.
func compressible(ctype string) bool {
	t, _, _ := strings.Cut(ctype, ";")
	t = strings.TrimSpace(t)
	return strings.HasPrefix(t, "text/") || t == "application/javascript" || t == "application/json" ||
		t == "image/svg+xml" || t == "application/manifest+json"
}

// site is a built frontend in memory.
type site struct {
	files map[string]*file // by path, with no leading slash
	index *file
	// none is the sentence answered (503) where the site has no index.html.
	none string
	// apps are the project's apps that have icons of their own, by name
	// ("main" the main app's): appSites.
	apps map[string]*appSite
}

// newSite reads fsys (nil: no files). A hidden file (a name that begins
// with a dot, but for .well-known's) is not one of the site's.
func newSite(fsys fs.FS, none string) *site {
	s := &site{files: map[string]*file{}, none: none}
	if fsys == nil {
		return s
	}
	_ = fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if hidden(name) {
			if d.IsDir() && name != "." {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		body, err := fs.ReadFile(fsys, name)
		if err == nil {
			s.files[name] = newFile(name, body)
		}
		return nil
	})
	s.index = s.files["index.html"]
	s.apps = appSites(s.files, s.index)
	return s
}

// hidden is whether any of a path's names begins with a dot, but for
// .well-known, which a site's public files may have.
func hidden(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") && part != "." && part != ".well-known" {
			return true
		}
	}
	return false
}

// The caching of what a site serves: a built file is named for its content.
const (
	cacheBuilt = "public, max-age=31536000, immutable"
	cachePage  = "no-cache"
)

// serve answers rel, a path within the site ("", "orders/12",
// "assets/x.js"), escaped as the request had it.
func (s *site) serve(c fiber.Ctx, rel string) error {
	if m := c.Method(); m != fiber.MethodGet && m != fiber.MethodHead {
		c.Set("Allow", "GET, HEAD")
		return c.Status(fiber.StatusMethodNotAllowed).SendString("Method Not Allowed")
	}
	if un, err := url.PathUnescape(rel); err == nil {
		rel = un
	}
	name := strings.TrimPrefix(path.Clean("/"+rel), "/")
	app := s.appOf(c.Hostname())
	var f *file
	if name != "" && !hidden(name) {
		if app != nil {
			f = app.files[name]
		}
		if f == nil {
			f = s.files[name]
		}
		if f == nil {
			f = s.files[path.Join(name, "index.html")]
		}
	}
	cache := cachePage
	switch {
	case name == "assets" || strings.HasPrefix(name, "assets/"):
		// Built files are never the page when missing.
		if f == nil {
			c.Set(fiber.HeaderContentType, "text/plain; charset=utf-8")
			return c.Status(fiber.StatusNotFound).SendString("404 page not found")
		}
		cache = cacheBuilt
	case f == nil:
		// The page's own path: its router reads it.
		f = s.index
	}
	if f == nil {
		c.Set(fiber.HeaderContentType, "text/plain; charset=utf-8")
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.Status(fiber.StatusServiceUnavailable).SendString(s.none)
	}
	if f == s.index && app != nil && app.index != nil {
		f = app.index
	}
	return serveFile(c, f, cache)
}

// serveFile answers f: gzipped where the browser takes it, 304 where it has it.
func serveFile(c fiber.Ctx, f *file, cache string) error {
	c.Set(fiber.HeaderContentType, f.ctype)
	c.Set(fiber.HeaderCacheControl, cache)
	c.Set(fiber.HeaderETag, f.etag)
	if f.gz != nil {
		c.Vary(fiber.HeaderAcceptEncoding)
	}
	if match := c.Get(fiber.HeaderIfNoneMatch); match != "" && etagMatches(match, f.etag) {
		return c.SendStatus(fiber.StatusNotModified)
	}
	body := f.body
	if f.gz != nil && acceptsGzip(c.Get(fiber.HeaderAcceptEncoding)) {
		c.Set(fiber.HeaderContentEncoding, "gzip")
		body = f.gz
	}
	c.Set(fiber.HeaderContentLength, strconv.Itoa(len(body)))
	c.Status(fiber.StatusOK)
	if c.Method() == fiber.MethodHead {
		return nil
	}
	return c.Send(body)
}

// etagMatches is whether an If-None-Match names etag (or any, *).
func etagMatches(header, etag string) bool {
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if t == "*" || t == etag {
			return true
		}
	}
	return false
}

// acceptsGzip is whether an Accept-Encoding takes gzip.
func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		q := strings.ReplaceAll(strings.ToLower(params), " ", "")
		return q != "q=0" && q != "q=0.0" && q != "q=0.00" && q != "q=0.000"
	}
	return false
}

// policy is the pages' Content-Security-Policy, kit RAK Kit's address
// (RAK_KIT_URL) and rak the origin that may frame the pages (RAK's live
// view; none where it is ""), as RAK apps send it: fonts from Google Fonts,
// photos from Unsplash, sign-in pictures from Google, and uploads and their
// pictures from RAK Kit.
func policy(kit, rak string) string { return policyWith(kit, rak, false) }

// Razorpay's Checkout, where the app takes payment online: its script, the
// frames it opens and the addresses it calls (Razorpay's own list of what
// a page's Content-Security-Policy allows it).
const (
	razorpayScripts = " https://checkout.razorpay.com"
	razorpayFrames  = " https://api.razorpay.com https://checkout.razorpay.com"
	razorpayConnect = " https://api.razorpay.com https://lumberjack.razorpay.com"
	razorpayImages  = " https://cdn.razorpay.com"
)

// policyWith is policy, allowing Razorpay's Checkout where pays.
func policyWith(kit, rak string, pays bool) string {
	kit = strings.TrimRight(strings.TrimSpace(kit), "/")
	extra := ""
	if kit != "" {
		extra = " " + kit
	}
	ancestors := strings.TrimRight(strings.TrimSpace(rak), "/")
	if ancestors == "" {
		ancestors = "'none'"
	}
	scripts, frames, connect, images := "", "", "", ""
	if pays {
		scripts, frames, connect, images = razorpayScripts, "; frame-src"+razorpayFrames, razorpayConnect, razorpayImages
	}
	return "default-src 'self'; script-src 'self'" + scripts + "; style-src 'self' https://fonts.googleapis.com; " +
		"font-src 'self' https://fonts.gstatic.com; " +
		"img-src 'self' data: blob: https://images.unsplash.com https://lh3.googleusercontent.com" + extra + images + "; " +
		"connect-src 'self'" + extra + connect + frames + "; frame-ancestors " + ancestors + "; base-uri 'self'; form-action 'self'; object-src 'none'"
}
