import { useState, type FormEvent } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import type { UserPublic } from '@workorders/shared';
import { api, errMsg } from '../api';

export function LandingPage() {
  return (
    <div className="flex min-h-screen flex-col items-center justify-center bg-[#0f1115] px-4 text-center">
      <div className="max-w-xl space-y-5">
        <span className="inline-block rounded-full border border-amber-400/30 bg-amber-400/10 px-3 py-1 text-xs font-medium text-amber-300">
          Field Service Dispatch · Go + MongoDB
        </span>
        <h1 className="text-4xl font-bold tracking-tight text-white sm:text-5xl">Work Order Desk</h1>
        <p className="text-sm text-zinc-400">
          Track field maintenance orders from dispatch to completion with optimistic concurrency, role-based access, and instant search.
        </p>
        <div className="flex justify-center gap-3 pt-2">
          <Link to="/login" className="btn">Sign in</Link>
          <Link to="/register" className="btn-ghost">Create account</Link>
        </div>
      </div>
    </div>
  );
}

export function AuthPage({ mode }: { mode: 'login' | 'register' }) {
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [name, setName] = useState('');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const qc = useQueryClient();
  const nav = useNavigate();

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setErr('');
    setBusy(true);
    try {
      const user = mode === 'login'
        ? await api.post<UserPublic>('/auth/login', { email, password })
        : await api.post<UserPublic>('/auth/register', { email, password, name });
      qc.setQueryData(['me'], user);
      nav('/app');
    } catch (ex) {
      setErr(errMsg(ex));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex min-h-screen items-center justify-center bg-[#0f1115] px-4">
      <form onSubmit={submit} className="card w-full max-w-sm space-y-4">
        <h1 className="text-xl font-bold text-white">{mode === 'login' ? 'Sign in' : 'Create account'}</h1>
        {err && <div className="rounded-lg border border-red-800 bg-red-950/60 px-3 py-2 text-xs text-red-300">{err}</div>}
        {mode === 'register' && (
          <div>
            <label className="mb-1 block text-xs text-zinc-400">Name</label>
            <input className="input" value={name} onChange={(e) => setName(e.target.value)} placeholder="Alex Rivera" required />
          </div>
        )}
        <div>
          <label className="mb-1 block text-xs text-zinc-400">Email</label>
          <input className="input" type="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="you@example.com" required />
        </div>
        <div>
          <label className="mb-1 block text-xs text-zinc-400">Password</label>
          <input className="input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder="8+ chars, letter & digit" required />
        </div>
        <button className="btn w-full" disabled={busy}>{busy ? 'Please wait...' : mode === 'login' ? 'Sign in' : 'Create account'}</button>
        <div className="flex justify-between text-xs text-zinc-400">
          <Link to={mode === 'login' ? '/register' : '/login'} className="hover:text-amber-300">
            {mode === 'login' ? 'Create account' : 'Already have an account?'}
          </Link>
          {mode === 'login' && <Link to="/forgot-password" className="hover:text-amber-300">Forgot password?</Link>}
        </div>
      </form>
    </div>
  );
}

export function ForgotResetPage({ mode }: { mode: 'forgot' | 'reset' }) {
  const [params] = useSearchParams();
  const [email, setEmail] = useState('');
  const [token, setToken] = useState(params.get('token') ?? '');
  const [password, setPassword] = useState('');
  const [msg, setMsg] = useState('');
  const [err, setErr] = useState('');
  const nav = useNavigate();
  const qc = useQueryClient();

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setErr('');
    setMsg('');
    try {
      if (mode === 'forgot') {
        await api.post('/auth/forgot-password', { email });
        setMsg('If that email exists, a reset link has been sent.');
      } else {
        const u = await api.post<UserPublic>('/auth/reset-password', { token, password });
        qc.setQueryData(['me'], u);
        nav('/app');
      }
    } catch (ex) {
      setErr(errMsg(ex));
    }
  };

  return (
    <div className="flex min-h-screen items-center justify-center bg-[#0f1115] px-4">
      <form onSubmit={submit} className="card w-full max-w-sm space-y-4">
        <h1 className="text-xl font-bold text-white">{mode === 'forgot' ? 'Reset password' : 'Set new password'}</h1>
        {msg && <div className="rounded-lg border border-emerald-800 bg-emerald-950/60 px-3 py-2 text-xs text-emerald-300">{msg}</div>}
        {err && <div className="rounded-lg border border-red-800 bg-red-950/60 px-3 py-2 text-xs text-red-300">{err}</div>}
        {mode === 'forgot' ? (
          <input className="input" type="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="you@example.com" required />
        ) : (
          <>
            <input className="input" value={token} onChange={(e) => setToken(e.target.value)} placeholder="Reset token" required />
            <input className="input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder="New password" required />
          </>
        )}
        <button className="btn w-full">{mode === 'forgot' ? 'Send reset link' : 'Update password'}</button>
        <div className="text-center text-xs text-zinc-400"><Link to="/login" className="hover:text-amber-300">Back to sign in</Link></div>
      </form>
    </div>
  );
}
