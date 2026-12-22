// `GET /v1/storage`, `POST /v1/storage/switch/prepare`, `POST /v1/storage/switch/run`
// (docs/storage-parts.md): which parts there are and what each holds, and the owner's two-step
// switch of what is written where. No title, no name and no path of a chat: a part is a number,
// the host folder the owner gave it and counts.

package contract

// AlertCodeStoragePartOffline is raised when a part that was online is not, and again when it is
// back.
const AlertCodeStoragePartOffline = "storage_part_offline"

// StorageKinds is what a part can be active for, as the registry and the API name it.
func StorageKinds() []string { return []string{"archive", "backups", "exports"} }

// StoragePartView is one part.
type StoragePartView struct {
	Number   uint32 `json:"number"`
	HostPath string `json:"host_path"`
	Attached bool   `json:"attached"`
	// Online means attached and its folder is there now (what this answer saw).
	Online bool `json:"online"`
	// ActiveFor are the kinds written to this part now: `archive`, `backups`, `exports`.
	ActiveFor []string   `json:"active_for"`
	OpenedAt  *Timestamp `json:"opened_at"`
	Chats     int64      `json:"chats"`
	Messages  int64      `json:"messages"`
	Bytes     int64      `json:"bytes"`
	FirstAt   *Timestamp `json:"first_at"`
	LastAt    *Timestamp `json:"last_at"`
	// LastSeenAt is when the numbers above were counted; the registry's fields are always
	// current.
	LastSeenAt *Timestamp `json:"last_seen_at"`
	// OfflineSince is since when a part that was online is not.
	OfflineSince *Timestamp `json:"offline_since"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (v StoragePartView) MarshalJSON() ([]byte, error) {
	type wire StoragePartView
	v.ActiveFor = list(v.ActiveFor)

	return Marshal(wire(v))
}

// StorageOverview answers `GET /v1/storage`.
type StorageOverview struct {
	Installation string            `json:"installation"`
	Parts        []StoragePartView `json:"parts"`
	// Busy is true while a switch, a backup, a check or a cleanup runs.
	Busy bool `json:"busy"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (o StorageOverview) MarshalJSON() ([]byte, error) {
	type wire StorageOverview
	o.Parts = list(o.Parts)

	return Marshal(wire(o))
}

// StorageSwitchPrepareRequest asks for a plan.
type StorageSwitchPrepareRequest struct {
	Number uint32 `json:"number"`
	// Only says which kinds move; empty means all three.
	Only []string `json:"only" contract:"default"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r StorageSwitchPrepareRequest) MarshalJSON() ([]byte, error) {
	type wire StorageSwitchPrepareRequest
	r.Only = list(r.Only)

	return Marshal(wire(r))
}

// StorageSwitchPlan is what `prepare` promises.
type StorageSwitchPlan struct {
	Token        string    `json:"token"`
	ExpiresAt    Timestamp `json:"expires_at"`
	Number       uint32    `json:"number"`
	Kinds        []string  `json:"kinds"`
	Consequences []string  `json:"consequences"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (p StorageSwitchPlan) MarshalJSON() ([]byte, error) {
	type wire StorageSwitchPlan
	p.Kinds, p.Consequences = list(p.Kinds), list(p.Consequences)

	return Marshal(wire(p))
}

// StorageSwitchRunRequest spends the token.
type StorageSwitchRunRequest struct {
	Token string `json:"token"`
}

// StorageSwitchResult is what a switch did.
type StorageSwitchResult struct {
	// Outcome is `ok`, `partial` (some kind did not move) or `failed`.
	Outcome string              `json:"outcome"`
	Number  uint32              `json:"number"`
	Steps   []StorageSwitchStep `json:"steps"`
	TookS   float64             `json:"took_s"`
	// CollectorMayFinish means the archive step got no answer in time: the collector may still
	// be copying and will write the registry itself when it ends. The steps after it were not
	// run.
	CollectorMayFinish bool `json:"collector_may_finish" contract:"default"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (r StorageSwitchResult) MarshalJSON() ([]byte, error) {
	type wire StorageSwitchResult
	r.Steps = list(r.Steps)

	return Marshal(wire(r))
}

// StorageSwitchStep is what happened to one kind.
type StorageSwitchStep struct {
	Kind string `json:"kind"`
	// Outcome is `ok`, `failed` or `not_run`; Reason is a fixed code when it was not ok.
	Outcome string  `json:"outcome"`
	Reason  *string `json:"reason"`
	// Chats, Files and Bytes are for the archive step only: chat folders opened in the new
	// part, files and bytes copied.
	Chats uint64 `json:"chats"`
	Files uint64 `json:"files"`
	Bytes uint64 `json:"bytes"`
}
