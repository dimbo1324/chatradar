// Package config reads the settings of a service from the environment.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // The containers have no zone database of their own.
)

const prefix = "CHATRADAR_"

// Env reads variables and remembers what was wrong, so that a service reports every problem at once.
type Env struct {
	errs []error
}

// String returns the variable CHATRADAR_<name>, the content of the file named by CHATRADAR_<name>_FILE, or def.
func (e *Env) String(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(prefix + name)); v != "" {
		return v
	}
	path := os.Getenv(prefix + name + "_FILE")
	if path == "" {
		return def
	}
	data, err := os.ReadFile(path)
	if err != nil {
		e.errs = append(e.errs, fmt.Errorf("%s%s_FILE: %w", prefix, name, err))
		return def
	}
	if v := strings.TrimSpace(string(data)); v != "" {
		return v
	}
	return def
}

// Required is String for a variable that has no sensible default.
func (e *Env) Required(name string) string {
	before := len(e.errs)
	v := e.String(name, "")
	if v == "" && len(e.errs) == before {
		e.errs = append(e.errs, fmt.Errorf("%s%s is not set", prefix, name))
	}
	return v
}

// Bool reads true or false.
func (e *Env) Bool(name string, def bool) bool {
	s := e.String(name, "")
	if s == "" {
		return def
	}
	v, err := strconv.ParseBool(s)
	if err != nil {
		e.errs = append(e.errs, fmt.Errorf("%s%s: true or false is needed", prefix, name))
		return def
	}
	return v
}

// Location returns the owner's time zone: storage is in UTC, schedules and periods are in this zone.
func (e *Env) Location() *time.Location {
	name := e.String("TIMEZONE", "America/Montevideo")
	loc, err := time.LoadLocation(name)
	if err != nil {
		e.errs = append(e.errs, fmt.Errorf("%sTIMEZONE: %w", prefix, err))
		return time.UTC
	}
	return loc
}

// Err returns everything that was wrong so far.
func (e *Env) Err() error {
	return errors.Join(e.errs...)
}
