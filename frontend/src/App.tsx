import { useState } from 'react';
import { Link, Navigate, Outlet, Route, Routes, useLocation, useNavigate } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { UserPublic } from '@workorders/shared';
import { api } from './api';
import { AuthPage, ForgotResetPage, LandingPage } from './pages/AuthAndLanding';
import { WorkOrderDetailPage, WorkOrderListPage, WorkOrderNewPage } from './pages/WorkOrders';
import { AdminAgentsPage, AdminUsersPage, AdminWorkOrdersPage, ProfilePage } from './pages/AdminAndProfile';
import { CopilotDrawer } from './pages/Copilot';

export function useMe() {
  return useQuery({ queryKey: ['me'], queryFn: () => api.get<UserPublic>('/users/me') });
}

function Layout() {
  const { data: user, isLoading } = useMe();
  const qc = useQueryClient();
  const nav = useNavigate();
  const loc = useLocation();
  const [copilotOpen, setCopilotOpen] = useState(false);
  if (isLoading) return <div className="p-10 text-center text-zinc-400">Loading...</div>;
  if (!user) return <Navigate to="/login" replace />;

  const linkCls = (p: string) =>
    `rounded-md px-3 py-1.5 text-sm font-medium ${loc.pathname === p ? 'bg-amber-400/15 text-amber-300' : 'text-zinc-300 hover:bg-zinc-800'}`;

  const logout = async () => {
    await api.post('/auth/logout').catch(() => {});
    qc.setQueryData(['me'], null);
    qc.clear();
    nav('/login');
  };

  return (
    <div className="min-h-screen bg-[#0f1115] text-zinc-100">
      <header className="sticky top-0 z-10 border-b border-zinc-800 bg-[#0f1115]/90 backdrop-blur">
        <div className="mx-auto flex max-w-5xl items-center justify-between px-4 py-3">
          <div className="flex items-center gap-2">
            <Link to="/app" className="mr-3 font-bold tracking-tight text-amber-400">WORK ORDER DESK</Link>
            <Link to="/app" className={linkCls('/app')}>Orders</Link>
            {user.role !== 'viewer' && <Link to="/app/work-orders/new" className={linkCls('/app/work-orders/new')}>+ New</Link>}
            {(user.role === 'admin' || user.role === 'viewer') && <Link to="/app/admin/work-orders" className={linkCls('/app/admin/work-orders')}>All Orders</Link>}
            {user.role === 'admin' && <Link to="/app/admin" className={linkCls('/app/admin')}>Admin</Link>}
            {user.role === 'admin' && <Link to="/app/admin/agents" className={linkCls('/app/admin/agents')}>Agents</Link>}
            <Link to="/app/profile" className={linkCls('/app/profile')}>Profile</Link>
          </div>
          <div className="flex items-center gap-2 text-xs">
            <button
              type="button"
              data-testid="copilot-toggle"
              onClick={() => setCopilotOpen((o) => !o)}
              className="rounded-lg border border-amber-400/40 bg-amber-400/15 px-3 py-1.5 text-xs font-semibold text-amber-300 hover:bg-amber-400/25 transition"
            >
              AI Copilot
            </button>
            <span className="hidden text-zinc-400 sm:inline">{user.name} · <span className="uppercase text-amber-300">{user.role}</span></span>
            <button onClick={logout} className="btn-ghost text-xs">Sign out</button>
          </div>
        </div>
      </header>
      <main className="mx-auto max-w-5xl px-4 py-6"><Outlet /></main>
      <CopilotDrawer open={copilotOpen} onClose={() => setCopilotOpen(false)} />
    </div>
  );
}

function GuestOnly() {
  const { data: user } = useMe();
  return user ? <Navigate to="/app" replace /> : <Outlet />;
}

export function App() {
  return (
    <Routes>
      <Route path="/" element={<LandingPage />} />
      <Route element={<GuestOnly />}>
        <Route path="/login" element={<AuthPage mode="login" />} />
        <Route path="/register" element={<AuthPage mode="register" />} />
        <Route path="/forgot-password" element={<ForgotResetPage mode="forgot" />} />
        <Route path="/reset-password" element={<ForgotResetPage mode="reset" />} />
      </Route>
      <Route element={<Layout />}>
        <Route path="/app" element={<WorkOrderListPage />} />
        <Route path="/app/work-orders" element={<WorkOrderListPage />} />
        <Route path="/app/work-orders/new" element={<WorkOrderNewPage />} />
        <Route path="/app/work-orders/:id" element={<WorkOrderDetailPage />} />
        <Route path="/app/profile" element={<ProfilePage />} />
        <Route path="/app/admin" element={<AdminUsersPage />} />
        <Route path="/app/admin/work-orders" element={<AdminWorkOrdersPage />} />
        <Route path="/app/admin/agents" element={<AdminAgentsPage />} />
        <Route path="/app/admin/agents/runs" element={<AdminAgentsPage />} />
      </Route>
      <Route path="*" element={<div className="p-12 text-center text-zinc-400">404 — <Link to="/" className="text-amber-400 underline">Home</Link></div>} />
    </Routes>
  );
}
