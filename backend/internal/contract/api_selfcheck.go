// `POST /v1/selfcheck/purge` (Q73 item 7): `hdctl check` removes the invented chat it wrote from
// the index. The chat is a constant of the server (package render); the request body is Confirm
// and carries no id. Table names are fixed words, never data.

package contract

// SelfcheckPurged is what left one table.
type SelfcheckPurged struct {
	Table string `json:"table"`
	Rows  uint64 `json:"rows"`
}

// SelfcheckPurge answers the purge.
type SelfcheckPurge struct {
	// Removed holds only the tables that held something of the chat.
	Removed []SelfcheckPurged `json:"removed"`
	Total   uint64            `json:"total"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (p SelfcheckPurge) MarshalJSON() ([]byte, error) {
	type wire SelfcheckPurge
	p.Removed = list(p.Removed)

	return Marshal(wire(p))
}
