package main

import (
	"syscall"
	"time"
	"unsafe"
)

func monoNow() time.Time {
	var ts syscall.Timespec
	syscall.Syscall(syscall.SYS_CLOCK_GETTIME, 1, uintptr(unsafe.Pointer(&ts)), 0)
	return time.Unix(ts.Sec, ts.Nsec)
}

// bootNow: CLOCK_BOOTTIME (keeps counting during suspend). rkisp1 stamps frames with it.
func bootNow() time.Time {
	var ts syscall.Timespec
	syscall.Syscall(syscall.SYS_CLOCK_GETTIME, 7, uintptr(unsafe.Pointer(&ts)), 0)
	return time.Unix(ts.Sec, ts.Nsec)
}
