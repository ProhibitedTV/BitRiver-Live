package domain

import (
	"strings"
	"testing"
)

// Public BIP 173/350 vectors and Base58Check examples. No funds are sent.
func TestBitcoinDonationAddresses(t *testing.T) {
	const native = "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4"
	const taproot = "bc1p0xlxvlhemja6c4dqv22uapctqupfhlxm9h8z3k2e72q4k9hcz7vqzk5jj0"
	for _, address := range []string{
		"1BoatSLRHtKNngkdXEeobR76b53LETtpyT", "1111111111111111111114oLvT2",
		"3J98t1WpEZ73CNmQviecrnyiWrnqRhWNLy", native, strings.ToUpper(native),
		"bc1qrp33g0q5c5txsp9arysrx4k6zdkfs4nce4xj0gdcccefvpysxf3qccfmv3", taproot,
	} {
		got, err := NormalizeDonationAddress(CryptoAddress{Currency: " btc ", Address: " " + address + " "})
		if err != nil || got.Currency != "BTC" || got.Address != address {
			t.Errorf("valid address %q rejected: %v", address, err)
		}
	}
	for _, address := range []string{
		"", "bc1xyz", "1BoatSLRHtKNngkdXEeobR76b53LETtpyS", "11111111111111111111114oLvT2",
		"mipcBbFg9gMiCh81Kj8tqqdgoZub1ZJRfn", "tb1" + native[3:], "BC" + native[2:],
		"bitcoin:" + native, native + "?amount=1", native + "#x", taproot[:61] + "x",
		"bc1p0xlxvlhemja6c4dqv22uapctqupfhlxm9h8z3k2e72q4k9hcz7vqh2y7hd",
		"bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kemeawh",
		"bc1pw508d6qejxtdg4y5r3zarvary0c5xw7kw508d6qejxtdg4y5r3zarvary0c5xw7kt5nd6y",
	} {
		if _, err := NormalizeDonationAddress(CryptoAddress{Currency: "BTC", Address: address}); err == nil {
			t.Errorf("invalid address accepted: %q", address)
		}
	}
}
