package keychain

import (
	"bytes"
	"errors"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// systemCredentials are Credential Manager's own calls. A generic credential belongs to the
// signed-in Windows account, which is the only one that can read it, and stays on this
// machine.
type systemCredentials struct{}

const (
	credTypeGeneric         = 1
	credPersistLocalMachine = 2 // kept for this account on this machine, never roamed to another
)

// credential is CREDENTIALW.
type credential struct {
	flags          uint32
	kind           uint32
	target         *uint16
	comment        *uint16
	lastWritten    windows.Filetime
	blobSize       uint32
	blob           *byte
	persist        uint32
	attributeCount uint32
	attributes     unsafe.Pointer
	targetAlias    *uint16
	user           *uint16
}

var (
	advapi32   = windows.NewLazySystemDLL("advapi32.dll")
	credRead   = advapi32.NewProc("CredReadW")
	credWrite  = advapi32.NewProc("CredWriteW")
	credDelete = advapi32.NewProc("CredDeleteW")
	credFree   = advapi32.NewProc("CredFree")
)

// turnWait is how long a turn is waited for, in milliseconds: one takes a few.
var turnWait uint32 = 10_000

// Turn holds a named mutex. It guards against a rare fault, so one that cannot be had, as when
// a program that has it hangs, is done without.
func (systemCredentials) Turn(name string) func() {
	called, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return func() {}
	}
	lock, _ := windows.CreateMutex(nil, false, called) // that it exists already is an error too
	if lock == 0 {
		return func() {}
	}
	runtime.LockOSThread() // the mutex is this thread's, and only it can let go
	ended, _ := windows.WaitForSingleObject(lock, turnWait)
	return func() {
		if ended == windows.WAIT_OBJECT_0 || ended == windows.WAIT_ABANDONED {
			_ = windows.ReleaseMutex(lock)
		}
		_ = windows.CloseHandle(lock)
		runtime.UnlockOSThread()
	}
}

// Settle waits until a read shows what Windows keeps. While another program changes a credential,
// reads come from memory, which can differ from what is on the disk. On the slowest machine it was
// measured on, that was over in 50 ms.
func (systemCredentials) Settle() { time.Sleep(250 * time.Millisecond) }

func (systemCredentials) Read(target string) ([]byte, bool, error) {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return nil, false, err
	}
	var found *credential
	ok, _, failure := credRead.Call(uintptr(unsafe.Pointer(name)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&found)))
	if ok == 0 {
		if errors.Is(failure, windows.ERROR_NOT_FOUND) {
			return nil, false, nil
		}
		return nil, false, failure
	}
	kept := unsafe.Slice(found.blob, found.blobSize)
	blob := bytes.Clone(kept)
	clear(kept) // what is freed is not cleared
	_, _, _ = credFree.Call(uintptr(unsafe.Pointer(found)))
	return blob, true, nil
}

func (systemCredentials) Write(target, user string, blob []byte) error {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	account, err := windows.UTF16PtrFromString(user)
	if err != nil {
		return err
	}
	entry := &credential{kind: credTypeGeneric, target: name, blobSize: uint32(len(blob)), blob: unsafe.SliceData(blob),
		persist: credPersistLocalMachine, user: account}
	if ok, _, failure := credWrite.Call(uintptr(unsafe.Pointer(entry)), 0); ok == 0 {
		return failure
	}
	return nil
}

func (systemCredentials) Delete(target string) (bool, error) {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return false, err
	}
	if ok, _, failure := credDelete.Call(uintptr(unsafe.Pointer(name)), credTypeGeneric, 0); ok == 0 {
		if errors.Is(failure, windows.ERROR_NOT_FOUND) {
			return false, nil
		}
		return false, failure
	}
	return true, nil
}
