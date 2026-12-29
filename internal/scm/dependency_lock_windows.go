//go:build windows

package scm

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var getSystemWindowsDirectory = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemWindowsDirectoryW")

func lockDependencies(serviceName string) (func(), error) {
	// Use the protected, machine-wide Windows directory rather than a path
	// derived from the caller's environment or Terminal Services session.
	buf := make([]uint16, windows.MAX_PATH)
	for {
		length, _, err := getSystemWindowsDirectory.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if length == 0 {
			return nil, fmt.Errorf("locate the system Windows directory: %w", err)
		}
		if length < uintptr(len(buf)) {
			path := filepath.Join(windows.UTF16ToString(buf[:length]), "nssmr-dependencies.lock")
			return lockDependencyFile(path, serviceName)
		}
		buf = make([]uint16, length+1)
	}
}

func lockDependencyFile(path, serviceName string) (func(), error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;OW)")
	if err != nil {
		return nil, fmt.Errorf("configure service dependency lock: %w", err)
	}
	attributes := windows.SecurityAttributes{SecurityDescriptor: descriptor}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	file, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, &attributes, windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, fmt.Errorf("open service dependency lock: %w", err)
	}

	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(file, &info); err != nil {
		_ = windows.CloseHandle(file)
		return nil, fmt.Errorf("inspect service dependency lock: %w", err)
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		_ = windows.CloseHandle(file)
		return nil, fmt.Errorf("service dependency lock is not a regular file")
	}

	// A byte range past EOF lets one empty file provide per-service locks.
	key := sha256.Sum256([]byte(strings.ToUpper(serviceName)))
	position := windows.Overlapped{
		Offset:     binary.LittleEndian.Uint32(key[:4]),
		OffsetHigh: binary.LittleEndian.Uint32(key[4:8]) & 0x3fff_ffff,
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		err := windows.LockFileEx(file, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &position)
		if err == nil {
			return func() {
				_ = windows.UnlockFileEx(file, 0, 1, 0, &position)
				_ = windows.CloseHandle(file)
			}, nil
		}
		if err != windows.ERROR_LOCK_VIOLATION {
			_ = windows.CloseHandle(file)
			return nil, fmt.Errorf("acquire service dependency lock: %w", err)
		}
		if !time.Now().Before(deadline) {
			_ = windows.CloseHandle(file)
			return nil, fmt.Errorf("timed out waiting for service dependency lock for %q", serviceName)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
