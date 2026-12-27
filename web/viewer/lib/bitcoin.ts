import { AddressType, getAddressInfo, Network } from "bitcoin-address-validation";
import type { CryptoAddress } from "./viewer-api-types";

export function isBitcoin(entry: CryptoAddress): boolean {
  return entry.currency.trim().toUpperCase() === "BTC";
}

export function isBitcoinAddress(address: string): boolean {
  if (!/^[a-zA-Z0-9]{26,62}$/.test(address)) return false;
  try {
    const info = getAddressInfo(address);
    return info.network === Network.mainnet && info.type !== AddressType.unknown;
  } catch {
    return false;
  }
}

export function bitcoinFields(addresses: CryptoAddress[] = []): string[] {
  const fields = addresses.filter(isBitcoin).map((entry) => entry.address);
  return fields.length ? fields : [""];
}

// An omitted property leaves the stored list untouched on unrelated edits.
// Preserve the order and notes of destinations configured in the admin console.
export function donationUpdate(addresses: CryptoAddress[] = [], fields: string[]): CryptoAddress[] | undefined {
  const original = bitcoinFields(addresses);
  const values = fields.map((value) => value.trim());
  if (values.length !== original.length) {
    throw new Error("Donation settings changed. Reload your profile and try again.");
  }
  if (values.every((value, i) => value === original[i])) return undefined;
  if (values.some((value) => value && !isBitcoinAddress(value))) {
    throw new Error("Use a Bitcoin mainnet receiving address, without a payment link or amount.");
  }
  let index = 0;
  const updated: CryptoAddress[] = [];
  for (const entry of addresses) {
    if (!isBitcoin(entry)) {
      updated.push(entry);
      continue;
    }
    const address = values[index++];
    if (address) updated.push({ ...entry, address });
  }
  if (index === 0 && values[0]) updated.push({ currency: "BTC", address: values[0] });
  return updated;
}

// Ignore invalid legacy rows from older API versions. Only validated BTC
// destinations can be used as the path in a bitcoin: URI.
export function publicDestinations(addresses: CryptoAddress[] = []): CryptoAddress[] {
  return addresses.filter((entry) => !isBitcoin(entry) || isBitcoinAddress(entry.address));
}

export function bitcoinRequest(address: string, sats: string) {
  if (!isBitcoinAddress(address)) return null;
  const uri = `bitcoin:${address}`;
  if (sats === "") return { uri };
  const btc = satsToBTC(sats);
  return btc ? { uri: `${uri}?amount=${btc}`, btc } : null;
}

export function satsToBTC(sats: string) {
  if (!/^[0-9]{1,16}$/.test(sats)) return null;
  const digits = sats.replace(/^0+/, "");
  if (!digits || (digits.length === 16 && digits > "2100000000000000")) return null;
  // BIP 321 expresses amounts as decimal BTC. Keep every digit in text.
  const padded = digits.padStart(9, "0");
  const fraction = padded.slice(-8).replace(/0+$/, "");
  return padded.slice(0, -8) + (fraction ? `.${fraction}` : "");
}
