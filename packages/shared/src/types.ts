export type Role = 'admin' | 'user' | 'viewer';
export type WorkOrderStatus = 'pending' | 'in_progress' | 'done';
export type WorkOrderPriority = 'low' | 'medium' | 'high';

export interface UserPublic {
  id: string;
  email: string;
  name: string;
  role: Role;
  createdAt: string;
  updatedAt: string;
}

export interface UserAdmin extends UserPublic {
  isActive: boolean;
  lastLoginAt: string | null;
  aiEnabled: boolean;
}

export interface WorkOrderPublic {
  id: string;
  title: string;
  description: string | null;
  priority: WorkOrderPriority;
  status: WorkOrderStatus;
  owner: { id: string; name: string; email: string };
  version: number;
  createdAt: string;
  updatedAt: string;
}

export interface CursorPage<T> {
  items: T[];
  nextCursor: string | null;
}

export interface OffsetPage<T> {
  items: T[];
  page: number;
  limit: number;
  total: number;
}

export interface Metrics {
  users: number;
  workOrders: number;
  uptimeSeconds: number;
}

export interface AgentConfig {
  name: string;
  enabled: boolean;
  mode: 'suggest' | 'auto-apply';
  allowedFields: string[];
  dailyActionCap: number;
  flagThreshold: WorkOrderPriority;
  workingHours: string;
  updatedBy: string | null;
  updatedAt: string;
}

export interface AgentRun {
  id: string;
  mode: 'copilot' | 'autonomous';
  actorId: string | null;
  agentName?: string;
  status: string;
  model: string;
  inputTokens: number;
  outputTokens: number;
  startedAt: string;
  finishedAt: string | null;
}

export interface SuccessEnvelope<T> {
  success: true;
  data: T;
}

export interface ErrorEnvelope {
  success: false;
  error: { code: string; message: string; details?: { field: string; message: string }[] };
  requestId: string;
}
