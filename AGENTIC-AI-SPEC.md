# Agentic AI

Copilot and triage rules are not restated here. They are checked by [backend/tests/architecture.contract.test.ts](backend/tests/architecture.contract.test.ts) and [eslint.config.js](eslint.config.js).

The runtime is [backend/src/agent](backend/src/agent). The worker is [backend/src/worker.ts](backend/src/worker.ts). Shared AI schemas and the error-status map are in [packages/shared/src](packages/shared/src).

`AI_ENABLED` defaults to false. The boot schema in [backend/src/config/env.ts](backend/src/config/env.ts) is the list of keys. `.env.example` must contain every key in that schema.
