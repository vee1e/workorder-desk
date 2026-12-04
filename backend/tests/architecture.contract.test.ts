import { readdirSync, readFileSync, statSync } from 'node:fs';
import { dirname, join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import { z } from 'zod';
import {
  aiCreateWorkOrderSchema,
  aiDeleteWorkOrderSchema,
  aiUpdateWorkOrderSchema,
  changePasswordSchema,
  createWorkOrderSchema,
  deleteWorkOrderSchema,
  ERROR_HTTP_STATUS,
  forgotPasswordSchema,
  loginSchema,
  registerSchema,
  resetPasswordSchema,
  roleSchema,
  sendCopilotMessageSchema,
  sseEventSchema,
  triageProposalSchema,
  updateAiSchema,
  updateProfileSchema,
  updateRoleSchema,
  updateStatusSchema,
  updateWorkOrderSchema,
} from '@workorders/shared';
import { copilotTools } from '../src/agent/tools.js';
import { systemActor } from '../src/utils/actor.js';
import { HttpError } from '../src/utils/http-error.js';
import { workOrderService } from '../src/services/work-order.service.js';

const here = dirname(fileURLToPath(import.meta.url));
const backendRoot = resolve(here, '..');
const repoRoot = resolve(here, '../..');
const srcRoot = join(backendRoot, 'src');

const IMPORT_RE = /(?:import|export)\s+(?:type\s+)?(?:[^'";]*?\sfrom\s+)?['"]([^'"]+)['"]/g;

function walk(dir: string): string[] {
  const out: string[] = [];
  for (const name of readdirSync(dir)) {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) out.push(...walk(path));
    else if (name.endsWith('.ts') || name.endsWith('.tsx')) out.push(path);
  }
  return out;
}

function importsOf(source: string): string[] {
  return [...source.matchAll(IMPORT_RE)].map((match) => match[1] ?? '');
}

function layerOf(relFromSrc: string): string | null {
  return relFromSrc.match(/^(controllers|services|routes|models|repositories|agent|middleware)\//)?.[1] ?? null;
}

function resolveRelative(fromFile: string, spec: string): string | null {
  if (!spec.startsWith('.')) return null;
  const base = resolve(dirname(fromFile), spec).replace(/\.js$/, '');
  for (const candidate of [`${base}.ts`, `${base}.tsx`, join(base, 'index.ts')]) {
    try {
      if (statSync(candidate).isFile()) return candidate;
    } catch {
      // try the next candidate
    }
  }
  return null;
}

function objectSchema(schema: z.ZodType): z.ZodObject<z.ZodRawShape> {
  const inner = schema instanceof z.ZodEffects ? schema.innerType() : schema;
  if (!(inner instanceof z.ZodObject)) throw new Error('expected a zod object');
  return inner;
}

function isStrict(schema: z.ZodType): boolean {
  return objectSchema(schema)._def.unknownKeys === 'strict';
}

describe('architecture contract', () => {
  const backendFiles = walk(srcRoot);

  it('keeps mongoose inside models, the mongo repo, boot files, and object-id parsing', () => {
    const allowed = (rel: string) =>
      rel.startsWith('models/') ||
      rel === 'repositories/mongo.repo.ts' ||
      rel === 'server.ts' ||
      rel === 'worker.ts' ||
      rel.startsWith('scripts/') ||
      rel === 'utils/object-id.ts';
    const offenders = backendFiles.filter((file) => {
      const rel = relative(srcRoot, file);
      if (allowed(rel)) return false;
      return importsOf(readFileSync(file, 'utf8')).some((spec) => spec === 'mongoose');
    });
    expect(offenders.map((file) => relative(srcRoot, file))).toEqual([]);
  });

  it('keeps import direction: routes do not skip to services, services do not import the agent or express', () => {
    const banned: Record<string, RegExp[]> = {
      controllers: [/mongoose/],
      services: [/mongoose/, /^express$/, /\/agent(\/|$)/],
      routes: [/mongoose/, /\/repositories\//, /\/models\//, /\/services\//, /\/agent\//],
      models: [/\/services\//, /\/controllers\//, /\/routes\//, /\/agent\//, /\/repositories\//],
      repositories: [/\/services\//, /\/controllers\//, /\/routes\//, /\/agent\//],
    };
    const offenders: string[] = [];
    for (const file of backendFiles) {
      const rel = relative(srcRoot, file);
      const layer = layerOf(rel);
      const rules = layer ? banned[layer] : undefined;
      if (!rules) continue;
      for (const spec of importsOf(readFileSync(file, 'utf8'))) {
        if (rules.some((rule) => rule.test(spec))) offenders.push(`${rel} imports ${spec}`);
      }
    }
    expect(offenders).toEqual([]);
  });

  it('has no import cycles under backend/src', () => {
    const graph = new Map<string, string[]>();
    for (const file of backendFiles) {
      const deps = importsOf(readFileSync(file, 'utf8'))
        .map((spec) => resolveRelative(file, spec))
        .filter((dep): dep is string => dep !== null && dep.startsWith(srcRoot));
      graph.set(file, deps);
    }
    const color = new Map<string, 'gray' | 'black'>();
    const cycles: string[] = [];
    function visit(file: string, stack: string[]): void {
      color.set(file, 'gray');
      for (const dep of graph.get(file) ?? []) {
        if (color.get(dep) === 'gray') {
          cycles.push([...stack, relative(srcRoot, file), relative(srcRoot, dep)].join(' -> '));
          continue;
        }
        if (!color.has(dep)) visit(dep, [...stack, relative(srcRoot, file)]);
      }
      color.set(file, 'black');
    }
    for (const file of graph.keys()) {
      if (!color.has(file)) visit(file, []);
    }
    expect(cycles).toEqual([]);
  });

  it('registers middleware in the required order and does not parse urlencoded bodies', () => {
    const app = readFileSync(join(srcRoot, 'app.ts'), 'utf8');
    const markers = [
      "app.set('trust proxy'",
      'app.use(requestIdMiddleware)',
      'app.use(httpLogger)',
      'app.use(\n    helmet(',
      'app.use(\n    compression(',
      'app.use(\n    cors(',
      'app.use(cookieParser(',
      "express.json({ limit: '32kb' })",
      'app.use(hpp())',
      'app.use(rejectDangerousKeys)',
      'app.use(globalLimiter)',
      'app.use(healthRoutes)',
      "app.use('/api/v1', routes)",
      'app.use(notFoundHandler)',
      'app.use(errorMiddleware)',
    ];
    let cursor = 0;
    for (const marker of markers) {
      const index = app.indexOf(marker, cursor);
      expect(index, marker).toBeGreaterThanOrEqual(cursor);
      cursor = index + marker.length;
    }
    expect(app).toContain("defaultSrc: [\"'none'\"]");
    expect(app).toContain('credentials: true');
    const sources = backendFiles.map((file) => readFileSync(file, 'utf8')).join('\n');
    expect(sources).not.toContain('urlencoded');
  });

  it('redacts secrets and does not let the agent runtime import the logger', () => {
    const logger = readFileSync(join(srcRoot, 'config/logger.ts'), 'utf8');
    for (const path of ['passwordHash', 'AI_API_KEY', 'req.headers.cookie', 'tokenHash']) {
      expect(logger).toContain(path);
    }
    const agentFiles = walk(join(srcRoot, 'agent'));
    const logging = agentFiles.filter((file) => importsOf(readFileSync(file, 'utf8')).some((spec) => spec.includes('logger')));
    expect(logging).toEqual([]);
  });

  it('matches .env.example to the boot schema and leaves AI off by default', () => {
    const env = readFileSync(join(srcRoot, 'config/env.ts'), 'utf8');
    const example = readFileSync(join(repoRoot, '.env.example'), 'utf8');
    const schemaKeys = [...env.matchAll(/^ {4}([A-Z][A-Z0-9_]+):/gm)].map((match) => match[1] ?? '');
    const exampleKeys = new Set([...example.matchAll(/^([A-Z][A-Z0-9_]+)=/gm)].map((match) => match[1] ?? ''));
    expect(schemaKeys.filter((key) => !exampleKeys.has(key))).toEqual([]);
    expect(example).toContain('AI_ENABLED=false');
    expect(env).toContain("AI_ENABLED:");
    expect(env).toMatch(/AI_ENABLED:[\s\S]*?\.default\('false'\)/);
  });

  it('does not scale the API or turn standalone Mongo into a replica set', () => {
    for (const file of ['docker-compose.yml', 'docker-compose.prod.yml']) {
      const text = readFileSync(join(repoRoot, file), 'utf8');
      expect(text).not.toMatch(/^\s*replicas:/m);
      expect(text).not.toMatch(/replSet/);
      expect(text).toMatch(/image:\s*mongo:7/);
    }
    const runtime = readFileSync(join(srcRoot, 'agent/runtime.ts'), 'utf8');
    expect(runtime).toContain('const pendingApprovals = new Map');
    const nginx = readFileSync(join(repoRoot, 'nginx/nginx.conf'), 'utf8');
    expect(nginx).toContain('proxy_buffering off');
  });

  it('keeps the System Actor off the role union', () => {
    expect(systemActor('triage')).toEqual({
      id: 'system',
      role: 'user',
      kind: 'system',
      capability: 'triage',
    });
    expect(roleSchema.options).toEqual(['admin', 'user', 'viewer']);
    expect(roleSchema.options).not.toContain('system');
  });

  it('rejects a System Actor on every work-order path except triagePatch', async () => {
    const actor = systemActor('triage');
    await expect(workOrderService.list(actor, { limit: 1 })).rejects.toBeInstanceOf(HttpError);
    await expect(
      workOrderService.create(actor, { title: 'nope', priority: 'low', status: 'pending' }),
    ).rejects.toBeInstanceOf(HttpError);
    await expect(workOrderService.get(actor, '0'.repeat(24))).rejects.toMatchObject({ code: 'FORBIDDEN' });
    await expect(
      workOrderService.update(actor, '0'.repeat(24), { version: 1, title: 'nope' }),
    ).rejects.toMatchObject({ code: 'FORBIDDEN' });
    await expect(workOrderService.remove(actor, '0'.repeat(24), 1)).rejects.toMatchObject({ code: 'FORBIDDEN' });
    const human = { id: 'u', role: 'admin' as const, kind: 'human' as const };
    await expect(workOrderService.triagePatch(human, '0'.repeat(24), { priority: 'high' })).rejects.toMatchObject({
      code: 'FORBIDDEN',
    });
  });

  it('keeps copilot writes staged and viewer-free, with version and owner out of the model schema', () => {
    expect(copilotTools.map((tool) => tool.name)).toEqual([
      'list_my_work_orders',
      'search_my_work_orders',
      'get_profile',
      'admin_list_work_orders',
      'admin_list_users',
      'admin_metrics',
      'create_work_order',
      'update_work_order',
      'delete_work_order',
    ]);
    for (const tool of copilotTools) {
      if (tool.mode === 'write') {
        expect(tool.requiresApproval).toBe(true);
        expect(tool.roles).not.toContain('viewer');
      } else {
        expect(tool.requiresApproval).toBe(false);
      }
    }
    expect(copilotTools.filter((tool) => tool.roles.includes('admin') && tool.roles.length === 1).map((tool) => tool.name)).toEqual([
      'admin_list_work_orders',
      'admin_list_users',
      'admin_metrics',
    ]);
    for (const schema of [aiCreateWorkOrderSchema, aiUpdateWorkOrderSchema, aiDeleteWorkOrderSchema]) {
      const keys = Object.keys(objectSchema(schema).shape);
      expect(keys).not.toContain('version');
      expect(keys).not.toContain('owner');
    }
    expect(Object.keys(objectSchema(triageProposalSchema).shape)).toEqual([
      'summary',
      'suggestedPriority',
      'flagForDispatcher',
    ]);
  });

  it('requires strict object schemas on writes and a closed SSE event set', () => {
    for (const schema of [
      registerSchema,
      loginSchema,
      forgotPasswordSchema,
      resetPasswordSchema,
      createWorkOrderSchema,
      updateWorkOrderSchema,
      deleteWorkOrderSchema,
      updateProfileSchema,
      changePasswordSchema,
      updateRoleSchema,
      updateStatusSchema,
      updateAiSchema,
      sendCopilotMessageSchema,
      triageProposalSchema,
    ]) {
      expect(isStrict(schema)).toBe(true);
    }
    const events = sseEventSchema.options.map((option) => option.shape.event.value);
    expect(events).toEqual([
      'token',
      'tool_call_start',
      'tool_approval_required',
      'tool_approval_expired',
      'tool_result',
      'message_done',
      'error',
      'ping',
    ]);
  });

  it('binds every error code to the status the handlers already throw', () => {
    expect(ERROR_HTTP_STATUS.AI_APPROVAL_EXPIRED).toBe(409);
    expect(ERROR_HTTP_STATUS.AUTH_GENERIC).toBe(401);
    expect(() => new HttpError(410, 'AI_APPROVAL_EXPIRED', 'no')).toThrow(/HTTP 409/);
    const sources = backendFiles.map((file) => readFileSync(file, 'utf8')).join('\n');
    const thrown = [...sources.matchAll(/new HttpError\(\s*(\d+),\s*'([A-Z_]+)'/g)];
    for (const match of thrown) {
      const status = Number(match[1]);
      const code = match[2] as keyof typeof ERROR_HTTP_STATUS;
      expect(ERROR_HTTP_STATUS[code]).toBe(status);
    }
  });

  it('keeps password and session secrets out of public user mappers', () => {
    const source = readFileSync(join(srcRoot, 'models/user.model.ts'), 'utf8');
    const mappers = source.slice(source.indexOf('export function toUserPublic'));
    for (const field of ['passwordHash', 'tokenHash', 'failedLoginCount', 'lockedUntil']) {
      expect(mappers).not.toContain(field);
    }
  });

  it('hashes passwords at bcrypt cost 12 and locks an account after 5 failures', () => {
    expect(readFileSync(join(srcRoot, 'utils/passwords.ts'), 'utf8')).toContain('const COST = 12');
    const repo = readFileSync(join(srcRoot, 'repositories/user.repo.ts'), 'utf8');
    expect(repo).toContain('const LOCKOUT_THRESHOLD = 5');
    expect(repo).toContain('const LOCKOUT_WINDOW_MS = 15 * 60 * 1000');
  });

  it('does not put query hooks, WebSockets, or an LLM SDK in the client', () => {
    const frontend = walk(join(repoRoot, 'frontend/src'));
    const apiHooks = frontend.filter(
      (file) => file.includes(`${join('frontend', 'src', 'api')}`) && readFileSync(file, 'utf8').includes('useQuery'),
    );
    expect(apiHooks).toEqual([]);
    const banned = /from ['"](ws|socket\.io|socket\.io-client|openai|langchain)['"]|new WebSocket\(|WebSocketServer/;
    const hits = [...backendFiles, ...frontend].filter((file) => banned.test(readFileSync(file, 'utf8')));
    expect(hits).toEqual([]);
    const routeFiles = frontend.filter((file) => file.endsWith('App.tsx') || file.includes('/pages/') || file.includes('/routes'));
    const loaders = routeFiles.filter((file) => /loader\s*:/.test(readFileSync(file, 'utf8')));
    expect(loaders).toEqual([]);
  });
});
