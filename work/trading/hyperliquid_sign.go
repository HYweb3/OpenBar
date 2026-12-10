package trading

// Lightweight Hyperliquid L1 action signing. It intentionally avoids
// go-ethereum: only secp256k1, legacy Keccak and msgpack (field order matters)
// are needed, keeping the desktop binary small.

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"

	"github.com/decred/dcrd/dcrec/secp256k1/v4"
	secpecdsa "github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
	"github.com/vmihailenco/msgpack/v5"
	"golang.org/x/crypto/sha3"
)

type hlSignature struct {
	R string `json:"r"`
	S string `json:"s"`
	V int    `json:"v"`
}

type hlOrderTypeLimit struct {
	Tif string `msgpack:"tif" json:"tif"`
}

type hlOrderTypeTrigger struct {
	IsMarket  bool   `msgpack:"isMarket" json:"isMarket"`
	TriggerPx string `msgpack:"triggerPx" json:"triggerPx"`
	Tpsl      string `msgpack:"tpsl" json:"tpsl"`
}

type hlOrderType struct {
	Limit   *hlOrderTypeLimit   `msgpack:"limit,omitempty" json:"limit,omitempty"`
	Trigger *hlOrderTypeTrigger `msgpack:"trigger,omitempty" json:"trigger,omitempty"`
}

type hlOrderWire struct {
	Asset      int         `msgpack:"a" json:"a"`
	IsBuy      bool        `msgpack:"b" json:"b"`
	Price      string      `msgpack:"p" json:"p"`
	Size       string      `msgpack:"s" json:"s"`
	ReduceOnly bool        `msgpack:"r" json:"r"`
	OrderType  hlOrderType `msgpack:"t" json:"t"`
	Cloid      *string     `msgpack:"c,omitempty" json:"c,omitempty"`
}

type hlOrderAction struct {
	Type     string        `msgpack:"type" json:"type"`
	Orders   []hlOrderWire `msgpack:"orders" json:"orders"`
	Grouping string        `msgpack:"grouping" json:"grouping"`
}

type hlCancel struct {
	Asset   int   `msgpack:"a" json:"a"`
	OrderID int64 `msgpack:"o" json:"o"`
}

type hlCancelByCloid struct {
	Asset int    `msgpack:"asset" json:"asset"`
	Cloid string `msgpack:"cloid" json:"cloid"`
}

type hlCancelAction struct {
	Type    string            `msgpack:"type" json:"type"`
	Cancels []hlCancel        `msgpack:"cancels,omitempty" json:"cancels,omitempty"`
	ByCloid []hlCancelByCloid `msgpack:"byCloid,omitempty" json:"byCloid,omitempty"`
}

func keccak256(parts ...[]byte) []byte {
	h := sha3.NewLegacyKeccak256()
	for _, p := range parts {
		_, _ = h.Write(p)
	}
	return h.Sum(nil)
}

func abiWord(v []byte) []byte {
	w := make([]byte, 32)
	copy(w[32-len(v):], v)
	return w
}

func abiUint(v uint64) []byte {
	w := make([]byte, 32)
	binary.BigEndian.PutUint64(w[24:], v)
	return w
}

// hlActionHash mirrors the Python SDK: msgpack(action, insertion order) ||
// nonce(8, big endian) || vault flag 0x00, then keccak256.
func hlActionHash(action any, nonce int64) ([]byte, error) {
	var buf bytes.Buffer
	enc := msgpack.NewEncoder(&buf)
	enc.UseCompactInts(true)
	if e := enc.Encode(action); e != nil {
		return nil, e
	}
	if nonce < 0 {
		return nil, errors.New("Invalid Hyperliquid nonce")
	}
	var stamp [8]byte
	binary.BigEndian.PutUint64(stamp[:], uint64(nonce))
	data := append(buf.Bytes(), stamp[:]...)
	data = append(data, 0x00) // no vault address
	return keccak256(data), nil
}

func hlSignAction(priv *secp256k1.PrivateKey, action any, nonce int64, mainnet bool) (hlSignature, error) {
	hash, e := hlActionHash(action, nonce)
	if e != nil {
		return hlSignature{}, e
	}
	source := "b" // testnet
	if mainnet {
		source = "a"
	}
	// Phantom agent EIP-712 typed data:
	// domain: Exchange(string), "1", chainId 1337, zero verifying contract
	// struct: Agent(string source, bytes32 connectionId)
	domainType := keccak256([]byte("EIP712Domain(string name,string version,uint256 chainId,address verifyingContract)"))
	agentType := keccak256([]byte("Agent(string source,bytes32 connectionId)"))
	domainSep := keccak256(domainType, keccak256([]byte("Exchange")), keccak256([]byte("1")), abiUint(1337), make([]byte, 32))
	structHash := keccak256(agentType, keccak256([]byte(source)), abiWord(hash))
	digest := keccak256([]byte{0x19, 0x01}, domainSep, structHash)

	sig := secpecdsa.Sign(priv, digest)
	rScalar, sScalar := sig.R(), sig.S()
	rBytes, sBytes := rScalar.Bytes(), sScalar.Bytes()
	r := new(big.Int).SetBytes(rBytes[:])
	s := new(big.Int).SetBytes(sBytes[:])
	// Hyperliquid expects a canonical low-s signature.
	half := new(big.Int).Rsh(secp256k1.S256().N, 1)
	if s.Cmp(half) > 0 {
		s.Sub(secp256k1.S256().N, s)
		sBytes = [32]byte{}
		copy(sBytes[:], pad32(s.Bytes()))
	}
	recovery := byte(0)
	for candidate := byte(0); candidate < 4; candidate++ {
		compact := append([]byte{candidate + 27}, append(pad32(r.Bytes()), pad32(s.Bytes())...)...)
		pub, compressed, e := secpecdsa.RecoverCompact(compact, digest)
		if e == nil && compressed && pub != nil && bytes.Equal(pub.SerializeCompressed(), priv.PubKey().SerializeCompressed()) {
			recovery = candidate
			break
		}
	}
	return hlSignature{R: "0x" + hex.EncodeToString(pad32(r.Bytes())), S: "0x" + hex.EncodeToString(pad32(s.Bytes())), V: int(recovery) + 27}, nil
}

func pad32(b []byte) []byte {
	if len(b) >= 32 {
		return b[len(b)-32:]
	}
	out := make([]byte, 32)
	copy(out[32-len(b):], b)
	return out
}

func hlPrivateKey(secret string) (*secp256k1.PrivateKey, error) {
	key := strings.TrimPrefix(strings.TrimSpace(secret), "0x")
	b, e := hex.DecodeString(key)
	if e != nil || len(b) != 32 {
		return nil, errors.New("Invalid Hyperliquid private key")
	}
	return secp256k1.PrivKeyFromBytes(b), nil
}

func hlWireFloat(s string) (string, error) {
	if !number(s) {
		return "", errors.New("Invalid Hyperliquid amount")
	}
	// Keep at most 8 decimals, matching the SDK's float_to_wire.
	if i := strings.IndexByte(s, '.'); i >= 0 && len(s)-i-1 > 8 {
		s = s[:i+9]
	}
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "" || s == "-0" {
		s = "0"
	}
	return s, nil
}
