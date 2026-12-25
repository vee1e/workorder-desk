<div align="center">

### Work Order Desk

[![codecov](https://codecov.io/gh/vee1e/workorder-desk/branch/master/graph/badge.svg)](https://codecov.io/gh/vee1e/workorder-desk)

</div>

A web application for field service teams. A technician logs a job, tracks it, and closes it. A dispatcher sees every job on the team. Built with a Go HTTP API, MongoDB, React, and an opt-in OpenAI-compatible AI Copilot & Triage Agent.

## Demo

![Work Order Desk live AI Copilot, Approval & Triage Demo](docs/demo.gif)

> Full resolution recording: [docs/demo.mp4](docs/demo.mp4) (`1920×1200`, 30 fps H.264) — live sign-in, work order creation, AI Copilot SSE tool calling with human-in-the-loop approval, and autonomous Triage suggestion.

A work order is a job to do in the field. Each work order has a title, a description, a status, and a priority. The status is `pending`, `in_progress`, or `done`. The priority is `low`, `medium`, or `high`.

## Roles

- A technician is a user. A technician owns their work orders.
- A dispatcher is an admin. An admin manages users and sees every work order.
- A visitor can register, log in, and reset a password.

## Auth and security

- The app uses cookies for login. The cookies are httpOnly. JavaScript cannot read them.
- The app rotates refresh tokens. It detects reused tokens and revokes the token family.
- The app stores passwords with bcrypt at cost 12.
- The API uses a closed error catalog.
- Every request has a request ID.

## Tech stack

| Layer | Technology |
|---|---|
| Backend API | Go (`net/http`), `mongo-driver`, bcrypt, HMAC-signed httpOnly cookies |
| Database | MongoDB 7.x |
| Frontend | React 18 with TypeScript 5, Vite 5, Tailwind CSS 3 |
| Server state | TanStack Query 5 |
| Shared types | `@workorders/shared` (`packages/shared`) |
| AI runtime | OpenAI-compatible SSE streaming + tool calling with human approval |
| Tests | Go `testing`, Vitest |
| Containers | Distroless Go container + Docker Compose |

## AI features

AI is opt-in and off by default: without `AI_ENABLED=true` (plus `AI_BASE_URL`, `AI_API_KEY`, and `AI_MODEL`) the AI endpoints return `503 AI_UNAVAILABLE` and the app behaves as a pure work-order desk.

- **AI Copilot**: slide-over assistant in the header (**AI Copilot**). Streams responses over SSE, auto-runs read-only queries (`list_work_orders`), and pauses every write (`create_work_order`, `update_work_order`, `delete_work_order`) for explicit **Approve / Reject** confirmation before mutating MongoDB.
- **Triage Agent**: `/app/admin/agents` shows the triage policy, run history with token counts, and a live **Run Triage Now** trigger (`POST /api/v1/admin/agents/triage/run`) that summarizes urgent work orders, recommends priority, and flags critical issues for dispatchers.

## Run with Docker

1. Copy the environment template. Run `cp .env.example .env`.
2. Start the stack. Run `docker compose up --build`.
3. Open http://localhost:5173.
4. Log in as `admin@example.com` with `Admin1234`.

You can also log in as `user@example.com` with `User1234`.

## Run without Docker

1. Copy the environment template. Run `cp .env.example .env`.
2. Install packages. Run `npm install`.
3. Create the seed users. Run `npm run seed`.
4. Add demo data. Run `npm run seed:demo`.
5. Start the app. Run `npm run dev`.

The backend runs on port 4000. The frontend runs on port 5173.

The seed command creates an admin user and a user. The demo command adds technicians and work orders. The demo data makes the app look lived in.

To try the Copilot after `npm run seed:demo`, the triage worker is a separate process: run `npm run worker` in a second terminal (or `docker compose up`, which runs it as a container). The worker needs no extra setup — it reads the same `.env` as the backend.

## Checks

Run these commands before you push a change.

```
npm run lint
npm run typecheck
npm test
npm run build
```

CI runs these checks on every push. CI also runs coverage gates. `npm run worker` is a separate long-running process (the autonomous triage agent); it is not part of the checks. Start it locally with `npm run worker` (or `npm run worker:dev` for watch mode).

## Production notes

- The demo accounts are public and shown on the login page. Change the admin password before you use the app in public.
- Password reset emails use Resend. Set `RESEND_API_KEY` and verify a sender domain before real users sign up.
- Work-order search uses a case-insensitive regex. It is correct but does a full scan. It is fine at starter scale.
- The triage worker is a separate process. Both compose files start a `worker` service next to the API.

## Project structure

- `backend`: the Express API. It uses a layered architecture.
- `backend/src/agent`: the agentic AI runtime (runtime loop, tool registry, OpenAI-compatible provider, injection policy).
- `backend/src/worker.ts`: the autonomous triage worker — a separate process (outbox poller + policy enforcement).
- `frontend`: the React application.
- `frontend/src/features/copilot`: the Copilot UI (dockable panel, SSE stream hook, approval modal).
- `frontend/src/features/admin`: the admin agent settings and run-history pages.
- `packages/shared`: the shared zod schemas and TypeScript types.
- `SPEC.md`: pointer to the executable contract (types, lints, `backend/tests/architecture.contract.test.ts`). Not a second spec.

## Environment variables

Copy `.env.example` to `.env`. The `.env` file is ignored by git. Never commit real secrets. Generate secrets with `openssl rand -hex 32`.

The app reads the `.env` file from the backend workspace or from the repo root. Docker Compose reads the root `.env` file.

The AI keys (`AI_ENABLED`, `AI_BASE_URL`, `AI_API_KEY`, model/budget/worker tunables) are all documented in `.env.example` under the "Agentic AI" section. AI is off by default; see [AI features](#ai-features).
