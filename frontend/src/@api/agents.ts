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

export interface PlaybookStageTask {
    code: string;
    name: string;
    estimate_hours: number;
}

export interface PlaybookStage {
    key: string;
    name: string;
    sort_order: number;
    tasks?: PlaybookStageTask[];
    /** TRUE=阻塞后续阶段（串行门禁，现有默认）；FALSE=并行支线 */
    blocking: boolean;
    /** 并行支线的启动时机（同流程阶段 key），空=前一阶段完成后启动 */
    start_after: string;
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

/** 更新阶段的「阻塞后续阶段 / 启动时机」配置（只动这两个字段）。 */
export function updatePlaybookStage(
    playbookId: string,
    stageKey: string,
    patch: { blocking: boolean; start_after: string },
): Promise<{ ok: boolean; blocking: boolean; start_after: string }> {
    return request(`/api/admin/playbooks/${playbookId}/stages/${encodeURIComponent(stageKey)}`, {
        method: "PATCH",
        body: JSON.stringify(patch),
    });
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
    eval_total: number;
    eval_passed: number;
    eval_pass_rate: number;
}

export function getEvalSummary(): Promise<EvalSummary> {
    return request("/api/admin/eval/summary");
}

export interface EvalCase {
    id: string;
    name: string;
    kind: "weekly_report" | "review";
    description: string;
    input: Record<string, unknown>;
    expectations: Record<string, unknown>;
    enabled: boolean;
    last_status: string;
    last_score: number;
    last_run_at: string | null;
    created_at: string;
    updated_at: string;
}

export interface EvalCheck {
    name: string;
    passed: boolean;
    detail: string;
}

export interface EvalRun {
    id: string;
    case_id: string;
    case_name: string;
    kind: string;
    status: string;
    score: number;
    checks: EvalCheck[];
    output: string;
    detail: string;
    prompt_tokens: number;
    completion_tokens: number;
    cost_usd: number;
    created_at: string;
    started_at: string | null;
    finished_at: string | null;
}

export interface EvalCaseInput {
    name: string;
    kind: "weekly_report" | "review";
    description?: string;
    input: Record<string, unknown>;
    expectations: Record<string, unknown>;
}

export function listEvalCases(): Promise<{ items: EvalCase[] }> {
    return request("/api/admin/eval/cases");
}

export function createEvalCase(payload: EvalCaseInput): Promise<EvalCase> {
    return request("/api/admin/eval/cases", { method: "POST", body: JSON.stringify(payload) });
}

export function updateEvalCase(id: string, payload: EvalCaseInput): Promise<{ ok: boolean }> {
    return request(`/api/admin/eval/cases/${id}`, { method: "PUT", body: JSON.stringify(payload) });
}

export function setEvalCaseEnabled(id: string, enabled: boolean): Promise<{ ok: boolean }> {
    return request(`/api/admin/eval/cases/${id}`, { method: "PATCH", body: JSON.stringify({ enabled }) });
}

export function deleteEvalCase(id: string): Promise<{ ok: boolean }> {
    return request(`/api/admin/eval/cases/${id}`, { method: "DELETE" });
}

export function runEvalCase(id: string): Promise<{ id: string; status: string }> {
    return request(`/api/admin/eval/cases/${id}/run`, { method: "POST" });
}

export function listEvalRuns(caseId = "", limit = 20): Promise<{ items: EvalRun[] }> {
    return request(`/api/admin/eval/runs${query({ case_id: caseId, limit })}`);
}

export interface AutonomyProject {
    id: string;
    name: string;
    code: string;
    status: string;
    enabled: boolean;
    updated_at: string | null;
}

export interface AutonomyActionItem {
    id: string;
    project_id: string;
    project_name: string;
    action: string;
    target_type: string;
    target_id: string;
    level: string;
    status: string;
    summary: string;
    before: Record<string, unknown>;
    after: Record<string, unknown>;
    reversible: boolean;
    created_at: string;
    rolled_back_at: string | null;
    rolled_back_by: string;
    rollback_note: string;
}

export interface AutonomyOverview {
    global: {
        enabled: boolean;
        actions: Record<string, boolean>;
        note: string;
        updated_at: string;
    };
    action_labels: { key: string; label: string; enabled: boolean }[];
    projects: AutonomyProject[];
    actions: AutonomyActionItem[];
}

export function getAutonomy(): Promise<AutonomyOverview> {
    return request("/api/admin/autonomy");
}

export function saveAutonomyGlobal(payload: {
    enabled: boolean;
    actions: Record<string, boolean>;
}): Promise<{ ok: boolean }> {
    return request("/api/admin/autonomy/global", { method: "PUT", body: JSON.stringify(payload) });
}

export function setProjectAutonomy(id: string, enabled: boolean): Promise<{ ok: boolean }> {
    return request(`/api/admin/autonomy/projects/${id}`, { method: "PATCH", body: JSON.stringify({ enabled }) });
}

export function rollbackAutonomyAction(id: string): Promise<{ ok: boolean; note: string }> {
    return request(`/api/admin/autonomy/actions/${id}/rollback`, { method: "POST" });
}

export interface ExceptionItem {
    id: string;
    project_id: string;
    project_name: string;
    kind: string;
    title: string;
    detail: string;
    level?: string;
    occurred_at: string;
    target_type: string;
    target_id: string;
}

export interface ExceptionBoard {
    summary: {
        overdue: number;
        gates: number;
        reviews: number;
        executions: number;
        decisions: number;
        archives: number;
        needs_input: number;
    };
    overdue: ExceptionItem[];
    gates: ExceptionItem[];
    reviews: ExceptionItem[];
    executions: ExceptionItem[];
    decisions: ExceptionItem[];
    archives: ExceptionItem[];
    needs_input: ExceptionItem[];
}

export function getExceptions(): Promise<ExceptionBoard> {
    return request("/api/admin/exceptions");
}

export function retryAgentTask(id: string): Promise<{ ok: boolean }> {
    return request(`/api/admin/exceptions/tasks/${id}/retry`, { method: "POST" });
}

export function retryTaskArchive(id: string): Promise<{ ok: boolean }> {
    return request(`/api/admin/exceptions/tasks/${id}/retry-archive`, { method: "POST" });
}

export interface TaskTypeStat {
    code: string;
    name: string;
    done: number;
    samples: number;
    rework: number;
    on_time: number;
    avg_estimate: number;
    avg_actual: number;
    ratio: number;
}

export interface MemberLoad {
    user_id: string;
    name: string;
    job_type: string;
    open_tasks: number;
    overdue: number;
    projects: number;
}

export interface Insights {
    window_days: number;
    task_types: TaskTypeStat[];
    member_loads: MemberLoad[];
}

export function getInsights(): Promise<Insights> {
    return request("/api/admin/insights");
}
export function updateAgent(
    id: string,
    payload: { name?: string; model_name?: string; concurrency?: number },
): Promise<{ ok: boolean }> {
    return request(`/api/admin/agents/${id}`, { method: "PATCH", body: JSON.stringify(payload) });
}

export interface LedgerItem {
    id: string;
    project_id: string;
    project_name: string;
    kind: "decision" | "gate" | "review" | "run" | "task";
    title: string;
    detail: string;
    actor: string;
    at: string;
    level: string;
    status: string;
}

export function listLedger(projectId = "", limit = 300): Promise<{ items: LedgerItem[] }> {
    return request(`/api/admin/ledger${query({ project_id: projectId, limit })}`);
}