# Work Order Desk

Field service work-order app. A technician logs a job, tracks it, and closes it. A dispatcher sees every job.

This file is not the contract. The contract is executable:

- Types, DTOs, cookies, and write schemas live in [packages/shared/src](packages/shared/src).
- Each `ErrorCode` has one HTTP status in `ERROR_HTTP_STATUS`. `HttpError` throws if the status does not match.
- Layering, the copilot tool allowlist, the System Actor shape, env keys, and the other invariants are checked by [backend/tests/architecture.contract.test.ts](backend/tests/architecture.contract.test.ts).
- Import bans are in [eslint.config.js](eslint.config.js).

If this file disagrees with those, those win. Do not add a rule here that a type, a lint, or a test can check.
