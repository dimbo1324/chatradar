package main

import (
	"os"
	"syscall"
	"unsafe"
)

// hideInput stops the terminal from showing what is typed. It returns false when that is not possible.
func hideInput() (restore func(), ok bool) {
	var old syscall.Termios
	if !ioctl(syscall.TCGETS, &old) {
		return nil, false
	}
	hidden := old
	hidden.Lflag &^= syscall.ECHO
	if !ioctl(syscall.TCSETS, &hidden) {
		return nil, false
	}
	return func() { ioctl(syscall.TCSETS, &old) }, true
}

func ioctl(request uintptr, state *syscall.Termios) bool {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, os.Stdin.Fd(), request, uintptr(unsafe.Pointer(state)))
	return errno == 0
}
