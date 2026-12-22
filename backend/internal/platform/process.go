package platform

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

// A process is a piece of work with a name, a duration and an outcome. It writes one line when
// it ends; that line is the unit the logs are made of (docs/logging.md).

// Retryable marks an error after which the job is tried again: the outcome is `retry`.
type Retryable interface{ Retryable() bool }

type process struct {
	name   string
	level  Level
	parent *process
	fields []Field

	mutex   sync.Mutex
	notes   []Field
	skipped bool
}

type processKey struct{}

func processOf(ctx context.Context) *process {
	current, _ := ctx.Value(processKey{}).(*process)

	return current
}

// chain is the names from the outermost process to this one, and the fields they were given.
func (p *process) chain() (names []string, fields []Field) {
	for current := p; current != nil; current = current.parent {
		names = append(names, current.name)
		fields = slices.Concat(current.fields, fields)
	}
	slices.Reverse(names)

	return names, fields
}

// Process runs work as a named process, such as "indexer.chat_sync", and records how it ended.
// LevelInfo is for work an owner would ask about, LevelDebug for the steps inside it, LevelTrace
// for each item of a step. A process below the log level only lends its fields to the lines
// inside it.
func Process(
	ctx context.Context, level Level, name string, work func(context.Context) error, fields ...Field,
) error {
	current := &process{name: name, level: level, parent: processOf(ctx), fields: fields}
	ctx = context.WithValue(ctx, processKey{}, current)
	started := time.Now()
	if defaultLogger.starts.Load() && defaultLogger.enabled(level) {
		names, inherited := current.chain()
		defaultLogger.write(ctx, level, "process", "started", names, inherited, nil)
	}

	var err error
	finished := false
	defer func() {
		if !defaultLogger.enabled(level) {
			return
		}
		current.mutex.Lock()
		defer current.mutex.Unlock()
		outcome := "unfinished"
		if finished {
			outcome = outcomeOf(err, current.skipped)
		}
		own := []Field{F("outcome", outcome), F("elapsed_ms", time.Since(started).Milliseconds())}
		if err != nil {
			own = append(own, F("error", err))
		}
		names, inherited := current.chain()
		defaultLogger.write(ctx, level, "process", "finished", names, inherited,
			slices.Concat(current.notes, own))
	}()
	err = work(ctx)
	finished = true

	return err
}

func outcomeOf(err error, skipped bool) string {
	var retryable Retryable
	switch {
	case errors.As(err, &retryable) && retryable.Retryable():
		return "retry"
	case err != nil:
		return "failed"
	case skipped:
		return "skipped"
	default:
		return "ok"
	}
}

// Note adds a field to the line the current process ends with: what it counted, what it chose.
func Note(ctx context.Context, name string, value any) {
	if current := processOf(ctx); current != nil {
		current.mutex.Lock()
		defer current.mutex.Unlock()
		current.notes = append(current.notes, F(name, value))
	}
}

// Skipped says the current process had nothing to do.
func Skipped(ctx context.Context) {
	if current := processOf(ctx); current != nil {
		current.mutex.Lock()
		defer current.mutex.Unlock()
		current.skipped = true
	}
}
