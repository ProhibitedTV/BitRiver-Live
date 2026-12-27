package domain

import (
	"bytes"
	"crypto/sha256"
	"math/big"
	"strings"
)

// ValidBitcoinAddress accepts single mainnet destinations only. Never pass
// creator-provided URIs, payment parameters or network choices to a wallet.
func ValidBitcoinAddress(address string) bool {
	if len(address) < 26 || len(address) > 62 {
		return false
	}
	if address[0] == '1' || address[0] == '3' {
		return validLegacyBitcoinAddress(address)
	}
	for i := range len(address) {
		if address[i] > 127 {
			return false
		}
	}
	lower := strings.ToLower(address)
	if !strings.HasPrefix(lower, "bc1") || (address != lower && address != strings.ToUpper(address)) {
		return false
	}
	return validWitnessAddress(lower[3:])
}

// Base58Check encodes a version byte, 20-byte hash and four checksum bytes.
// Leading '1' characters represent leading zero bytes and must be preserved.
func validLegacyBitcoinAddress(address string) bool {
	if len(address) > 35 {
		return false
	}
	const alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	var n, digit big.Int
	radix := big.NewInt(58)
	for i := range len(address) {
		value := strings.IndexByte(alphabet, address[i])
		if value < 0 {
			return false
		}
		n.Mul(&n, radix)
		n.Add(&n, digit.SetInt64(int64(value)))
	}
	zeros := len(address) - len(strings.TrimLeft(address, "1"))
	if zeros+len(n.Bytes()) != 25 {
		return false
	}
	var raw [25]byte
	n.FillBytes(raw[:])
	if raw[0] != 0 && raw[0] != 5 {
		return false
	}
	first := sha256.Sum256(raw[:21])
	checksum := sha256.Sum256(first[:])
	return bytes.Equal(raw[21:], checksum[:4])
}

// BIP 173 and BIP 350. Limit support to v0 P2WPKH/P2WSH and v1 Taproot.
// data contains the version, the base32 program and six checksum symbols.
func validWitnessAddress(data string) bool {
	if len(data) != 39 && len(data) != 59 {
		return false
	}
	expected := uint32(1)
	switch data[0] {
	case 'q': // v0, Bech32
	case 'p': // v1, Bech32m
		if len(data) != 59 {
			return false
		}
		expected = 0x2bc830a3
	default:
		return false
	}
	const alphabet = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"
	generator := [...]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}
	check := uint32(1)
	feed := func(value uint32) {
		top := check >> 25
		check = (check&0x1ffffff)<<5 ^ value
		for i, g := range generator {
			if top&(1<<i) != 0 {
				check ^= g
			}
		}
	}
	// Expanded mainnet human-readable prefix "bc".
	for _, part := range [...]uint32{'b' >> 5, 'c' >> 5, 0, 'b' & 31, 'c' & 31} {
		feed(part)
	}
	for i := range len(data) {
		value := strings.IndexByte(alphabet, data[i])
		if value < 0 {
			return false
		}
		// A 32-byte program ends with four zero padding bits.
		if len(data) == 59 && i == len(data)-7 && value&15 != 0 {
			return false
		}
		feed(uint32(value))
	}
	return check == expected
}
