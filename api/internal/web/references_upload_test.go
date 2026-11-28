package web

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/reference"
	"github.com/og-inframan/rak/api/internal/store"
)

// appZip is a .zip of an app's code as GitHub's Download ZIP makes one: its
// files in one top folder.
func appZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, text := range map[string]string{
		"shop-main/README.md":   "# Shop\n\nPeople order cakes and collect them.\n",
		"shop-main/src/App.jsx": `<Route path="/cakes" element={<Cakes/>} />`,
	} {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(text))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// formPart is a part of an upload's form: a field, or a file where fileName
// is set.
type formPart struct {
	field, fileName string
	data            []byte
}

func uploadForm(t *testing.T, parts ...formPart) (io.Reader, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, p := range parts {
		var w io.Writer
		var err error
		if p.fileName != "" {
			w, err = mw.CreateFormFile(p.field, p.fileName)
		} else {
			w, err = mw.CreateFormField(p.field)
		}
		if err != nil {
			t.Fatal(err)
		}
		w.Write(p.data)
	}
	mw.Close()
	return &buf, mw.FormDataContentType()
}

// upload posts an upload's form as the customer's message.
func (c *customer) upload(projectID string, body io.Reader, contentType string) *http.Response {
	c.rig.t.Helper()
	req, _ := http.NewRequest("POST", c.rig.srv.URL+"/api/projects/"+projectID+"/messages", body)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set(auth.CSRFHeader, "1")
	resp, err := c.client.Do(req)
	if err != nil {
		c.rig.t.Fatal(err)
	}
	return resp
}

// An uploaded .zip is read in memory into the same digest a repository's is,
// kept with the customer's message, and the planner is sent what to do with
// it; GitHub is asked nothing.
func TestUploadingAnAppsCode(t *testing.T) {
	reader := &fakeReader{}
	r := referenceRig(t, reader, fakeProjectFiles{})
	c := r.customer("ravi@dairy.example")
	pr := c.project("Ravi's Dairy")

	body, ct := uploadForm(t, formPart{field: "file", fileName: "shop-main.zip", data: appZip(t)},
		formPart{field: "note", data: []byte(" How people order ahead. ")})
	resp := c.upload(pr.ID, body, ct)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("upload %d: %s", resp.StatusCode, raw)
	}
	events := readEvents(t, resp.Body)
	msg, ok := eventNamed(events, "message")
	if !ok {
		t.Fatalf("no message event: %v", events)
	}
	data := msg.data["message"].(map[string]any)["data"].(map[string]any)
	if data["source"] != store.ReferenceUpload || data["repo"] != "shop-main" || data["file_name"] != "shop-main.zip" ||
		data["url"] != "" || data["note"] != "How people order ahead." || data["reference_id"] == float64(0) {
		t.Fatalf("its card = %v", data)
	}
	if len(data["commit"].(string)) != 64 {
		t.Fatalf("its commit %v is no SHA-256", data["commit"])
	}
	if _, ok := eventNamed(events, "done"); !ok {
		t.Fatalf("the planner did not answer: %v", events)
	}
	if reader.times() != 0 {
		t.Fatalf("GitHub was asked %d times for an upload", reader.times())
	}
	sent := r.planner.sentMessages()
	if len(sent) != 1 || !strings.Contains(sent[0].text, "which I uploaded as shop-main.zip") ||
		!strings.Contains(sent[0].text, "rak_get_reference") || strings.Contains(sent[0].text, "github.com") ||
		!strings.Contains(sent[0].text, "What I like about it: How people order ahead.") {
		t.Fatalf("the planner was sent %q", sent)
	}
	ref, err := r.store.CurrentReference(context.Background(), pr.ID)
	if err != nil || ref.Source != store.ReferenceUpload || ref.URL != "" || ref.Branch != "" || ref.Repo != "shop-main" ||
		!strings.Contains(ref.Digest, "Uploaded by the customer as shop-main.zip") || !strings.Contains(ref.Digest, "/cakes") {
		t.Fatalf("kept %+v, %v", ref, err)
	}
	if len(r.server.uploads) != 0 {
		t.Fatalf("%d upload slots still held after the read", len(r.server.uploads))
	}
}

// An upload that cannot be read is refused before anything is kept or the
// planner is asked, saying what to do.
func TestAnUploadIsRefusedForWhatItIs(t *testing.T) {
	reader := &fakeReader{}
	r := referenceRig(t, reader, fakeProjectFiles{})
	c := r.customer("ravi@dairy.example")
	pr := c.project("Ravi's Dairy")
	empty := func() []byte {
		var buf bytes.Buffer
		zip.NewWriter(&buf).Close()
		return buf.Bytes()
	}()

	for name, tc := range map[string]struct {
		parts  []formPart
		status int
		code   string
		says   string
	}{
		"not a zip":   {[]formPart{{field: "file", fileName: "app.zip", data: []byte("a tarball, honest")}}, 400, "invalid_reference", "can't read that file as a .zip"},
		"no file":     {[]formPart{{field: "note", data: []byte("hi")}}, 400, "invalid_reference", "Choose the .zip"},
		"two files":   {[]formPart{{field: "file", fileName: "a.zip", data: appZip(t)}, {field: "file", fileName: "b.zip", data: appZip(t)}}, 400, "invalid_reference", "one .zip"},
		"other parts": {[]formPart{{field: "file", fileName: "a.zip", data: appZip(t)}, {field: "url", data: []byte("x")}}, 400, "invalid_reference", "An upload is"},
		"empty zip":   {[]formPart{{field: "file", fileName: "a.zip", data: empty}}, 409, "reference_empty", "no files RAK can read"},
		"note too long": {[]formPart{{field: "file", fileName: "a.zip", data: appZip(t)},
			{field: "note", data: []byte(strings.Repeat("a", MaxReferenceNote+1))}}, 400, "invalid_reference", "characters at most"},
		"too large": {[]formPart{{field: "file", fileName: "a.zip", data: make([]byte, reference.MaxUploadBytes+1)}},
			413, "reference_too_large", "20 MB at most"},
	} {
		t.Run(name, func(t *testing.T) {
			body, ct := uploadForm(t, tc.parts...)
			resp := c.upload(pr.ID, body, ct)
			defer resp.Body.Close()
			var got apiError
			raw, _ := io.ReadAll(resp.Body)
			if err := json.Unmarshal(raw, &got); err != nil || resp.StatusCode != tc.status || got.Code != tc.code ||
				!strings.Contains(got.Error, tc.says) {
				t.Fatalf("%d %s, want %d %s saying %q", resp.StatusCode, raw, tc.status, tc.code, tc.says)
			}
		})
	}
	if msgs, _ := r.store.Messages(context.Background(), pr.ID, 0); len(msgs) != 0 {
		t.Fatalf("a refused upload kept %d messages", len(msgs))
	}
	if len(r.planner.sentMessages()) != 0 {
		t.Fatal("the planner was asked about a refused upload")
	}
	if len(r.server.uploads) != 0 {
		t.Fatalf("%d upload slots still held", len(r.server.uploads))
	}
}

// While every slot is reading another upload, an upload is turned away to
// come back in a few seconds, before its body is read.
func TestUploadsAreReadAFewAtATime(t *testing.T) {
	r := referenceRig(t, &fakeReader{}, fakeProjectFiles{})
	c := r.customer("ravi@dairy.example")
	pr := c.project("Ravi's Dairy")
	for range UploadsAtOnce {
		r.server.uploads <- struct{}{}
	}
	body, ct := uploadForm(t, formPart{field: "file", fileName: "a.zip", data: appZip(t)})
	resp := c.upload(pr.ID, body, ct)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("with every slot held: %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	for range UploadsAtOnce {
		<-r.server.uploads
	}
	body, ct = uploadForm(t, formPart{field: "file", fileName: "a.zip", data: appZip(t)})
	resp = c.upload(pr.ID, body, ct)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("once a slot is free: %d %s", resp.StatusCode, raw)
	}
	readEvents(t, resp.Body)
}
