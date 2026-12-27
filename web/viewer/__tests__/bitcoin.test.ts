import { bitcoinRequest, donationUpdate, isBitcoinAddress, publicDestinations } from "../lib/bitcoin";

const address = "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4";
const taproot = "bc1p0xlxvlhemja6c4dqv22uapctqupfhlxm9h8z3k2e72q4k9hcz7vqzk5jj0";

test("only mainnet receiving addresses are offered, preserving address case", () => {
  for (const valid of [address, address.toUpperCase(), taproot, "1BoatSLRHtKNngkdXEeobR76b53LETtpyT", "3J98t1WpEZ73CNmQviecrnyiWrnqRhWNLy"]) {
    expect(bitcoinRequest(valid, "")).toEqual({ uri: `bitcoin:${valid}` });
  }
  for (const value of ["bc1xyz", address + "?amount=1", address + "#x", "bitcoin:" + address, "mipcBbFg9gMiCh81Kj8tqqdgoZub1ZJRfn", "BC" + address.slice(2)]) {
    expect(isBitcoinAddress(value)).toBe(false);
    expect(bitcoinRequest(value, "123")).toBeNull();
    expect(publicDestinations([{ currency: "btc", address: value }])).toEqual([]);
  }
});

test("satoshi amounts use exact decimal BTC without exponents", () => {
  for (const [sats, btc] of [["1", "0.00000001"], ["000123", "0.00000123"], ["12000", "0.00012"], ["100000000", "1"], ["100000001", "1.00000001"], ["2100000000000000", "21000000"]]) {
    expect(bitcoinRequest(address, sats)).toEqual({ uri: `bitcoin:${address}?amount=${btc}`, btc });
  }
  for (const invalid of ["0", "00", "-1", "1e5", "1.2", "1,000", " ", "1&amount=10", "2100000000000001"]) {
    expect(bitcoinRequest(address, invalid)).toBeNull();
  }
});

test("profile edits keep other addresses, order and notes", () => {
  const other = { currency: "ETH", address: "0xabc123" };
  const entries = [{ currency: "BTC", address, note: "First" }, other, { currency: "btc", address: taproot }];
  expect(donationUpdate(entries, [address, taproot])).toBeUndefined();
  expect(donationUpdate(entries, [taproot, ""])).toEqual([{ currency: "BTC", address: taproot, note: "First" }, other]);
  expect(donationUpdate(entries, ["", ""])).toEqual([other]);
});
