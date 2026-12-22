package main

import (
	"os"
	"syscall"
	"unsafe"
)

// From the headers of Linux for amd64 and arm64: syscall does not have all of them everywhere.
const (
	tcgets = 0x5401
	tcsets = 0x5402
	echo   = 0x8
)

// hideInput stops the terminal from showing what is typed. It returns false when that is not possible.
func hideInput() (restore func(), ok bool) {
	var old syscall.Termios
	if !ioctl(tcgets, &old) {
		return nil, false
	}
	hidden := old
	hidden.Lflag &^= echo
	if !ioctl(tcsets, &hidden) {
		return nil, false
	}
	return func() { ioctl(tcsets, &old) }, true
}

func ioctl(request uintptr, state *syscall.Termios) bool {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, os.Stdin.Fd(), request, uintptr(unsafe.Pointer(state)))
	return errno == 0
}
