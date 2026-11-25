package kit

import (
	"bytes"
	"encoding/json"
	"html/template"
	"net/http"
)

// Every error is {"error": a sentence a person can act on, "code": a word a
// program can}.
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": message, "code": code})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// readJSON reads a request's JSON body of at most 64 KiB into v; false once
// the refusal is written.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "The request's body is not the JSON this call takes.")
		return false
	}
	return true
}

// page is what the kit says to a person whose browser it cannot send on (a
// sign-in it cannot start, or that has run out): a title and a sentence in
// words, and a way back to the app where the kit knows it. Code is the
// error's word, for a program (the page's rak-kit-error meta).
type page struct {
	Code     string
	Title    string
	Words    string
	Back     string // an origin of the app's, or ""
	BackName string
}

var pageTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="rak-kit-error" content="{{.Code}}">
<title>{{.Title}}</title>
<style>
body{margin:0;font:16px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;background:#f7f7f5;color:#1c1c1a}
main{max-width:32rem;margin:15vh auto 0;padding:0 1.25rem}
h1{font-size:1.25rem;line-height:1.3;margin:0 0 .5rem}
p{margin:.5rem 0;color:#4a4a45}
a{color:inherit}
@media (prefers-color-scheme:dark){body{background:#161614;color:#ededea}p{color:#b9b9b2}}
</style>
</head>
<body>
<main>
<h1>{{.Title}}</h1>
<p>{{.Words}}</p>
{{- if .Back}}
<p><a href="{{.Back}}">Back to {{.BackName}}</a></p>
{{- end}}
</main>
</body>
</html>
`))

// writePage answers a person with a page of words, never a stack trace.
func writePage(w http.ResponseWriter, status int, p page) {
	if p.Back != "" && p.BackName == "" {
		p.BackName = p.Back
	}
	var b bytes.Buffer
	if err := pageTemplate.Execute(&b, p); err != nil {
		b.Reset()
		b.WriteString("<!doctype html><title>RAK Kit</title><p>Something went wrong. Go back and try again.</p>")
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_, _ = w.Write(b.Bytes())
}
