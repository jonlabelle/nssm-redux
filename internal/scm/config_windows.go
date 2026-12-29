//go:build windows

package scm

import (
	"fmt"
	"unsafe"

	"github.com/jonlabelle/nssm-redux/internal/config"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

// SetDependencies updates the requested dependency list for a managed service.
func SetDependencies(name string, setting config.Setting, values []string, reset bool) error {
	unlock, err := lockDependencies(name)
	if err != nil {
		return err
	}
	defer unlock()

	manager, serviceHandle, scmConfig, err := openService(name)
	if err != nil {
		return err
	}
	defer func() { _ = manager.Disconnect() }()
	defer func() { _ = serviceHandle.Close() }()

	managed, err := isManaged(name)
	if err != nil {
		return err
	}
	if !managed {
		return ErrNotManaged
	}
	service := config.Service{Dependencies: scmConfig.Dependencies}
	if err := config.Apply(&service, setting, "", values, reset); err != nil {
		return err
	}

	dependencies, err := encodeDependencies(service.Dependencies)
	if err != nil {
		return err
	}
	err = windows.ChangeServiceConfig(serviceHandle.Handle, windows.SERVICE_NO_CHANGE, windows.SERVICE_NO_CHANGE,
		windows.SERVICE_NO_CHANGE, nil, nil, nil, &dependencies[0], nil, nil, nil)
	if err != nil {
		return fmt.Errorf("update %s: %w", setting, err)
	}
	return nil
}

func encodeDependencies(entries []string) ([]uint16, error) {
	if len(entries) == 0 {
		// An empty list clears dependencies. A nil pointer leaves them as stored.
		return []uint16{0, 0}, nil
	}
	var dependencies []uint16
	for _, entry := range entries {
		encoded, err := windows.UTF16FromString(entry)
		if err != nil {
			return nil, fmt.Errorf("encode dependency %q: %w", entry, err)
		}
		dependencies = append(dependencies, encoded...)
	}
	return append(dependencies, 0), nil
}

func queryServiceConfig(handle windows.Handle) (mgr.Config, error) {
	const initialSize = 1024
	basic, err := readConfigBuffer(initialSize, func(buf []byte, needed *uint32) error {
		return windows.QueryServiceConfig(handle, (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&buf[0])), uint32(len(buf)), needed)
	})
	if err != nil {
		return mgr.Config{}, err
	}
	info := (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&basic[0]))

	description, err := readConfigBuffer(initialSize, func(buf []byte, needed *uint32) error {
		return windows.QueryServiceConfig2(handle, windows.SERVICE_CONFIG_DESCRIPTION, &buf[0], uint32(len(buf)), needed)
	})
	if err != nil {
		return mgr.Config{}, err
	}
	desc := (*windows.SERVICE_DESCRIPTION)(unsafe.Pointer(&description[0]))

	var needed uint32
	var delayed windows.SERVICE_DELAYED_AUTO_START_INFO
	if err := windows.QueryServiceConfig2(handle, windows.SERVICE_CONFIG_DELAYED_AUTO_START_INFO,
		(*byte)(unsafe.Pointer(&delayed)), uint32(unsafe.Sizeof(delayed)), &needed); err != nil {
		return mgr.Config{}, err
	}
	var sidType uint32
	if err := windows.QueryServiceConfig2(handle, windows.SERVICE_CONFIG_SERVICE_SID_INFO,
		(*byte)(unsafe.Pointer(&sidType)), uint32(unsafe.Sizeof(sidType)), &needed); err != nil {
		return mgr.Config{}, err
	}

	return mgr.Config{
		ServiceType:      info.ServiceType,
		StartType:        info.StartType,
		ErrorControl:     info.ErrorControl,
		BinaryPathName:   windows.UTF16PtrToString(info.BinaryPathName),
		LoadOrderGroup:   windows.UTF16PtrToString(info.LoadOrderGroup),
		TagId:            info.TagId,
		Dependencies:     decodeDependencies(info.Dependencies),
		ServiceStartName: windows.UTF16PtrToString(info.ServiceStartName),
		DisplayName:      windows.UTF16PtrToString(info.DisplayName),
		Description:      windows.UTF16PtrToString(desc.Description),
		SidType:          sidType,
		DelayedAutoStart: delayed.IsDelayedAutoStartUp != 0,
	}, nil
}

func readConfigBuffer(size uint32, query func(buf []byte, needed *uint32) error) ([]byte, error) {
	for {
		buf := make([]byte, size)
		var needed uint32
		err := query(buf, &needed)
		if err == nil {
			return buf, nil
		}
		if err != windows.ERROR_INSUFFICIENT_BUFFER || needed <= size {
			return nil, err
		}
		size = needed
	}
}

func decodeDependencies(entry *uint16) []string {
	var dependencies []string
	for entry != nil && *entry != 0 {
		dependencies = append(dependencies, windows.UTF16PtrToString(entry))
		// Advance over the UTF-16 code units, which can differ from the Go string length.
		for *entry != 0 {
			entry = (*uint16)(unsafe.Add(unsafe.Pointer(entry), unsafe.Sizeof(*entry)))
		}
		entry = (*uint16)(unsafe.Add(unsafe.Pointer(entry), unsafe.Sizeof(*entry)))
	}
	return dependencies
}
