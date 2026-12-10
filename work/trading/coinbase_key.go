package trading

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/pem"
	"errors"
)

func pemDecodeBlock(b []byte) ([]byte, []byte) {
	block, rest := pem.Decode(b)
	if block == nil {
		return nil, rest
	}
	return block.Bytes, rest
}

func parseECKey(der []byte) (*ecdsa.PrivateKey, error) {
	if key, e := x509.ParseECPrivateKey(der); e == nil {
		return key, nil
	}
	k, e := x509.ParsePKCS8PrivateKey(der)
	if e != nil {
		return nil, errors.New("Invalid EC private key")
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("Coinbase requires a P-256 EC private key")
	}
	return key, nil
}
