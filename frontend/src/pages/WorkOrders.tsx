import { useState, type FormEvent } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { CursorPage, WorkOrderPriority, WorkOrderPublic, WorkOrderStatus } from '@workorders/shared';
import { api, errMsg } from '../api';
import { useMe } from '../App';

const PRI_CLS: Record<WorkOrderPriority, string> = {
  high: 'bg-red-500/15 text-red-300 border-red-500/30',
  medium: 'bg-amber-500/15 text-amber-300 border-amber-500/30',
  low: 'bg-zinc-700/40 text-zinc-300 border-zinc-600',
};
const ST_CLS: Record<WorkOrderStatus, string> = {
  pending: 'bg-zinc-700/40 text-zinc-300',
  in_progress: 'bg-sky-500/15 text-sky-300',
  done: 'bg-emerald-500/15 text-emerald-300',
};

export function WorkOrderTable({ endpoint, title }: { endpoint: string; title: string }) {
  const [search, setSearch] = useState('');
  const [status, setStatus] = useState('');
  const [priority, setPriority] = useState('');

  const q = useInfiniteQuery({
    queryKey: ['work-orders', endpoint, search, status, priority],
    initialPageParam: '' as string,
    queryFn: ({ pageParam }) => {
      const p = new URLSearchParams({ limit: '20' });
      if (pageParam) p.set('cursor', pageParam);
      if (search.trim()) p.set('search', search.trim());
      if (status) p.set('status', status);
      if (priority) p.set('priority', priority);
      return api.get<CursorPage<WorkOrderPublic>>(`${endpoint}?${p.toString()}`);
    },
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });

  const items = q.data?.pages.flatMap((p) => p.items) ?? [];

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-xl font-bold text-white">{title}</h1>
        <Link to="/app/work-orders/new" className="btn">+ New Work Order</Link>
      </div>
      <div className="flex flex-wrap gap-2">
        <input className="input max-w-xs" placeholder="Search title..." value={search} onChange={(e) => setSearch(e.target.value)} />
        <select className="input w-auto" value={status} onChange={(e) => setStatus(e.target.value)}>
          <option value="">All statuses</option>
          <option value="pending">Pending</option>
          <option value="in_progress">In Progress</option>
          <option value="done">Done</option>
        </select>
        <select className="input w-auto" value={priority} onChange={(e) => setPriority(e.target.value)}>
          <option value="">All priorities</option>
          <option value="high">High</option>
          <option value="medium">Medium</option>
          <option value="low">Low</option>
        </select>
      </div>
      {q.isLoading && <div className="text-sm text-zinc-400">Loading orders...</div>}
      {q.error && <div className="text-sm text-red-400">{errMsg(q.error)}</div>}
      <div className="divide-y divide-zinc-800 rounded-xl border border-zinc-800 bg-zinc-900/60">
        {items.length === 0 && !q.isLoading && <div className="p-8 text-center text-sm text-zinc-500">No work orders found.</div>}
        {items.map((wo) => (
          <Link key={wo.id} to={`/app/work-orders/${wo.id}`} className="flex items-center justify-between gap-4 px-4 py-3 hover:bg-zinc-800/60">
            <div className="min-w-0">
              <div className="truncate font-medium text-zinc-100">{wo.title}</div>
              <div className="text-xs text-zinc-500">{wo.owner.name} · v{wo.version} · {new Date(wo.createdAt).toLocaleDateString()}</div>
            </div>
            <div className="flex shrink-0 items-center gap-2 text-xs">
              <span className={`rounded border px-2 py-0.5 capitalize ${PRI_CLS[wo.priority]}`}>{wo.priority}</span>
              <span className={`rounded px-2 py-0.5 ${ST_CLS[wo.status]}`}>{wo.status.replace('_', ' ')}</span>
            </div>
          </Link>
        ))}
      </div>
      {q.hasNextPage && (
        <button className="btn-ghost" onClick={() => q.fetchNextPage()} disabled={q.isFetchingNextPage}>
          {q.isFetchingNextPage ? 'Loading...' : 'Load more'}
        </button>
      )}
    </div>
  );
}

export function WorkOrderListPage() {
  return <WorkOrderTable endpoint="/work-orders" title="My Work Orders" />;
}

export function WorkOrderNewPage() {
  const [title, setTitle] = useState('');
  const [description, setDescription] = useState('');
  const [priority, setPriority] = useState<WorkOrderPriority>('medium');
  const [status, setStatus] = useState<WorkOrderStatus>('pending');
  const [err, setErr] = useState('');
  const nav = useNavigate();
  const qc = useQueryClient();

  const create = useMutation({
    mutationFn: () => api.post<WorkOrderPublic>('/work-orders', { title, description: description || null, priority, status }),
    onSuccess: (wo) => { qc.invalidateQueries({ queryKey: ['work-orders'] }); nav(`/app/work-orders/${wo.id}`); },
    onError: (e) => setErr(errMsg(e)),
  });

  const submit = (e: FormEvent) => { e.preventDefault(); setErr(''); create.mutate(); };

  return (
    <form onSubmit={submit} className="card mx-auto max-w-lg space-y-4">
      <h1 className="text-lg font-bold text-white">New Work Order</h1>
      {err && <div className="rounded bg-red-950/70 p-2 text-xs text-red-300">{err}</div>}
      <div>
        <label className="mb-1 block text-xs text-zinc-400">Title</label>
        <input className="input" value={title} onChange={(e) => setTitle(e.target.value)} minLength={3} maxLength={100} required />
      </div>
      <div>
        <label className="mb-1 block text-xs text-zinc-400">Description</label>
        <textarea className="input min-h-[90px]" value={description} onChange={(e) => setDescription(e.target.value)} />
      </div>
      <div className="grid grid-cols-2 gap-3">
        <div>
          <label className="mb-1 block text-xs text-zinc-400">Priority</label>
          <select className="input" value={priority} onChange={(e) => setPriority(e.target.value as WorkOrderPriority)}>
            <option value="low">Low</option><option value="medium">Medium</option><option value="high">High</option>
          </select>
        </div>
        <div>
          <label className="mb-1 block text-xs text-zinc-400">Status</label>
          <select className="input" value={status} onChange={(e) => setStatus(e.target.value as WorkOrderStatus)}>
            <option value="pending">Pending</option><option value="in_progress">In Progress</option><option value="done">Done</option>
          </select>
        </div>
      </div>
      <div className="flex gap-2">
        <button className="btn" disabled={create.isPending}>{create.isPending ? 'Creating...' : 'Create'}</button>
        <Link to="/app" className="btn-ghost">Cancel</Link>
      </div>
    </form>
  );
}

export function WorkOrderDetailPage() {
  const { id } = useParams();
  const { data: me } = useMe();
  const qc = useQueryClient();
  const nav = useNavigate();
  const q = useQuery({ queryKey: ['work-order', id], queryFn: () => api.get<WorkOrderPublic>(`/work-orders/${id}`) });
  const [title, setTitle] = useState('');
  const [description, setDescription] = useState('');
  const [priority, setPriority] = useState<WorkOrderPriority>('medium');
  const [status, setStatus] = useState<WorkOrderStatus>('pending');
  const [editing, setEditing] = useState(false);
  const [err, setErr] = useState('');

  if (q.isLoading) return <div className="text-sm text-zinc-400">Loading...</div>;
  if (q.error || !q.data) return <div className="text-sm text-red-400">{errMsg(q.error)}</div>;
  const wo = q.data;
  const canWrite = me?.role !== 'viewer' && (me?.role === 'admin' || me?.id === wo.owner.id);

  const startEdit = () => {
    setTitle(wo.title); setDescription(wo.description ?? ''); setPriority(wo.priority); setStatus(wo.status); setErr(''); setEditing(true);
  };

  const save = async (e: FormEvent) => {
    e.preventDefault();
    setErr('');
    try {
      const upd = await api.patch<WorkOrderPublic>(`/work-orders/${wo.id}`, {
        title, description: description || null, priority, status, version: wo.version,
      });
      qc.setQueryData(['work-order', id], upd);
      qc.invalidateQueries({ queryKey: ['work-orders'] });
      setEditing(false);
    } catch (ex) { setErr(errMsg(ex)); }
  };

  const del = async () => {
    try {
      await api.del(`/work-orders/${wo.id}`, { version: wo.version });
      qc.invalidateQueries({ queryKey: ['work-orders'] });
      nav('/app');
    } catch (ex) { setErr(errMsg(ex)); }
  };

  return (
    <div className="card mx-auto max-w-2xl space-y-4">
      <div className="flex items-center justify-between">
        <Link to="/app" className="text-xs text-zinc-400 hover:text-amber-300">← Back to orders</Link>
        <span className="font-mono text-xs text-zinc-500">v{wo.version}</span>
      </div>
      {err && <div className="rounded bg-red-950/70 p-2 text-xs text-red-300">{err}</div>}
      {!editing ? (
        <>
          <h1 className="text-2xl font-bold text-white">{wo.title}</h1>
          <div className="flex gap-2 text-xs">
            <span className={`rounded border px-2 py-0.5 capitalize ${PRI_CLS[wo.priority]}`}>{wo.priority}</span>
            <span className={`rounded px-2 py-0.5 ${ST_CLS[wo.status]}`}>{wo.status.replace('_', ' ')}</span>
          </div>
          <p className="whitespace-pre-wrap text-sm text-zinc-300">{wo.description || 'No description.'}</p>
          <div className="text-xs text-zinc-500">Owner: {wo.owner.name} ({wo.owner.email})</div>
          {canWrite && (
            <div className="flex gap-2 pt-2">
              <button className="btn" onClick={startEdit}>Edit</button>
              <button className="btn-danger" onClick={del}>Delete</button>
            </div>
          )}
        </>
      ) : (
        <form onSubmit={save} className="space-y-3">
          <input className="input" value={title} onChange={(e) => setTitle(e.target.value)} minLength={3} maxLength={100} required />
          <textarea className="input min-h-[90px]" value={description} onChange={(e) => setDescription(e.target.value)} />
          <div className="grid grid-cols-2 gap-3">
            <select className="input" value={priority} onChange={(e) => setPriority(e.target.value as WorkOrderPriority)}>
              <option value="low">Low</option><option value="medium">Medium</option><option value="high">High</option>
            </select>
            <select className="input" value={status} onChange={(e) => setStatus(e.target.value as WorkOrderStatus)}>
              <option value="pending">Pending</option><option value="in_progress">In Progress</option><option value="done">Done</option>
            </select>
          </div>
          <div className="flex gap-2">
            <button className="btn">Save changes</button>
            <button type="button" className="btn-ghost" onClick={() => setEditing(false)}>Cancel</button>
          </div>
        </form>
      )}
    </div>
  );
}
