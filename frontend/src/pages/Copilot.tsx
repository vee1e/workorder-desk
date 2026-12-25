import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { api } from '../api';

const BASE = (import.meta.env.VITE_API_URL as string | undefined) ?? '/api/v1';

interface ToolEvent {
  id: string;
  tool: string;
  args: Record<string, unknown>;
  status: 'running' | 'approval' | 'approved' | 'rejected' | 'executed' | 'error';
  summary?: string;
}

interface ChatMsg {
  role: 'user' | 'assistant';
  content: string;
  tools?: ToolEvent[];
}

export function CopilotDrawer({ open, onClose }: { open: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const [sessionId, setSessionId] = useState<string | null>(null);
  const [msgs, setMsgs] = useState<ChatMsg[]>([]);
  const [input, setInput] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const endRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    endRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, [msgs, busy]);

  if (!open) return null;

  const decide = async (toolCallId: string, approve: boolean) => {
    try {
      await api.post(`/ai/tool-calls/${toolCallId}/decide`, { approve });
      setMsgs((prev) =>
        prev.map((m) => ({
          ...m,
          tools: m.tools?.map((t) => (t.id === toolCallId ? { ...t, status: approve ? 'approved' : 'rejected' } : t)),
        })),
      );
    } catch {
      /* handled by SSE */
    }
  };

  const send = async (e: FormEvent) => {
    e.preventDefault();
    const text = input.trim();
    if (!text || busy) return;
    setInput('');
    setErr('');
    setBusy(true);

    const history = msgs.slice(-6).map((m) => ({ role: m.role, content: m.content }));
    setMsgs((prev) => [...prev, { role: 'user', content: text }, { role: 'assistant', content: '', tools: [] }]);

    try {
      let sid = sessionId;
      if (!sid) {
        const s = await api.post<{ id: string }>('/ai/sessions');
        sid = s.id;
        setSessionId(sid);
      }
      const res = await fetch(`${BASE}/ai/sessions/${sid}/messages`, {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ content: text, history }),
      });
      if (!res.ok || !res.body) throw new Error(`Copilot error (${res.status})`);

      const reader = res.body.getReader();
      const dec = new TextDecoder();
      let buf = '';
      const updateLast = (fn: (m: ChatMsg) => ChatMsg) =>
        setMsgs((prev) => {
          const last = prev[prev.length - 1];
          return last ? [...prev.slice(0, -1), fn(last)] : prev;
        });

      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        buf += dec.decode(value, { stream: true });
        let idx: number;
        while ((idx = buf.indexOf('\n\n')) !== -1) {
          const frame = buf.slice(0, idx);
          buf = buf.slice(idx + 2);
          const dataLine = frame.split('\n').find((l) => l.startsWith('data: '));
          if (!dataLine) continue;
          const ev = JSON.parse(dataLine.slice(6)) as Record<string, unknown>;
          if (ev.event === 'token' && typeof ev.content === 'string') {
            updateLast((m) => ({ ...m, content: m.content + ev.content }));
          } else if (ev.event === 'tool_call_start') {
            const t: ToolEvent = {
              id: String(ev.toolCallId),
              tool: String(ev.tool),
              args: (ev.args as Record<string, unknown>) ?? {},
              status: 'running',
            };
            updateLast((m) => ({
              ...m,
              content: m.content && !m.content.endsWith('\n\n') ? m.content.trimEnd() + '\n\n' : m.content,
              tools: [...(m.tools ?? []), t],
            }));
          } else if (ev.event === 'tool_approval_required') {
            const tid = String(ev.toolCallId);
            updateLast((m) => ({
              ...m,
              tools: (m.tools ?? []).map((t) =>
                t.id === tid ? { ...t, status: 'approval', summary: String(ev.summary ?? t.tool) } : t,
              ),
            }));
          } else if (ev.event === 'tool_result') {
            const tid = String(ev.toolCallId);
            const outcome = String(ev.outcome ?? 'executed') as ToolEvent['status'];
            updateLast((m) => ({
              ...m,
              tools: (m.tools ?? []).map((t) => (t.id === tid ? { ...t, status: outcome } : t)),
            }));
            if (outcome === 'approved') {
              qc.invalidateQueries({ queryKey: ['work-orders'] });
              qc.invalidateQueries({ queryKey: ['work-order'] });
              qc.invalidateQueries({ queryKey: ['agent-runs'] });
            }
          } else if (ev.event === 'error') {
            setErr(String(ev.message ?? 'AI request failed'));
          }
        }
      }
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : 'Copilot failed');
    } finally {
      setBusy(false);
    }
  };

  return (
    <aside
      data-testid="copilot-drawer"
      className="fixed inset-y-0 right-0 z-30 flex w-full max-w-md flex-col border-l border-zinc-800 bg-[#12151c] shadow-2xl"
    >
      <div className="flex items-center justify-between border-b border-zinc-800 px-4 py-3">
        <div>
          <div className="text-sm font-semibold text-amber-300">AI Copilot</div>
          <div className="text-[11px] text-zinc-400">Read-only tools auto-run · Mutations require approval</div>
        </div>
        <button type="button" onClick={onClose} className="btn-ghost px-2 py-1 text-xs">Close</button>
      </div>

      <div className="flex-1 space-y-3 overflow-y-auto p-4 text-sm">
        {msgs.length === 0 && (
          <div className="rounded-lg border border-zinc-800 bg-zinc-900/60 p-3 text-xs text-zinc-400">
            Ask me to inspect your work orders, reprioritize urgent leaks, or update statuses. Every write action pauses for your approval.
          </div>
        )}
        {msgs.map((m, i) => (
          <div key={i} className={`flex flex-col gap-2 ${m.role === 'user' ? 'items-end' : 'items-start'}`}>
            {m.tools && m.tools.length > 0 && (
              <div className="w-full space-y-2">
                {m.tools.map((t) => (
                  <div key={t.id} className="rounded-lg border border-zinc-700/80 bg-zinc-900/90 p-2.5 text-xs">
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-mono text-amber-300">{t.tool}</span>
                      <span
                        className={`rounded px-1.5 py-0.5 text-[10px] font-medium uppercase ${
                          t.status === 'approval'
                            ? 'bg-amber-400/20 text-amber-300'
                            : t.status === 'approved' || t.status === 'executed'
                              ? 'bg-emerald-500/20 text-emerald-300'
                              : t.status === 'rejected' || t.status === 'error'
                                ? 'bg-red-500/20 text-red-300'
                                : 'bg-zinc-800 text-zinc-400'
                        }`}
                      >
                        {t.status}
                      </span>
                    </div>
                    {Object.keys(t.args).length > 0 && (
                      <pre className="mt-1 overflow-x-auto text-[11px] text-zinc-400">{JSON.stringify(t.args)}</pre>
                    )}
                    {t.status === 'approval' && (
                      <div className="mt-2 flex gap-2">
                        <button
                          type="button"
                          data-testid="approve-tool-btn"
                          onClick={() => decide(t.id, true)}
                          className="btn px-3 py-1 text-xs"
                        >
                          Approve
                        </button>
                        <button
                          type="button"
                          onClick={() => decide(t.id, false)}
                          className="btn-danger px-3 py-1 text-xs"
                        >
                          Reject
                        </button>
                      </div>
                    )}
                  </div>
                ))}
              </div>
            )}
            {(m.content || (busy && i === msgs.length - 1 && m.role === 'assistant')) && (
              <div
                className={`max-w-[92%] whitespace-pre-wrap rounded-xl px-3.5 py-2.5 leading-relaxed ${
                  m.role === 'user' ? 'bg-amber-400 text-zinc-950 font-medium' : 'bg-zinc-800/90 text-zinc-100'
                }`}
              >
                {m.content || <span className="animate-pulse text-zinc-400">Thinking…</span>}
              </div>
            )}
          </div>
        ))}
        {err && <div className="rounded bg-red-950/70 p-2 text-xs text-red-300">{err}</div>}
        <div ref={endRef} />
      </div>

      <form onSubmit={send} className="flex gap-2 border-t border-zinc-800 p-3">
        <input
          data-testid="copilot-input"
          className="input flex-1"
          placeholder="Ask Copilot (e.g. move chiller order to in_progress)…"
          value={input}
          onChange={(e) => setInput(e.target.value)}
          disabled={busy}
        />
        <button data-testid="copilot-send" className="btn px-3" disabled={busy || !input.trim()}>
          Send
        </button>
      </form>
    </aside>
  );
}
