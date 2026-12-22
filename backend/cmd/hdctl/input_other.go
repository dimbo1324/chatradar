//go:build !linux && !windows

package main

// hideInput cannot stop the terminal from showing what is typed here.
func hideInput() (restore func(), ok bool) { return nil, false }
