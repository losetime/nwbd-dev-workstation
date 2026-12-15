/** 我的待办：待处理（例外）+ 执行监控。 */
import { request } from "@/@api/http";

export type PendingKind =
    | "overdue"
    | "gate"
    | "review"
    | "execution"
    | "decision"
    | "restart"
    | "artifact_confirm"
    | "artifact_uploaded"
    | "task_missing_owner"
    | "needs_input"
    | "price_compare"
    | "quality_review_reject";

export interface PendingItem {
    kind: PendingKind;
    /** 待确认提议的动作类型（如 project.start）。 */
    action?: string;
    label: string;
    title: string;
    detail: string;
    project_id: string;
    project_name: string;
    target_type: string;
    target_id: string;
    occurred_at: string;
    /** 最近一次检查/刷新时间（系统待办）。 */
    updated_at?: string;
    level: string;
    /** 「产出已上传」对应的系统待办 ID。 */
    todo_id?: string;
    /** ?????? ID */
    notice_id?: string;
    /** 比价文件直链 */
    file_url?: string;
    /** kkFileView 在线预览地址（后端按 file_url 生成；未配预览服务时为空，回退直链） */
    preview_url?: string;
}

export interface ExecutionRow {
    key: string;
    badge: string;
    title: string;
    project: string;
    detail: string;
    actor: string;
    at: string;
}

export interface RunningExecution {
    run_id: string;
    task_id: string;
    task_name: string;
    project_id: string;
    project_name: string;
    status: string;
    actor: string;
    model: string;
    skill: string;
    progress: string;
    log_tail: string;
    error: string;
    attempt: number;
    started_at: string;
    heartbeat_at: string | null;
}

export interface RecentExecution extends RunningExecution {
    finished_at: string | null;
}

export interface TodoCounts {
    pending: number;
    running: number;
    total: number;
}

export interface TodosResult {
    pending: PendingItem[];
    executions: ExecutionRow[];
    running: RunningExecution[];
    recent: RecentExecution[];
    counts: TodoCounts;
}

export function listTodos(): Promise<TodosResult> {
    return request<TodosResult>("/api/todos");
}

/** 标记系统待办已处理。 */
/** 标记系统待办已处理 */
export function markTodoDone(id: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/todos/${id}/done`, { method: "PATCH" });
}

/** 外部入站事项：确认 */
export function confirmInboundNotice(id: string): Promise<{ ok: boolean; status: string }> {
    return request<{ ok: boolean; status: string }>(`/api/inbound-notices/${id}/confirm`, { method: "POST" });
}

/** 外部入站事项：拒绝（仅比价确认） */
export function rejectInboundNotice(id: string, reason: string): Promise<{ ok: boolean; status: string }> {
    return request<{ ok: boolean; status: string }>(`/api/inbound-notices/${id}/reject`, {
        method: "POST",
        body: JSON.stringify({ reason }),
    });
}
/** 侧边栏徽章用：只取计数，不取条目。 */
export function getTodoCount(): Promise<TodoCounts> {
    return request<{ counts: TodoCounts }>("/api/todos?count=1").then((d) => d.counts);
}

/** 项目经理 / 部门经理确认阶段推进提议。 */
export function decideProjectDecision(
    projectId: string,
    decisionId: string,
    status: "已批准" | "已拒绝",
): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/projects/${projectId}/decisions/${decisionId}`, {
        method: "PATCH",
        body: JSON.stringify({ status }),
    });
}
