// SPDX-License-Identifier: AGPL-3.0-only

package kind

// Stream is the sort of mail a sender keeps apart from their other mail. It is coarser
// than Kind on purpose: one newsletter is a list one week and promotional the next,
// because of a word in its subject, and sorting that follows the sender must not
// follow that.
type Stream string

const (
	// Bulk goes to many people: newsletters, lists and advertising.
	Bulk Stream = "bulk"
	// Code is a sign-in code or link (SignIn).
	Code Stream = "code"
	// Event is about something that happened for this person: a receipt, a
	// notice, an alert.
	Event Stream = "event"
	// Person was written by somebody.
	Person Stream = "person"
	// NoStream is mail whose kind is not known. It says nothing about the sender's
	// other mail.
	NoStream Stream = ""
)

// StreamOf returns the stream of a kind.
func StreamOf(k Kind) Stream {
	switch k {
	case List, Promotional:
		return Bulk
	case Transactional, Notification, Automated:
		return Event
	case Personal:
		return Person
	}
	return NoStream
}

// StreamFor returns the stream of a message.
func StreamFor(f Facts) Stream {
	if SignIn(f) {
		return Code
	}
	return StreamOf(Classify(f).Kind)
}
