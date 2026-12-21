import { fixupConfigRules, fixupPluginRules } from '@eslint/compat'
import { FlatCompat } from '@eslint/eslintrc'
import js from '@eslint/js'
import tsParser from '@typescript-eslint/parser'
import { defineConfig, globalIgnores } from 'eslint/config'
import _import from 'eslint-plugin-import'
import noLoops from 'eslint-plugin-no-loops'
import noRelativeImportPaths from 'eslint-plugin-no-relative-import-paths'
import react from 'eslint-plugin-react'

const compat = new FlatCompat({
  baseDirectory: process.cwd(),
  recommendedConfig: js.configs.recommended,
  allConfig: js.configs.all,
})

export default defineConfig([
  globalIgnores([
    '**/.next',
    '**/node_modules',
    'next-env.d.ts',
    'out',
    '.work',
    // Code of the upstream GraphQL server, kept as it is there. It follows
    // that project's rules, not these (relative imports, import order).
    'src/gql/index.ts',
    'src/gql/constants.ts',
    'src/gql/db/**',
    'src/gql/resolvers/*.ts',
    'src/gql/resolvers/accounts/**',
    'src/gql/resolvers/events/**',
    'src/gql/resolvers/loaders/utils.ts',
    'src/lib/chains.ts',
    'src/lib/constants.ts',
    // Generated from proto/spx/v1 (pnpm proto).
    'src/spx/records/**',
  ]),
  {
    extends: fixupConfigRules(
      compat.extends(
        'eslint:recommended',
        'plugin:react/recommended',
        'plugin:react-hooks/recommended',
        'plugin:@typescript-eslint/eslint-recommended',
        'plugin:@typescript-eslint/recommended',
      ),
    ),

    files: ['**/*.ts', '**/*.tsx'],

    plugins: {
      react: fixupPluginRules(react),
      import: fixupPluginRules(_import),
      'no-loops': noLoops,
      'no-relative-import-paths': noRelativeImportPaths,
    },

    languageOptions: {
      parser: tsParser,
    },

    settings: {
      react: {
        version: 'detect',
      },

      'import/resolver': {
        typescript: {
          project: './tsconfig.json',
        },
      },
    },

    rules: {
      'no-loops/no-loops': 2,
      'no-console': 1,
      'react-hooks/exhaustive-deps': 2,

      // react-hooks v7 newly enables the React Compiler rules; warn until the codebase complies.
      'react-hooks/refs': 1,
      'react-hooks/set-state-in-effect': 1,
      'react-hooks/preserve-manual-memoization': 1,
      'react-hooks/use-memo': 1,
      'react-hooks/immutability': 1,
      'react-hooks/incompatible-library': 1,

      'import/order': [
        2,
        {
          groups: [
            ['external', 'builtin'],
            ['internal', 'parent', 'sibling', 'index', 'object'],
            ['type'],
          ],

          pathGroups: [
            {
              pattern: 'react',
              group: 'external',
              position: 'before',
            },
          ],

          pathGroupsExcludedImportTypes: [],
          'newlines-between': 'always',

          alphabetize: {
            order: 'asc',
          },
        },
      ],

      'no-relative-import-paths/no-relative-import-paths': [
        2,
        {
          allowSameFolder: false,
          prefix: '~',
        },
      ],
    },
  },
  {
    // The store reader parses a binary format and walks chunks one by one,
    // stopping early. Loops are the plain way to write that.
    files: [
      'src/spx/**/*.ts',
      'src/data/**/*.ts',
      'src/gql/resolvers/loaders/*.ts',
      'src/**/*.test.ts',
    ],
    rules: { 'no-loops/no-loops': 0 },
  },
  {
    // Command line tools: they loop and they print.
    files: ['tools/**/*.ts'],
    rules: { 'no-loops/no-loops': 0, 'no-console': 0 },
  },
])
