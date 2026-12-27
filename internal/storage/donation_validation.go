package storage

import "bitriver-live/internal/domain"

const MaxDonationAddressLength = domain.MaxDonationAddressLength

// NormalizeDonationAddress applies the same rules to both storage backends
// and to direct callers of the profile API.
func NormalizeDonationAddress(addr domain.CryptoAddress) (domain.CryptoAddress, error) {
	return domain.NormalizeDonationAddress(addr)
}
