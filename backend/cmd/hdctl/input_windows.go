package main

import (
	"os"
	"syscall"
)

const enableEchoInput = 0x0004

var setConsoleMode = syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")

// hideInput stops the console from showing what is typed. It returns false when that is not possible.
func hideInput() (restore func(), ok bool) {
	console := syscall.Handle(os.Stdin.Fd())
	var old uint32
	if syscall.GetConsoleMode(console, &old) != nil {
		return nil, false
	}
	set := func(mode uint32) bool {
		done, _, _ := setConsoleMode.Call(uintptr(console), uintptr(mode))
		return done != 0
	}
	if !set(old &^ enableEchoInput) {
		return nil, false
	}
	return func() { set(old) }, true
}
