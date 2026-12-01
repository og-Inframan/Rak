package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// An app's walkthrough: every screen of the app, how to reach it from where
// its part of the app starts, and what it does, with a picture of it. It is
// kept in the app's own repository, versioned with the code, as
// WalkthroughFile and a PNG a screen under WalkthroughDir, and the builder
// brings it up to date in the same pull request as each task: the screens
// the task added or changed shot again, new screens added, removed ones
// taken out, the rest left as they are. RAK reads it at each go-live's
// merged commit and keeps it (Walkthroughs), a version each time it changed,
// so the customer can always open their whole app's walkthrough, and a live
// note shows the way to what changed (published.where and .screens, kept on
// the build by PublishWhere), screen by screen.

// Where a walkthrough is in an app's repository.
const (
	WalkthroughFile = ".rak/walkthrough.json"
	WalkthroughDir  = ".rak/walkthrough"
)

// The limits of a walkthrough, as RAK reads one.
const (
	MaxWalkthroughSections = 12
	MaxWalkthroughScreens  = 80
	MaxWalkthroughTitle    = 80
	MaxWalkthroughSay      = 400
	MaxWalkthroughHow      = 8
	MaxWalkthroughHowLine  = 160
	MaxWalkthroughURLPath  = 300
	MaxWalkthroughRole     = 40
	MaxWalkthroughStart    = 300
	// MaxWalkthroughFile is the most WalkthroughFile may be, and
	// MaxWalkthroughShot the most a screen's PNG may be (what GitHub's
	// contents API reads of a file).
	MaxWalkthroughFile = 256 << 10
	MaxWalkthroughShot = 1 << 20
	// MaxScreenID is the longest a screen's (or a section's) id is.
	MaxScreenID = 48
)

// What a builder says of a task's change (rak_next_task's published.where
// and published.screens).
const (
	// MaxWhere is the longest where may be, in characters.
	MaxWhere = 300
	// MaxTaskScreens is the most screens a task names on the way to it.
	MaxTaskScreens = 6
)

// screenIDRe is a screen's (and a section's) id: lower-case letters, digits,
// hyphens and underscores, a letter or a digit first; its PNG is named for
// it. An underscore is taken because the engine's collections and reports
// are named with them (/admin/r/order_counts), and a builder names a screen
// after its path.
var screenIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// ScreenIDProblem is why id is not a screen's id, "" where it is.
func ScreenIDProblem(id string) string {
	if id == "" || len(id) > MaxScreenID || !screenIDRe.MatchString(id) {
		return fmt.Sprintf("%q is not a screen's id: lower-case letters, digits, hyphens and underscores, a letter or a digit first, %d at most", id, MaxScreenID)
	}
	return ""
}

// ShotPath is the PNG of screen id in the repository.
func ShotPath(id string) string { return WalkthroughDir + "/" + id + ".png" }

// WalkthroughManifest is WalkthroughFile: the app's parts (sections) and
// their screens, in order.
type WalkthroughManifest struct {
	Sections []WalkthroughSection `json:"sections"`
	Screens  []WalkthroughScreen  `json:"screens"`
}

// WalkthroughSection is a part of the app a person opens on its own: the
// customer app, a partner app, the admin.
type WalkthroughSection struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// App is the project's app it is of, where it is one besides the main
	// app ("partner"); "" for the main app, and the admin.
	App string `json:"app,omitempty"`
	// Start is where a screen's how starts: a path ("/", "/admin") or the
	// app's address.
	Start string `json:"start,omitempty"`
}

// UnmarshalJSON reads a section written as its title alone ("Customer app")
// as one whose id is made from it.
func (s *WalkthroughSection) UnmarshalJSON(raw []byte) error {
	var title string
	if json.Unmarshal(raw, &title) == nil {
		*s = WalkthroughSection{ID: idOf(title), Title: title}
		return nil
	}
	type plain WalkthroughSection
	var p plain
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	*s = WalkthroughSection(p)
	return nil
}

// idOf is an id made of words: "Customer app" is customer-app.
func idOf(words string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(words) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	id := strings.Trim(b.String(), "-")
	if len(id) > MaxScreenID {
		id = strings.Trim(id[:MaxScreenID], "-")
	}
	return id
}

// WalkthroughScreen is one screen of the app.
type WalkthroughScreen struct {
	ID string `json:"id"`
	// Section is the section's id (or its title) it is in.
	Section string `json:"section"`
	Title   string `json:"title"`
	// Say is what it does, in a sentence or two, and How the way to it from
	// its section's start, a short line a step.
	Say string   `json:"say"`
	How []string `json:"how"`
	// Shot is its PNG in the repository: ShotPath(ID).
	Shot string `json:"shot"`
	// URLPath is its address's path ("/admin/c/partners"), "" for a screen
	// with none (a tab, a dialog); Role who sees it (customer, owner…).
	URLPath string `json:"url_path,omitempty"`
	Role    string `json:"role,omitempty"`
	// ImageID is its picture as RAK keeps it (WalkthroughImage); 0 for none.
	// It is RAK's: never read from the file.
	ImageID int64 `json:"image_id,omitempty"`
}

// ParseWalkthrough reads WalkthroughFile, held to its limits: an error says
// what is wrong with it, in a sentence.
func ParseWalkthrough(raw []byte) (WalkthroughManifest, error) {
	if len(raw) > MaxWalkthroughFile {
		return WalkthroughManifest{}, fmt.Errorf("%s is %d bytes, past %d", WalkthroughFile, len(raw), MaxWalkthroughFile)
	}
	var m WalkthroughManifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&m); err != nil {
		return WalkthroughManifest{}, fmt.Errorf("%s is not the walkthrough's JSON: %v", WalkthroughFile, err)
	}
	if err := m.normalize(); err != nil {
		return WalkthroughManifest{}, fmt.Errorf("%s: %w", WalkthroughFile, err)
	}
	return m, nil
}

// normalize trims m and holds it to the limits, its sections' ids made from
// their titles where they have none and each screen's section given by id.
func (m *WalkthroughManifest) normalize() error {
	switch {
	case len(m.Sections) == 0:
		return errors.New("it has no sections")
	case len(m.Sections) > MaxWalkthroughSections:
		return fmt.Errorf("it has %d sections, past %d", len(m.Sections), MaxWalkthroughSections)
	case len(m.Screens) == 0:
		return errors.New("it has no screens")
	case len(m.Screens) > MaxWalkthroughScreens:
		return fmt.Errorf("it has %d screens, past %d", len(m.Screens), MaxWalkthroughScreens)
	}
	sections := map[string]string{} // id or title → id
	for i := range m.Sections {
		s := &m.Sections[i]
		s.Title, s.App, s.Start = oneLineOf(s.Title), strings.TrimSpace(s.App), strings.TrimSpace(s.Start)
		if s.ID = strings.TrimSpace(s.ID); s.ID == "" {
			s.ID = idOf(s.Title)
		}
		switch {
		case ScreenIDProblem(s.ID) != "":
			return fmt.Errorf("sections[%d]: %s", i, strings.Replace(ScreenIDProblem(s.ID), "screen's", "section's", 1))
		case s.Title == "" || utf8.RuneCountInString(s.Title) > MaxWalkthroughTitle:
			return fmt.Errorf("sections[%d].title is 1 to %d characters", i, MaxWalkthroughTitle)
		case len(s.Start) > MaxWalkthroughStart:
			return fmt.Errorf("sections[%d].start is %d characters at most", i, MaxWalkthroughStart)
		}
		if s.App != "" && AppNameProblem(s.App) != "" {
			// Not one of the project's apps' names: the section is read as
			// it is, of no app of its own.
			s.App = ""
		}
		if _, ok := sections[s.ID]; ok {
			return fmt.Errorf("sections[%d]: %q is another section's id too", i, s.ID)
		}
		sections[s.ID] = s.ID
	}
	for _, s := range m.Sections {
		if _, ok := sections[strings.ToLower(s.Title)]; !ok {
			sections[strings.ToLower(s.Title)] = s.ID
		}
	}
	seen := map[string]bool{}
	for i := range m.Screens {
		sc := &m.Screens[i]
		sc.ID, sc.Title, sc.Say = strings.TrimSpace(sc.ID), oneLineOf(sc.Title), oneLineOf(sc.Say)
		sc.URLPath, sc.Role, sc.Shot = strings.TrimSpace(sc.URLPath), oneLineOf(sc.Role), strings.TrimSpace(sc.Shot)
		sc.ImageID = 0
		if why := ScreenIDProblem(sc.ID); why != "" {
			return fmt.Errorf("screens[%d]: %s", i, why)
		}
		if seen[sc.ID] {
			return fmt.Errorf("screens[%d]: %q is another screen's id too", i, sc.ID)
		}
		seen[sc.ID] = true
		id, ok := sections[strings.TrimSpace(sc.Section)]
		if !ok {
			id, ok = sections[strings.ToLower(strings.TrimSpace(sc.Section))]
		}
		if !ok {
			return fmt.Errorf("screens[%d] (%s): its section %q is none of the sections", i, sc.ID, sc.Section)
		}
		sc.Section = id
		how := make([]string, 0, len(sc.How))
		for _, h := range sc.How {
			if h = oneLineOf(h); h != "" {
				how = append(how, h)
			}
		}
		sc.How = how
		switch {
		case sc.Title == "" || utf8.RuneCountInString(sc.Title) > MaxWalkthroughTitle:
			return fmt.Errorf("screens[%d] (%s).title is 1 to %d characters", i, sc.ID, MaxWalkthroughTitle)
		case sc.Say == "" || utf8.RuneCountInString(sc.Say) > MaxWalkthroughSay:
			return fmt.Errorf("screens[%d] (%s).say is 1 to %d characters: what it does", i, sc.ID, MaxWalkthroughSay)
		case len(sc.How) == 0 || len(sc.How) > MaxWalkthroughHow:
			return fmt.Errorf("screens[%d] (%s).how is 1 to %d steps: how to reach it from its section's start", i, sc.ID, MaxWalkthroughHow)
		case utf8.RuneCountInString(sc.URLPath) > MaxWalkthroughURLPath:
			return fmt.Errorf("screens[%d] (%s).url_path is %d characters at most", i, sc.ID, MaxWalkthroughURLPath)
		case utf8.RuneCountInString(sc.Role) > MaxWalkthroughRole:
			return fmt.Errorf("screens[%d] (%s).role is %d characters at most", i, sc.ID, MaxWalkthroughRole)
		case sc.Shot != ShotPath(sc.ID):
			return fmt.Errorf("screens[%d] (%s).shot is %q, its picture's path, not %q", i, sc.ID, ShotPath(sc.ID), sc.Shot)
		}
		for j, h := range sc.How {
			if utf8.RuneCountInString(h) > MaxWalkthroughHowLine {
				return fmt.Errorf("screens[%d] (%s).how[%d] is %d characters at most", i, sc.ID, j, MaxWalkthroughHowLine)
			}
		}
	}
	return nil
}

// Section is the section of id, and whether m has one.
func (m WalkthroughManifest) Section(id string) (WalkthroughSection, bool) {
	for _, s := range m.Sections {
		if s.ID == id {
			return s, true
		}
	}
	return WalkthroughSection{}, false
}

// Screen is the screen of id, and whether m has one.
func (m WalkthroughManifest) Screen(id string) (WalkthroughScreen, bool) {
	for _, s := range m.Screens {
		if s.ID == id {
			return s, true
		}
	}
	return WalkthroughScreen{}, false
}

// oneLineOf is s on one line, its spaces single.
func oneLineOf(s string) string { return strings.Join(strings.Fields(s), " ") }

// WhereOf is what a builder said of a task's change, held to its limits:
// where, on one line, and screens, each a screen's id, at most
// MaxTaskScreens; or why they are refused.
func WhereOf(where string, screens []string) (string, []string, error) {
	where = oneLineOf(where)
	if utf8.RuneCountInString(where) > MaxWhere {
		return "", nil, fmt.Errorf("where is a line of %d characters at most", MaxWhere)
	}
	if len(screens) > MaxTaskScreens {
		return "", nil, fmt.Errorf("screens are %d at most: the walkthrough's screens on the way to the change, in order", MaxTaskScreens)
	}
	out := make([]string, 0, len(screens))
	for _, id := range screens {
		id = strings.TrimSpace(id)
		if why := ScreenIDProblem(id); why != "" {
			return "", nil, errors.New(why)
		}
		out = append(out, id)
	}
	return where, out, nil
}

// Walkthrough is a version of a project's walkthrough as RAK read it.
type Walkthrough struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	// Version is 1 for the project's first, and one more each time it
	// changed.
	Version   int    `json:"version"`
	CommitSHA string `json:"commit_sha"`
	// BuildID is the build that put it there, "" for none (or one gone).
	BuildID   string              `json:"build_id,omitempty"`
	Manifest  WalkthroughManifest `json:"manifest"`
	CreatedAt time.Time           `json:"created_at"`
}

// WalkthroughImage is a screen's picture, as RAK keeps it.
type WalkthroughImage struct {
	ID        int64  `json:"id"`
	ProjectID string `json:"project_id"`
	// BlobSHA is git's id of the PNG in the repository it was read from.
	BlobSHA     string `json:"blob_sha"`
	ContentType string `json:"content_type"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	// Data, Thumb and ThumbType are read by WalkthroughImage alone.
	Data      []byte `json:"-"`
	Thumb     []byte `json:"-"`
	ThumbType string `json:"-"`
}

// WalkthroughSave is a walkthrough to keep: Shots are its screens' pictures,
// by screen id (a screen with none has no picture), each its blob and, where
// the project does not keep it yet, the picture.
type WalkthroughSave struct {
	ProjectID string
	BuildID   string
	CommitSHA string
	Manifest  WalkthroughManifest
	Shots     map[string]WalkthroughShot
}

// WalkthroughShot is a screen's picture to keep: its blob, and its picture
// as RAK writes it again (nil where the project keeps that blob already).
type WalkthroughShot struct {
	BlobSHA string
	Image   *WalkthroughImage
}

// MaxWalkthroughVersions is how many versions of a project's walkthrough
// are kept: older ones go, with the pictures none of the rest has.
const MaxWalkthroughVersions = 20

// Walkthroughs is the store's walkthroughs.
type Walkthroughs interface {
	// WalkthroughImageIDs is the pictures the project keeps of blobs, by
	// blob: one RAK has need not be read from GitHub again.
	WalkthroughImageIDs(ctx context.Context, projectID string, blobs []string) (map[string]int64, error)
	// SaveWalkthrough keeps the pictures not kept yet and, where the
	// manifest (each screen given its picture's ImageID) differs from the
	// project's newest version, a new version; changed false, and the newest
	// returned, where it does not. Versions past MaxWalkthroughVersions go.
	SaveWalkthrough(ctx context.Context, in WalkthroughSave) (w Walkthrough, changed bool, err error)
	// LatestWalkthrough is the project's newest version; ErrNotFound for
	// none.
	LatestWalkthrough(ctx context.Context, projectID string) (Walkthrough, error)
	// WalkthroughImage is one of the project's pictures, with its data;
	// ErrNotFound for none.
	WalkthroughImage(ctx context.Context, projectID string, id int64) (WalkthroughImage, error)
}

// SameWalkthrough says a and b are the same walkthrough: the same sections
// and the same screens, each with the same picture.
func SameWalkthrough(a, b WalkthroughManifest) bool {
	ra, err1 := json.Marshal(a)
	rb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(ra, rb)
}

// WithImages is m, each screen given its picture's id of shots (by screen)
// and ids (by blob); a screen with none has 0.
func (m WalkthroughManifest) WithImages(shots map[string]WalkthroughShot, ids map[string]int64) WalkthroughManifest {
	out := WalkthroughManifest{Sections: append([]WalkthroughSection(nil), m.Sections...),
		Screens: append([]WalkthroughScreen(nil), m.Screens...)}
	for i := range out.Screens {
		out.Screens[i].ImageID = 0
		if s, ok := shots[out.Screens[i].ID]; ok {
			out.Screens[i].ImageID = ids[s.BlobSHA]
		}
	}
	return out
}
