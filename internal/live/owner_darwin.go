//go:build darwin

package live

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// Darwin 64-bit struct kinfo_proc ABI constants (sys/sysctl.h, sys/proc.h).
const (
	ctlKern        = 1
	kernProc       = 14
	kernProcPID    = 1
	kernProcArgs2  = 49
	kinfoProcSize  = 648
	kinfoStartSec  = 0
	kinfoStartUsec = 8
	kinfoStat      = 36
	kinfoEPPID     = 560
	szomb          = 5
)

func kinfoProc(pid int) ([kinfoProcSize]byte, error) {
	var buf [kinfoProcSize]byte
	mib := [4]int32{ctlKern, kernProc, kernProcPID, int32(pid)}
	n := uintptr(len(buf))
	_, _, errno := syscall.Syscall6(
		syscall.SYS___SYSCTL,
		uintptr(unsafe.Pointer(&mib[0])), 4,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)),
		0, 0,
	)
	if errno != 0 || n < kinfoProcSize {
		return buf, fmt.Errorf("call owner is no longer running")
	}
	return buf, nil
}

func ownerPID() (int, error) {
	pgrp := syscall.Getpgrp()
	if pgrp == os.Getpid() {
		ppid := os.Getppid()
		if ppid <= 1 {
			return 0, fmt.Errorf("cannot identify the call's owner")
		}
		return ppid, nil
	}
	buf, err := kinfoProc(pgrp)
	if err != nil {
		return 0, fmt.Errorf("cannot identify the call's owner")
	}
	pid := int(int32(binary.LittleEndian.Uint32(buf[kinfoEPPID : kinfoEPPID+4])))
	if pid <= 1 {
		return 0, fmt.Errorf("cannot identify the call's owner")
	}
	return pid, nil
}

func ownerExecutable() string {
	pid, err := ownerPID()
	if err != nil {
		return ""
	}
	mib := [3]int32{ctlKern, kernProcArgs2, int32(pid)}
	var n uintptr
	_, _, errno := syscall.Syscall6(
		syscall.SYS___SYSCTL,
		uintptr(unsafe.Pointer(&mib[0])), 3,
		0, uintptr(unsafe.Pointer(&n)),
		0, 0,
	)
	if errno != 0 || n <= 4 {
		return ""
	}
	buf := make([]byte, n+256)
	n = uintptr(len(buf))
	_, _, errno = syscall.Syscall6(
		syscall.SYS___SYSCTL,
		uintptr(unsafe.Pointer(&mib[0])), 3,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)),
		0, 0,
	)
	if errno != 0 || n <= 4 {
		return ""
	}
	rest := buf[4:n]
	if i := bytes.IndexByte(rest, 0); i >= 0 {
		rest = rest[:i]
	}
	return string(rest)
}

func processStart(pid int) (string, error) {
	buf, err := kinfoProc(pid)
	if err != nil {
		return "", err
	}
	if buf[kinfoStat] == szomb {
		return "", fmt.Errorf("call owner is no longer running")
	}
	sec := int64(binary.LittleEndian.Uint64(buf[kinfoStartSec : kinfoStartSec+8]))
	usec := int32(binary.LittleEndian.Uint32(buf[kinfoStartUsec : kinfoStartUsec+4]))
	return fmt.Sprintf("%d.%06d", sec, usec), nil
}

func (o relayOwner) follow(stop <-chan struct{}) <-chan struct{} {
	gone := make(chan struct{})
	go func() {
		kq, err := syscall.Kqueue()
		if err != nil {
			close(gone)
			return
		}
		defer syscall.Close(kq)

		// Pipe wakes Kevent immediately when stop closes, avoiding any polling.
		stopR, stopW, err := os.Pipe()
		if err != nil {
			close(gone)
			return
		}
		defer stopR.Close()
		done := make(chan struct{})
		defer close(done)
		go func() {
			select {
			case <-stop:
				stopW.Close()
			case <-done:
				stopW.Close()
			}
		}()

		changes := []syscall.Kevent_t{
			{
				Ident:  uint64(o.PID),
				Filter: syscall.EVFILT_PROC,
				Flags:  syscall.EV_ADD | syscall.EV_ONESHOT,
				Fflags: syscall.NOTE_EXIT,
			},
			{
				Ident:  uint64(stopR.Fd()),
				Filter: syscall.EVFILT_READ,
				Flags:  syscall.EV_ADD | syscall.EV_ONESHOT,
			},
		}
		var ev [2]syscall.Kevent_t
		// Register filters first, then re-verify process start time to close PID-reuse races.
		zero := syscall.Timespec{}
		n, err := syscall.Kevent(kq, changes, ev[:], &zero)
		if err != nil {
			close(gone)
			return
		}
		for i := range n {
			if ev[i].Filter == syscall.EVFILT_PROC {
				if ev[i].Flags&syscall.EV_ERROR != 0 || ev[i].Fflags&syscall.NOTE_EXIT != 0 {
					close(gone)
					return
				}
			}
			if ev[i].Filter == syscall.EVFILT_READ {
				return
			}
		}
		if started, err := processStart(o.PID); err != nil || started != o.Started {
			close(gone)
			return
		}
		for {
			n, err := syscall.Kevent(kq, nil, ev[:], nil)
			if err != nil {
				if err == syscall.EINTR {
					continue
				}
				close(gone)
				return
			}
			for i := range n {
				if ev[i].Filter == syscall.EVFILT_READ {
					return
				}
				if ev[i].Filter == syscall.EVFILT_PROC {
					close(gone)
					return
				}
			}
		}
	}()
	return gone
}
