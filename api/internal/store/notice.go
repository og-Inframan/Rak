package store

// Notices are RAK's own word to the customer in the conversation, written by
// the orchestrator as their build moves on: a step live, the last step live,
// a change live, a build that failed for good, and what RAK builds next. A
// notice is a message of KindNotice, role assistant, its Text the sentence;
// the customer did not write it, and neither did the planner.

// NoticeEvent is what a notice tells.
type NoticeEvent string

const (
	// NoticeLive is a step of the app live, with steps still to build.
	NoticeLive NoticeEvent = "live"
	// NoticeAllLive is the whole app live: its last step, or an app built
	// in one.
	NoticeAllLive NoticeEvent = "all_live"
	// NoticeChangeLive is a change to the app live.
	NoticeChangeLive NoticeEvent = "change_live"
	// NoticeFailed is a build that failed for good: the app serves as it
	// did before it (nothing, where nothing was live).
	NoticeFailed NoticeEvent = "failed"
	// NoticeMoved is the app moved onto RAK's new engine: it works as
	// before, its data with it (BuildMoveToEngine).
	NoticeMoved NoticeEvent = "moved"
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
	// URL is the live app, where there is one.
	URL string `json:"url,omitempty"`
	// Next is the build queued as this one ended, where one was.
	Next *NoticeNext `json:"next,omitempty"`
	// Sentence is what the customer is told: the message's Text.
	Sentence string `json:"sentence"`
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
