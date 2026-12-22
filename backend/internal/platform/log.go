package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Logging (spec §7, docs/logging.md): JSON lines on standard output, one per finished process
// and one per notable event, in the same shape from every service (contracts/logging/). No
// message text, name, phone number, invitation hash or token goes into a line: log identifiers
// as fields; the guard is only the safety net.

// Level is how loud a line is.
type Level int

// The levels, quietest setting first.
const (
	LevelOff Level = iota
	LevelError
	LevelWarn
	LevelInfo
	LevelDebug
	LevelTrace
)

var levelNames = []string{"off", "error", "warn", "info", "debug", "trace"}

func (l Level) String() string { return levelNames[l] }

// UnmarshalText reads a level of server.toml.
func (l *Level) UnmarshalText(text []byte) error {
	index := slices.Index(levelNames, string(text))
	if index < 0 {
		return &ConfigError{"logging: unknown level " + string(text)}
	}
	*l = Level(index)

	return nil
}

// Field is one member of a log line.
type Field struct {
	Name  string
	Value any
}

// F makes a Field.
func F(name string, value any) Field { return Field{name, value} }

// Logger writes lines of one service.
type Logger struct {
	service string
	mutex   sync.Mutex
	out     io.Writer
	level   atomic.Int32
	starts  atomic.Bool
}

var defaultLogger = newLogger("unknown", os.Stdout)

func newLogger(service string, out io.Writer) *Logger {
	logger := &Logger{service: service, out: out}
	logger.level.Store(int32(LevelInfo))

	return logger
}

func (l *Logger) apply(config LoggingConfig) {
	l.level.Store(int32(config.LevelFor(l.service)))
	l.starts.Store(config.Starts)
}

func (l *Logger) enabled(level Level) bool { return level <= Level(l.level.Load()) }

// Error logs a failure.
func Error(ctx context.Context, target, message string, fields ...Field) {
	defaultLogger.event(ctx, LevelError, target, message, fields)
}

// Warn logs something that needs attention.
func Warn(ctx context.Context, target, message string, fields ...Field) {
	defaultLogger.event(ctx, LevelWarn, target, message, fields)
}

// Info logs a notable event.
func Info(ctx context.Context, target, message string, fields ...Field) {
	defaultLogger.event(ctx, LevelInfo, target, message, fields)
}

// Debug logs a step.
func Debug(ctx context.Context, target, message string, fields ...Field) {
	defaultLogger.event(ctx, LevelDebug, target, message, fields)
}

func (l *Logger) event(ctx context.Context, level Level, target, message string, fields []Field) {
	if !l.enabled(level) {
		return
	}
	var processes []string
	var inherited []Field
	if process := processOf(ctx); process != nil {
		processes, inherited = process.chain()
	}
	l.write(ctx, level, target, message, processes, inherited, fields)
}

func (l *Logger) write(
	ctx context.Context, level Level, target, message string,
	processes []string, inherited, own []Field,
) {
	line := &object{}
	line.put("ts", time.Now().UTC().Format("2006-01-02T15:04:05.000000Z"))
	line.put("level", level.String())
	line.put("service", l.service)
	line.put("target", target)
	line.put("msg", guardValue("msg", message))
	if trace := TraceFrom(ctx); trace != "" {
		line.put("trace", trace)
	}
	if count := len(processes); count > 0 {
		line.put("process", processes[count-1])
		if count > 1 {
			line.put("within", strings.Join(processes[:count-1], " > "))
		}
	}
	for _, field := range slices.Concat(inherited, own) {
		line.put(field.Name, guardValue(field.Name, field.Value))
	}
	encoded := line.encode()

	l.mutex.Lock()
	defer l.mutex.Unlock()
	// Nothing can be reported about a closed standard output.
	_, _ = l.out.Write(encoded)
}

// object is a JSON object that keeps the order its members were first put in.
type object struct {
	names  []string
	values map[string]any
}

func (o *object) put(name string, value any) {
	if o.values == nil {
		o.values = map[string]any{}
	}
	if _, seen := o.values[name]; !seen {
		o.names = append(o.names, name)
	}
	o.values[name] = value
}

func (o *object) encode() []byte {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	write := func(value any) {
		if err := encoder.Encode(value); err != nil {
			_ = encoder.Encode(redacted)
		}
		buffer.Truncate(buffer.Len() - 1) // the newline Encode adds
	}
	buffer.WriteByte('{')
	for index, name := range o.names {
		if index > 0 {
			buffer.WriteByte(',')
		}
		write(name)
		buffer.WriteByte(':')
		write(o.values[name])
	}
	buffer.WriteString("}\n")

	return buffer.Bytes()
}
