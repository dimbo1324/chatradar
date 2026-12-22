// Package privacy decides which model may see which chat (spec F-LLM-4): a task that touches a
// local_only chat gets a local model, whatever the caller asked for. The check lives here once:
// the LLM client accepts only a CheckedAlias, and only this package can make one. Behind LiteLLM
// a cloud and a local model share one address, so the alias is the guarantee.
package privacy

import (
	"context"
	"errors"
	"fmt"

	"homedeck-server/backend/internal/platform"
)

// ModelAlias is a model alias LiteLLM serves (spec F-LLM-2).
type ModelAlias string

// The aliases.
const (
	// LocalSmall is Ollama on the GPU: classification, extraction, descriptions, labels.
	LocalSmall ModelAlias = "local-small"
	// Smart is the free cloud chain ending in local-small: answers and digests.
	Smart ModelAlias = "smart"
	// SmartLocal is what Smart becomes for a task that touches a local_only chat.
	SmartLocal ModelAlias = "smart-local"
	// Small is the free cloud chain of small models: LocalSmall on a machine without one.
	Small ModelAlias = "small"
)

// ParseModelAlias reads an alias name.
func ParseModelAlias(name string) (ModelAlias, bool) {
	switch alias := ModelAlias(name); alias {
	case LocalSmall, Smart, SmartLocal, Small:
		return alias, true
	default:
		return "", false
	}
}

// IsLocal says the alias stays on this machine.
func (a ModelAlias) IsLocal() bool { return a == LocalSmall || a == SmartLocal }

func (a ModelAlias) local() ModelAlias {
	if a == Smart || a == SmartLocal {
		return SmartLocal
	}

	return LocalSmall
}

func (a ModelAlias) cloud() ModelAlias {
	if a == Smart || a == SmartLocal {
		return Smart
	}

	return Small
}

// Errors of the check.
var (
	ErrLocalModelUnavailable = errors.New("a local_only chat is in scope and no local model runs")
	ErrAmbiguousScope        = errors.New("an empty chat scope is ambiguous; use AllChats")
	ErrLookup                = errors.New("local_only lookup failed")
)

// Scope is the chats a task reads.
type Scope struct {
	all   bool
	chats []int64
}

// Chats is exactly these chats.
func Chats(ids ...int64) Scope { return Scope{chats: ids} }

// AllChats is every chat of the archive.
func AllChats() Scope { return Scope{all: true} }

// LocalOnlyLookup answers "is any of these chats local only?" from the database.
type LocalOnlyLookup interface {
	AnyLocalOnly(ctx context.Context, chatIDs []int64) (bool, error)
	AnyLocalOnlyAnywhere(ctx context.Context) (bool, error)
}

// CheckedAlias is an alias that passed Check. The zero value is not usable.
type CheckedAlias struct{ alias ModelAlias }

// Alias is the model to ask.
func (c CheckedAlias) Alias() ModelAlias { return c.alias }

// Valid says the value came from this package.
func (c CheckedAlias) Valid() bool { return c.alias != "" }

// DegradedFor is whom to ask when the spending guard refused a call: the local alias of the same
// size, or, without a local model, small for smart. It never widens who reads a chat: only a
// task already allowed to reach the cloud has a cloud alias. ok is false when nothing is left.
func (c CheckedAlias) DegradedFor(localModel bool) (degraded CheckedAlias, ok bool) {
	switch {
	case c.alias == "" || c.alias.IsLocal():
		return CheckedAlias{}, false
	case localModel:
		return CheckedAlias{c.alias.local()}, true
	case c.alias == Smart:
		return CheckedAlias{Small}, true
	default:
		return CheckedAlias{}, false
	}
}

// WithoutChatData is for a task that reads no chat at all: the requested alias stands, or its
// cloud twin without a local model.
func WithoutChatData(alias ModelAlias) CheckedAlias {
	if alias.IsLocal() && !platform.CurrentMachine().LocalModel {
		alias = alias.cloud()
	}

	return CheckedAlias{alias}
}

// Check is the alias a task may use. A lookup that fails refuses the call rather than guessing:
// a wrong guess sends a private chat to a cloud provider.
func Check(
	ctx context.Context, requested ModelAlias, scope Scope, lookup LocalOnlyLookup,
) (CheckedAlias, error) {
	return CheckFor(ctx, platform.CurrentMachine().LocalModel, requested, scope, lookup)
}

// CheckFor is Check for a machine that is told whether it serves a local model.
func CheckFor(
	ctx context.Context, localModel bool, requested ModelAlias, scope Scope, lookup LocalOnlyLookup,
) (CheckedAlias, error) {
	if requested.IsLocal() && localModel {
		return CheckedAlias{requested}, nil
	}
	var touches bool
	var err error
	switch {
	case scope.all:
		touches, err = lookup.AnyLocalOnlyAnywhere(ctx)
	case len(scope.chats) == 0:
		return CheckedAlias{}, ErrAmbiguousScope
	default:
		touches, err = lookup.AnyLocalOnly(ctx, scope.chats)
	}
	switch {
	case err != nil:
		return CheckedAlias{}, fmt.Errorf("%w: %w", ErrLookup, err)
	case touches && localModel:
		return CheckedAlias{requested.local()}, nil
	case touches:
		return CheckedAlias{}, ErrLocalModelUnavailable
	case localModel:
		return CheckedAlias{requested}, nil
	default:
		return CheckedAlias{requested.cloud()}, nil
	}
}
