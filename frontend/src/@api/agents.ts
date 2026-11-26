/** 智能体中心：身份、流程、事件、提议。 */
import { query, request } from "@/@api/http";

export interface AgentItem {
    id: string;
    kind: string;
    name: string;
    status: string;
    role: string;
    capabilities: string[];
    model_provider: string;
    model_name: string;
    concurrency: number;
    created_at: string;
}

export interface PlaybookStage {
    key: string;
    name: string;
    sort_order: number;
}

export interface PlaybookItem {
    id: string;
    project_type: string;
    version: number;
    status: string;
    gate_policy: Record<string, unknown>;
    stages: PlaybookStage[];
}

export interface DomainEvent {
    id: string;
    type: string;
    aggregate_type: string;
    aggregate_id: string;
    project_id: string;
    actor_type: string;
    actor_id: string;
    payload: Record<string, unknown>;
    occurred_at: string;
    processed_at: string | null;
    attempts: number;
    last_error: string;
}

export interface EventSummary {
    total: number;
    pending: number;
    today: number;
}

export interface DecisionItem {
    id: string;
    agent_id: string;
    agent_name: string;
    event_id: string;
    project_id: string;
    project_name: string;
    action: string;
    target_type: string;
    target_id: string;
    title: string;
    reason: string;
    evidence: Record<string, unknown>;
    payload: Record<string, unknown>;
    status: string;
    risk_level: string;
    proposed_at: string;
    decided_by: string;
    decided_at: string | null;
    executed_at: string | null;
    error: string;
}

export function listAgents(): Promise<{ items: AgentItem[] }> {
    return request("/api/admin/agents");
}

export function setAgentStatus(id: string, status: string): Promise<{ ok: boolean }> {
    return request(`/api/admin/agents/${id}`, { method: "PATCH", body: JSON.stringify({ status }) });
}

export function listPlaybooks(): Promise<{ items: PlaybookItem[] }> {
    return request("/api/admin/playbooks");
}

export function listDomainEvents(limit = 80): Promise<{ items: DomainEvent[]; summary: EventSummary }> {
    return request(`/api/admin/events${query({ limit })}`);
}

export function listDecisions(status = ""): Promise<{ items: DecisionItem[] }> {
    return request(`/api/admin/decisions${query({ status })}`);
}

export function decideProposal(id: string, status: "已批准" | "已拒绝"): Promise<{ ok: boolean }> {
    return request(`/api/admin/decisions/${id}`, { method: "PATCH", body: JSON.stringify({ status }) });
}

export interface KnowledgeDoc {
    id: string;
    project_id: string;
    source_type: string;
    source_id: string;
    title: string;
    chunks: number;
    metadata: Record<string, unknown>;
    created_at: string;
    updated_at: string;
}

export interface KnowledgeHit {
    ref: string;
    doc_id: string;
    title: string;
    source_type: string;
    source_id: string;
    content: string;
    score: number;
    updated_at: string;
}

export function getKnowledge(projectId: string, q = ""): Promise<{ docs: KnowledgeDoc[]; hits: KnowledgeHit[] }> {
    return request(`/api/admin/knowledge${query({ project_id: projectId, q })}`);
}

export interface EvalSummary {
    review_total: number;
    review_passed: number;
    review_rework: number;
    review_pass_rate: number;
    review_rework_rate: number;
    run_total: number;
    run_success: number;
    run_failed: number;
    run_success_rate: number;
    tokens: number;
    cost_usd: number;
    gate_total: number;
    gate_passed: number;
    gate_pass_rate: number;
    decision_total: number;
    decision_auto: number;
    auto_decision_rate: number;
    task_done: number;
    task_on_time: number;
    task_on_time_rate: number;
}

export function getEvalSummary(): Promise<EvalSummary> {
    return request("/api/admin/eval/summary");
}
