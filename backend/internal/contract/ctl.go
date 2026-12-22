package contract

import "fmt"

// The collector's command protocol over core NATS (spec F-COL-2): a request on
// `ctl.collector.<command>`, one JSON reply. The control API is the only caller. A phone number,
// a code and a password travel in a request body and nowhere else; none of them is ever logged
// or echoed in a reply.

// Collector commands.
const (
	CommandStatus         = "status"
	CommandPause          = "pause"
	CommandResume         = "resume"
	CommandRecheck        = "recheck"
	CommandRefetch        = "refetch"
	CommandBackfillDeeper = "backfill_deeper"
	CommandTrim           = "trim"
	CommandCheck          = "check"
	CommandReloadLibrary  = "reload_library"
	CommandLoginStart     = "login_start"
	CommandLoginCode      = "login_code"
	CommandLoginPassword  = "login_password"
	CommandLogout         = "logout"
	CommandListDialogs    = "list_dialogs"
	CommandWipeArchive    = "wipe_archive"
	CommandStorageSwitch  = "storage_switch"
)

// CollectorRequest is the body of a request; the subject names the command.
type CollectorRequest struct {
	ChatID *int64  `json:"chat_id"`
	Days   *uint32 `json:"days"`
	// Number is for `storage_switch` only: the part the archive moves to.
	Number  *uint32 `json:"number"`
	Percent *uint8  `json:"percent"`
	Repair  bool    `json:"repair" contract:"default"`
	// Phone is for `login_start` only. Never logged.
	Phone *string `json:"phone"`
	// Code is for `login_code` only, separators already removed. Never logged.
	Code *string `json:"code"`
	// Password reaches the collector from hdctl, never from the bot.
	Password *string `json:"password"`
	// Actor is who asked, for the collector's log line: `tg:<id>`, `cli`, `system`.
	Actor string `json:"actor"`
}

// CollectorReply is the answer; its `outcome` member names the variant.
type CollectorReply interface{ outcome() string }

// The reply variants.
type (
	ReplyDone struct{}
	ReplyChats struct {
		Count int `json:"count"`
	}
	ReplyTrimmed struct {
		PartsDeleted   int    `json:"parts_deleted"`
		RecordsTrimmed uint64 `json:"records_trimmed"`
		FreedBytes     uint64 `json:"freed_bytes"`
	}
	// ReplyWiped answers `wipe_archive`.
	ReplyWiped struct {
		Chats        int      `json:"chats"`
		Files        uint64   `json:"files"`
		Bytes        uint64   `json:"bytes"`
		OfflineParts []uint32 `json:"offline_parts"`
	}
	// ReplySwitched answers `storage_switch`.
	ReplySwitched struct {
		Number         uint32 `json:"number"`
		Chats          int    `json:"chats"`
		Files          uint64 `json:"files"`
		Bytes          uint64 `json:"bytes"`
		SkippedFolders int    `json:"skipped_folders"`
	}
	ReplyChecked struct {
		Issues []CheckIssue `json:"issues"`
	}
	// ReplyLogin carries a step word of the login states.
	ReplyLogin struct {
		Step    string  `json:"step"`
		Problem *string `json:"problem"`
		// WaitSeconds is how long Telegram asks to wait, with the problem `flood_wait`.
		WaitSeconds *uint32 `json:"wait_seconds"`
	}
	ReplyDialogs struct {
		Dialogs []Dialog `json:"dialogs"`
	}
	ReplyStatus struct {
		Status CollectorStatus `json:"status"`
	}
	ReplyError struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
)

func (ReplyDone) outcome() string     { return "done" }
func (ReplyChats) outcome() string    { return "chats" }
func (ReplyTrimmed) outcome() string  { return "trimmed" }
func (ReplyWiped) outcome() string    { return "wiped" }
func (ReplySwitched) outcome() string { return "switched" }
func (ReplyChecked) outcome() string  { return "checked" }
func (ReplyLogin) outcome() string    { return "login" }
func (ReplyDialogs) outcome() string  { return "dialogs" }
func (ReplyStatus) outcome() string   { return "status" }
func (ReplyError) outcome() string    { return "error" }

// EncodeCollectorReply writes a reply with its `outcome` member first.
func EncodeCollectorReply(reply CollectorReply) ([]byte, error) {
	switch typed := reply.(type) {
	case ReplyWiped:
		typed.OfflineParts = list(typed.OfflineParts)
		reply = typed
	case ReplyChecked:
		typed.Issues = list(typed.Issues)
		reply = typed
	case ReplyDialogs:
		typed.Dialogs = list(typed.Dialogs)
		reply = typed
	}

	return marshalTagged("outcome", reply.outcome(), reply)
}

// DecodeCollectorReply reads the variant the `outcome` member names.
func DecodeCollectorReply(data []byte) (CollectorReply, error) {
	var head struct {
		Outcome string `json:"outcome"`
	}
	if err := Unmarshal(data, &head); err != nil {
		return nil, err
	}
	switch head.Outcome {
	case "done":
		return decodeReply[ReplyDone](data)
	case "chats":
		return decodeReply[ReplyChats](data)
	case "trimmed":
		return decodeReply[ReplyTrimmed](data)
	case "wiped":
		return decodeReply[ReplyWiped](data)
	case "switched":
		return decodeReply[ReplySwitched](data)
	case "checked":
		return decodeReply[ReplyChecked](data)
	case "login":
		return decodeReply[ReplyLogin](data)
	case "dialogs":
		return decodeReply[ReplyDialogs](data)
	case "status":
		return decodeReply[ReplyStatus](data)
	case "error":
		return decodeReply[ReplyError](data)
	default:
		return nil, fmt.Errorf("unknown collector outcome %q", head.Outcome)
	}
}

func decodeReply[T CollectorReply](data []byte) (CollectorReply, error) {
	var value T
	if err := Unmarshal(data, &value); err != nil {
		return nil, err
	}

	return value, nil
}

// CheckIssue is one damage an archive check found.
type CheckIssue struct {
	ChatID *int64  `json:"chat_id"`
	Part   *string `json:"part"`
	Kind   string  `json:"kind"`
	Detail string  `json:"detail"`
	// Repaired says the check found the damage and put it right.
	Repaired bool `json:"repaired"`
}

// Dialog is a chat of the owner's account.
type Dialog struct {
	ChatID   int64   `json:"chat_id"`
	Title    string  `json:"title"`
	Username *string `json:"username"`
	// Kind is `channel`, `supergroup`, `group`, `user` or `bot`.
	Kind    string  `json:"kind"`
	Members *uint64 `json:"members"`
}

// CollectorStatus is `evt.collector.status` and the reply to `status`. It identifies no person
// and no invitation.
type CollectorStatus struct {
	At Timestamp `json:"at"`
	// RunState is `not_configured`, `need_login`, `starting`, `running`, `paused`, `stopping`,
	// `stopped` or `error`.
	RunState      string          `json:"run_state"`
	Chats         []CollectorChat `json:"chats"`
	Disk          *Disk           `json:"disk"`
	FloodWaits    []FloodWait     `json:"flood_waits"`
	Warnings      []string        `json:"warnings"`
	Library       []LibraryEntry  `json:"library"`
	LibrarySynced bool            `json:"library_synced"`
}

// MarshalJSON writes empty lists as `[]`, never `null`.
func (s CollectorStatus) MarshalJSON() ([]byte, error) {
	type wire CollectorStatus
	s.Chats, s.FloodWaits = list(s.Chats), list(s.FloodWaits)
	s.Warnings, s.Library = list(s.Warnings), list(s.Library)

	return Marshal(wire(s))
}

// CollectorChat is the state of one collected chat.
type CollectorChat struct {
	ChatID int64  `json:"chat_id"`
	Title  string `json:"title"`
	// Phase is `head_backfill`, `catch_up`, `live`, `paused`, `no_access` or `recover`.
	Phase             string     `json:"phase"`
	LastID            int64      `json:"last_id"`
	Records           uint64     `json:"records"`
	NewestDate        *Timestamp `json:"newest_date"`
	OldestDate        *Timestamp `json:"oldest_date"`
	Paused            bool       `json:"paused"`
	Error             *string    `json:"error"`
	LastContactAt     *Timestamp `json:"last_contact_at"`
	LastRecheckAt     *Timestamp `json:"last_recheck_at"`
	BackfillKind      string     `json:"backfill_kind"`
	BackfillProgress  *float64   `json:"backfill_progress"`
	PossibleLossSince *Timestamp `json:"possible_loss_since"`
}

// Disk is the free space of the archive's drive.
type Disk struct {
	FreeBytes uint64 `json:"free_bytes"`
	LowBytes  uint64 `json:"low_bytes"`
	HighBytes uint64 `json:"high_bytes"`
}

// FloodWait is a wait in force for a chat.
type FloodWait struct {
	ChatID  int64  `json:"chat_id"`
	Seconds uint32 `json:"seconds"`
}

// LibraryEntry is a chat of the library; Reference never is an invitation hash.
type LibraryEntry struct {
	Reference string `json:"reference"`
	Status    string `json:"status"`
	ChatID    *int64 `json:"chat_id"`
}
