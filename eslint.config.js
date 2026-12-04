const js = require('@eslint/js');
const tseslint = require('typescript-eslint');
const prettier = require('eslint-config-prettier');

module.exports = tseslint.config(
  { ignores: ['**/dist/**', '**/node_modules/**', '**/coverage/**'] },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  prettier,
  {
    rules: {
      '@typescript-eslint/no-unused-vars': ['error', { argsIgnorePattern: '^_', varsIgnorePattern: '^_' }],
    },
  },
  {
    files: ['src/**/*.{ts,tsx}', 'backend/src/**/*.ts', 'frontend/src/**/*.{ts,tsx}', 'packages/**/*.ts'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          paths: [
            { name: 'ws', message: 'WebSockets are out of scope. Use the existing SSE copilot stream.' },
            { name: 'socket.io', message: 'WebSockets are out of scope. Use the existing SSE copilot stream.' },
            { name: 'socket.io-client', message: 'WebSockets are out of scope. Use the existing SSE copilot stream.' },
            { name: 'openai', message: 'Call the provider adapter in backend/src/agent/provider.ts. Do not add an LLM SDK.' },
            { name: 'langchain', message: 'The agent runtime is hand-rolled. Do not add LangChain.' },
            { name: '@langchain/core', message: 'The agent runtime is hand-rolled. Do not add LangChain.' },
          ],
        },
      ],
    },
  },
  {
    files: ['src/controllers/**/*.ts', 'backend/src/controllers/**/*.ts'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          paths: [{ name: 'mongoose', message: 'Controllers map HTTP to DTOs. Do not import mongoose.' }],
        },
      ],
    },
  },
  {
    files: ['src/services/**/*.ts', 'backend/src/services/**/*.ts'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          paths: [
            { name: 'express', message: 'Services take an Actor, never Request or Response.' },
            { name: 'mongoose', message: 'Services must not import mongoose. Use a repository.' },
          ],
          patterns: [
            {
              group: ['**/agent/**', '**/agent'],
              message: 'Services must not import the agent runtime. The agent calls services, not the other way around.',
            },
          ],
        },
      ],
    },
  },
  {
    files: ['src/routes/**/*.ts', 'backend/src/routes/**/*.ts'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          paths: [{ name: 'mongoose', message: 'Routes wire controllers and middleware only.' }],
          patterns: [
            {
              group: ['**/repositories/**', '**/models/**', '**/services/**', '**/agent/**'],
              message: 'Routes wire controllers and middleware only.',
            },
          ],
        },
      ],
    },
  },
  {
    files: ['src/models/**/*.ts', 'backend/src/models/**/*.ts'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: ['**/services/**', '**/controllers/**', '**/routes/**', '**/agent/**', '**/repositories/**'],
              message: 'Models export schemas and mappers. They do not import upper layers.',
            },
          ],
        },
      ],
    },
  },
  {
    files: ['src/repositories/**/*.ts', 'backend/src/repositories/**/*.ts'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: ['**/services/**', '**/controllers/**', '**/routes/**', '**/agent/**'],
              message: 'Repositories own queries. They do not import services, controllers, routes, or the agent.',
            },
          ],
        },
      ],
    },
  },
  {
    files: ['src/agent/**/*.ts', 'backend/src/agent/**/*.ts'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: ['**/config/logger', '**/config/logger.js', '../config/logger.js', '../../config/logger.js'],
              message: 'The agent runtime must not log. Prompt text and tool args stay out of logs.',
            },
          ],
        },
      ],
    },
  },
  {
    files: ['src/api/**/*.{ts,tsx}', 'frontend/src/api/**/*.{ts,tsx}'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          paths: [
            {
              name: '@tanstack/react-query',
              message: 'Query hooks live in features/*/queries.ts or hooks/, not in api/.',
            },
          ],
        },
      ],
    },
  },
);
