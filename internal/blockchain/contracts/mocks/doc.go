// Package mocks holds abigen bindings for local test-only Solidity mocks such
// as MockEIP3009Stablecoin, which simulates Circle's EURC and USDC
// (FiatTokenV2_2) with an unrestricted mint faucet on a local Hardhat or Anvil
// node.
//
// In production on Base, Tooken never deploys its own stablecoin and points
// directly to Circle's official EURC and USDC contracts. This package is for
// tests only: the production server binary must never import it
// (`go list -deps . | grep contracts/mocks` must remain empty).
package mocks
