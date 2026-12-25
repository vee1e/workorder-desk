import { useState, type FormEvent } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { AgentConfig, AgentRun, Metrics, OffsetPage, Role, UserAdmin, UserPublic } from '@workorders/shared';
import { api, errMsg } from '../api';
import { useMe } from '../App';
import { WorkOrderTable } from './WorkOrders';

export function AdminWorkOrdersPage() {
  return <WorkOrderTable endpoint="/admin/work-orders" title="All Work Orders" />;
}

export function ProfilePage() {
  const { data: me } = useMe();
  const qc = useQueryClient();
  const [name, setName] = useState(me?.name ?? '');
  const [curPw, setCurPw] = useState('');
  const [newPw, setNewPw] = useState('');
  const [msg, setMsg] = useState('');
  const [err, setErr] = useState('');

  const saveName = async (e: FormEvent) => {
    e.preventDefault(); setMsg(''); setErr('');
    try {
      const u = await api.patch<UserPublic>('/users/me', { name });
      qc.setQueryData(['me'], u);
      setMsg('Profile updated.');
    } catch (ex) { setErr(errMsg(ex)); }
  };

  const savePw = async (e: FormEvent) => {
    e.preventDefault(); setMsg(''); setErr('');
    try {
      await api.post('/users/me/password', { currentPassword: curPw, newPassword: newPw });
      setCurPw(''); setNewPw('');
      setMsg('Password changed.');
    } catch (ex) { setErr(errMsg(ex)); }
  };

  return (
    <div className="mx-auto max-w-lg space-y-5">
      <h1 className="text-xl font-bold text-white">Profile</h1>
      {msg && <div className="rounded bg-emerald-950/70 p-2 text-xs text-emerald-300">{msg}</div>}
      {err && <div className="rounded bg-red-950/70 p-2 text-xs text-red-300">{err}</div>}
      <form onSubmit={saveName} className="card space-y-3">
        <div className="text-xs text-zinc-400">{me?.email} · Role: <strong className="text-amber-300">{me?.role}</strong></div>
        <input className="input" value={name} onChange={(e) => setName(e.target.value)} required />
        <button className="btn">Update name</button>
      </form>
      <form onSubmit={savePw} className="card space-y-3">
        <h2 className="text-sm font-semibold text-white">Change password</h2>
        <input className="input" type="password" placeholder="Current password" value={curPw} onChange={(e) => setCurPw(e.target.value)} required />
        <input className="input" type="password" placeholder="New password (8+ chars)" value={newPw} onChange={(e) => setNewPw(e.target.value)} required />
        <button className="btn">Change password</button>
      </form>
    </div>
  );
}

export function AdminUsersPage() {
  const { data: me } = useMe();
  const qc = useQueryClient();
  const [search, setSearch] = useState('');
  const metrics = useQuery({ queryKey: ['admin-metrics'], queryFn: () => api.get<Metrics>('/admin/metrics') });
  const users = useQuery({
    queryKey: ['admin-users', search],
    queryFn: () => api.get<OffsetPage<UserAdmin>>(`/admin/users?limit=50${search ? `&search=${encodeURIComponent(search)}` : ''}`),
  });

  const patchUser = async (id: string, sub: string, body: unknown) => {
    await api.patch(`/admin/users/${id}/${sub}`, body);
    qc.invalidateQueries({ queryKey: ['admin-users'] });
  };

  return (
    <div className="space-y-5">
      <h1 className="text-xl font-bold text-white">Admin Console</h1>
      {metrics.data && (
        <div className="grid grid-cols-3 gap-3">
          <div className="card"><div className="text-xs text-zinc-400">Users</div><div className="text-2xl font-bold text-white">{metrics.data.users}</div></div>
          <div className="card"><div className="text-xs text-zinc-400">Work Orders</div><div className="text-2xl font-bold text-amber-400">{metrics.data.workOrders}</div></div>
          <div className="card"><div className="text-xs text-zinc-400">API Uptime</div><div className="text-2xl font-bold text-emerald-400">{metrics.data.uptimeSeconds}s</div></div>
        </div>
      )}
      <input className="input max-w-xs" placeholder="Filter users..." value={search} onChange={(e) => setSearch(e.target.value)} />
      <div className="overflow-x-auto rounded-xl border border-zinc-800 bg-zinc-900/60">
        <table className="w-full text-left text-sm">
          <thead className="border-b border-zinc-800 text-xs uppercase text-zinc-400">
            <tr><th className="p-3">User</th><th className="p-3">Role</th><th className="p-3">Active</th><th className="p-3">AI</th></tr>
          </thead>
          <tbody className="divide-y divide-zinc-800">
            {users.data?.items.map((u) => (
              <tr key={u.id}>
                <td className="p-3"><div className="font-medium">{u.name}</div><div className="text-xs text-zinc-500">{u.email}</div></td>
                <td className="p-3">
                  <select className="input w-auto py-1 text-xs" value={u.role} disabled={u.id === me?.id}
                    onChange={(e) => patchUser(u.id, 'role', { role: e.target.value as Role })}>
                    <option value="user">user</option><option value="viewer">viewer</option><option value="admin">admin</option>
                  </select>
                </td>
                <td className="p-3">
                  <button className="btn-ghost text-xs" disabled={u.id === me?.id} onClick={() => patchUser(u.id, 'status', { isActive: !u.isActive })}>
                    {u.isActive ? 'Active' : 'Disabled'}
                  </button>
                </td>
                <td className="p-3">
                  <button className="btn-ghost text-xs" disabled={u.id === me?.id} onClick={() => patchUser(u.id, 'ai', { aiEnabled: !u.aiEnabled })}>
                    {u.aiEnabled ? 'Enabled' : 'Off'}
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

interface TriageRunResult {
  outcome: string;
  runId: string;
  workOrderId: string;
  workOrderTitle: string;
  suggestion: { summary: string; suggestedPriority: string; flagForDispatcher: boolean };
}

export function AdminAgentsPage() {
  const qc = useQueryClient();
  const cfg = useQuery({ queryKey: ['agent-cfg'], queryFn: () => api.get<AgentConfig>('/admin/agents/triage') });
  const runs = useQuery({ queryKey: ['agent-runs'], queryFn: () => api.get<OffsetPage<AgentRun>>('/admin/agents/runs?limit=20') });
  const [running, setRunning] = useState(false);
  const [result, setResult] = useState<TriageRunResult | null>(null);
  const [err, setErr] = useState('');

  const runTriage = async () => {
    setRunning(true); setErr('');
    try {
      const res = await api.post<TriageRunResult>('/admin/agents/triage/run', {});
      setResult(res);
      qc.invalidateQueries({ queryKey: ['agent-runs'] });
    } catch (ex) {
      setErr(errMsg(ex));
    } finally {
      setRunning(false);
    }
  };

  return (
    <div className="space-y-5">
      <div className="flex items-center justify-between">
        <h1 className="text-xl font-bold text-white">Triage Agent</h1>
        <button data-testid="run-triage-btn" className="btn" onClick={runTriage} disabled={running}>
          {running ? 'Running Triage…' : 'Run Triage Now'}
        </button>
      </div>
      {err && <div className="rounded bg-red-950/70 p-2 text-xs text-red-300">{err}</div>}
      {cfg.data && (
        <div className="card grid grid-cols-2 gap-3 text-sm sm:grid-cols-4">
          <div><div className="text-xs text-zinc-400">Status</div><div className={`font-semibold ${cfg.data.enabled ? 'text-emerald-400' : 'text-zinc-400'}`}>{cfg.data.enabled ? 'Enabled' : 'Unwired / Off'}</div></div>
          <div><div className="text-xs text-zinc-400">Mode</div><div className="font-semibold">{cfg.data.mode}</div></div>
          <div><div className="text-xs text-zinc-400">Daily Cap</div><div className="font-semibold">{cfg.data.dailyActionCap}</div></div>
          <div><div className="text-xs text-zinc-400">Flag Threshold</div><div className="font-semibold capitalize">{cfg.data.flagThreshold}</div></div>
        </div>
      )}
      {result && (
        <div data-testid="triage-result" className="card space-y-2 border-amber-400/40 bg-amber-950/20">
          <div className="flex items-center justify-between text-xs">
            <span className="font-semibold text-amber-300">Latest Triage Suggestion</span>
            <span className="font-mono text-zinc-400">Priority: <strong className="uppercase text-white">{result.suggestion.suggestedPriority}</strong> · Dispatcher flag: <strong className={result.suggestion.flagForDispatcher ? 'text-red-400' : 'text-emerald-400'}>{result.suggestion.flagForDispatcher ? 'YES' : 'NO'}</strong></span>
          </div>
          <div className="text-sm font-medium text-white">{result.workOrderTitle}</div>
          <p className="text-xs text-zinc-300">{result.suggestion.summary}</p>
        </div>
      )}
      <div className="card space-y-2">
        <h2 className="text-sm font-semibold text-white">Recent Runs ({runs.data?.total ?? 0})</h2>
        {runs.data?.items.map((r) => (
          <div key={r.id} className="flex justify-between border-t border-zinc-800 pt-2 text-xs text-zinc-300">
            <span>{r.mode} · {r.model}</span>
            <span className="font-mono text-zinc-400">{r.status} · {r.inputTokens}+{r.outputTokens} tok</span>
          </div>
        ))}
      </div>
    </div>
  );
}
