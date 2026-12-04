# ADR-0003 — Agentic AI runtime

- Status: Accepted
- Date: 2026-08-19

The runtime is server-side, in `backend/src/agent`. Tools call services with an `Actor`. The System Actor is `kind: 'system'` plus `capability: 'triage'`, not a role. Writes from the copilot are staged. Triage is an outbox poller in `worker.ts`.

Those decisions are checked by `backend/tests/architecture.contract.test.ts` and `eslint.config.js`. This note is not a second contract.
