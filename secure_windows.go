//go:build windows

package main

import (
	"errors"
	"syscall"
	"unsafe"
)

type dataBlob struct {
	Size uint32
	Data *byte
}

var crypt32 = syscall.NewLazyDLL("crypt32.dll")
var protectProc = crypt32.NewProc("CryptProtectData")
var unprotectProc = crypt32.NewProc("CryptUnprotectData")
var localFreeProc = syscall.NewLazyDLL("kernel32.dll").NewProc("LocalFree")

func dpapi(in []byte, encrypt bool) ([]byte, error) {
	if len(in) == 0 {
		return nil, errors.New("Boş anahtar")
	}
	input := dataBlob{Size: uint32(len(in)), Data: &in[0]}
	var output dataBlob
	p := unprotectProc
	if encrypt {
		p = protectProc
	}
	var ok uintptr
	var err error
	if encrypt {
		ok, _, err = p.Call(uintptr(unsafe.Pointer(&input)), 0, 0, 0, 0, 0x1, uintptr(unsafe.Pointer(&output)))
	} else {
		ok, _, err = p.Call(uintptr(unsafe.Pointer(&input)), 0, 0, 0, 0, 0x1, uintptr(unsafe.Pointer(&output)))
	}
	if ok == 0 {
		return nil, err
	}
	defer localFreeProc.Call(uintptr(unsafe.Pointer(output.Data)))
	if output.Size == 0 {
		return nil, errors.New("DPAPI boş sonuç")
	}
	return append([]byte(nil), unsafe.Slice(output.Data, int(output.Size))...), nil
}
func encryptSecret(in []byte) ([]byte, error) { return dpapi(in, true) }
func decryptSecret(in []byte) ([]byte, error) { return dpapi(in, false) }
