const nextJest = require("next/jest");

const createJestConfig = nextJest({
  dir: "./"
});

const customJestConfig = {
  testEnvironment: "jest-environment-jsdom",
  // base58-js exposes only an import condition. Use the same real entry
  // point when next/jest compiles the address validator to CommonJS.
  moduleNameMapper: { "^base58-js$": "<rootDir>/node_modules/base58-js/index.js" },
  setupFilesAfterEnv: ["<rootDir>/jest.setup.ts"],
  testMatch: ["**/__tests__/**/*.test.ts?(x)"],
  modulePathIgnorePatterns: ["[/\\\\]\\.next[/\\\\]"]
};

module.exports = createJestConfig(customJestConfig);
