import tsParser from "@typescript-eslint/parser";

export default [
  { ignores: ["dist/**", "playwright-report/**", "test-results/**"] },
  {
    files: ["**/*.{ts,tsx}"],
    languageOptions: { parser: tsParser },
  },
  {
    files: ["**/*.{ts,tsx,mjs}"],
    rules: {
      "no-debugger": "error",
      "no-duplicate-imports": ["error", { allowSeparateTypeImports: true }],
      "no-unsafe-finally": "error",
    },
  },
];
