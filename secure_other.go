//go:build !windows

package main

import "errors"

func encryptSecret(in []byte) ([]byte, error) {
	return nil, errors.New("Güvenli anahtar kaydı yalnız Windows'ta kullanılabilir")
}
func decryptSecret(in []byte) ([]byte, error) {
	return nil, errors.New("Güvenli anahtar okuma yalnız Windows'ta kullanılabilir")
}
