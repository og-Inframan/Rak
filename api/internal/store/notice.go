package store

// Notices are RAK's own word to the customer in the conversation, written by
// the orchestrator as their build moves on: a step live, the last step live,
// a change live, a build that failed for good, and what RAK builds next. A
// notice is a message of KindNotice, role assistant, its Text the sentence;
// the customer did not write it, and neither did the planner.

// NoticeEvent is what a notice tells. A notice of a change names its plan's
// step in its card (ChangeStep of ChangeSteps).
type NoticeEvent string

const (
	// NoticeLive is a step of the app live, with steps still to build.
	NoticeLive NoticeEvent = "live"
	// NoticeAllLive is the whole app live: its last step, or an app built
	// in one.
	NoticeAllLive NoticeEvent = "all_live"
	// NoticeChangeLive is a change to the app live: a change of one step,
	// or a plan's last step, the plan done.
	NoticeChangeLive NoticeEvent = "change_live"
	// NoticeChangeStepLive is a step of a change plan live, with steps of
	// it still to build.
	NoticeChangeStepLive NoticeEvent = "change_step_live"
	// NoticeFailed is a build that failed for good: the app serves as it
	// did before it (nothing, where nothing was live).
	NoticeFailed NoticeEvent = "failed"
	// NoticeMoved is the app moved onto RAK's new engine: it works as
	// before, its data with it (BuildMoveToEngine).
	NoticeMoved NoticeEvent = "moved"
	// NoticeRestored is the app taken back to an earlier version, as its
	// customer asked (versions.go), and NoticeRestoreFailed a going back
	// that did not go live: the app is as it was.
	NoticeRestored      NoticeEvent = "restored"
	NoticeRestoreFailed NoticeEvent = "restore_failed"
)

// NoticeCard is a notice's data.
type NoticeCard struct {
	Event NoticeEvent `json:"event"`
	// BuildID and BuildKind are the build the notice is of.
	BuildID   string    `json:"build_id"`
	BuildKind BuildKind `json:"build_kind"`
	// Step is the spec's step the build built, from 1, and Steps how many
	// the spec has; Title is the step's. 0, 0 and "" for a change.
	Step  int    `json:"step,omitempty"`
	Steps int    `json:"steps,omitempty"`
	Title string `json:"title,omitempty"`
	// ChangeID, ChangeStep, ChangeSteps and ChangeTitle are the change plan's
	// step the build built (or failed, or waits for credits to build): the
	// change, the step from 1, how many the plan has (1 for a change of one
	// step), and the plan's title; none for a build of no change.
	ChangeID    string `json:"change_id,omitempty"`
	ChangeStep  int    `json:"change_step,omitempty"`
	ChangeSteps int    `json:"change_steps,omitempty"`
	ChangeTitle string `json:"change_title,omitempty"`
	// URL is the live app, where there is one.
	URL string `json:"url,omitempty"`
	// Next is the build queued as this one ended, where one was.
	Next *NoticeNext `json:"next,omitempty"`
	// Sentence is what the customer is told: the message's Text.
	Sentence string `json:"sentence"`
	// Where is where to find what went live, in a line, as the builder said
	// it ("/admin → Partner accounts → Pending"); "" where it said none.
	Where string `json:"where,omitempty"`
	// Screens are the walkthrough's screens on the way to it, in order: the
	// steps the customer follows, each with its picture. Guide is them in
	// words, as Sentence ends with them ("" for none), and Walkthrough the
	// version of the project's walkthrough they are of.
	Screens     []NoticeScreen `json:"screens,omitempty"`
	Guide       string         `json:"guide,omitempty"`
	Walkthrough int            `json:"walkthrough,omitempty"`
}

// NoticeScreen is a screen of the app on the way to what went live: a step
// of the path to it, as the walkthrough has it.
type NoticeScreen struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// How is the way to it, from the screen before it (from its part of the
	// app's start, for the first), a short line a step; Say what it does.
	How []string `json:"how"`
	Say string   `json:"say"`
	// Section is its part of the app's title ("Admin").
	Section string `json:"section,omitempty"`
	// ImageID is its picture (WalkthroughImage), 0 for none.
	ImageID int64 `json:"image_id,omitempty"`
}

// NoticeNext is the build a notice says comes next: a step, or a change.
type NoticeNext struct {
	BuildID   string    `json:"build_id"`
	BuildKind BuildKind `json:"build_kind"`
	Step      int       `json:"step,omitempty"`
	Steps     int       `json:"steps,omitempty"`
	Title     string    `json:"title,omitempty"`
	// Change is the change's description, in a few words.
	Change string `json:"change,omitempty"`
	// ChangeStep, ChangeSteps and ChangeTitle are a change plan's step
	// queued: as NoticeCard's.
	ChangeStep  int    `json:"change_step,omitempty"`
	ChangeSteps int    `json:"change_steps,omitempty"`
	ChangeTitle string `json:"change_title,omitempty"`
}

// Notice is a notice to keep, and the key it is kept once by: a notice of
// the project whose key is kept already is not kept again.
type Notice struct {
	Key     string
	Message Message
}

// MaxNoticeKey is the longest a notice's key may be.
const MaxNoticeKey = 200

// NoticeFunc works out the notice a build ends with from what was queued as
// it ended: made is the build made (Build{} where none was) and change, for a
// change build, its change request. nil keeps no notice.
type NoticeFunc func(made Build, change *ChangeRequest) *Notice

// MaxMessagesAfter is the most MessagesAfter returns at once; a caller pages
// on with the last message's ID.
const MaxMessagesAfter = 1000
