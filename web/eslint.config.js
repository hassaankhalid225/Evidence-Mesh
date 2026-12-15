import js from "@eslint/js";
import tseslint from "typescript-eslint";
import reactHooks from "eslint-plugin-react-hooks";

export default tseslint.config(
  { ignores: ["dist", "node_modules", "src/api/schema.d.ts"] },
  {
    files: ["**/*.{ts,tsx}"],
    extends: [js.configs.recommended, ...tseslint.configs.strict],
    plugins: { "react-hooks": reactHooks },
    rules: {
      ...reactHooks.configs.recommended.rules,
      "@typescript-eslint/no-unused-vars": ["error", { argsIgnorePattern: "^_" }],
      // CSP: no eval-like constructs.
      "no-eval": "error",
      "no-implied-eval": "error",
      "no-new-func": "error",
      // Inline styles would need style-src 'unsafe-inline'.
      "no-restricted-syntax": [
        "error",
        {
          selector: "JSXAttribute[name.name='style']",
          message: "No inline styles (CSP style-src 'self'). Use Tailwind classes.",
        },
        { selector: "JSXAttribute[name.name='dangerouslySetInnerHTML']", message: "Never inject HTML." },
      ],
      "no-restricted-globals": [
        "error",
        { name: "localStorage", message: "Use src/lib/theme.ts only (theme preference)." },
      ],
    },
  },
  {
    files: ["scripts/**/*.mjs", "public/**/*.js"],
    extends: [js.configs.recommended],
    languageOptions: {
      globals: {
        console: "readonly",
        process: "readonly",
        window: "readonly",
        document: "readonly",
        localStorage: "readonly",
      },
    },
  },
);
