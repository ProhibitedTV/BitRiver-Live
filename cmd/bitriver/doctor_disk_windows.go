//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

var (
	kernel32      = syscall.NewLazyDLL("kernel32.dll")
	freeDiskSpace = kernel32.NewProc("GetDiskFreeSpaceExW")
	memoryStatus  = kernel32.NewProc("GlobalMemoryStatusEx")
)

func detectFreeDiskBytes(path string) (uint64, error) {
	dir, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var available uint64
	ok, _, err := freeDiskSpace.Call(uintptr(unsafe.Pointer(dir)), uintptr(unsafe.Pointer(&available)), 0, 0)
	if ok == 0 {
		return 0, err
	}
	return available, nil
}

func detectTotalMemoryBytes() (uint64, error) {
	// MEMORYSTATUSEX includes six more DWORDLONG fields after ullTotalPhys.
	var status struct {
		length, load uint32
		totalPhys    uint64
		_            [6]uint64
	}
	status.length = uint32(unsafe.Sizeof(status))
	ok, _, err := memoryStatus.Call(uintptr(unsafe.Pointer(&status)))
	if ok == 0 {
		return 0, err
	}
	return status.totalPhys, nil
}
