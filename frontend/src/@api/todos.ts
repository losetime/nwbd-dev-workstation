/** 我的待办：待处理（例外）+ 执行监控。 */
import { request } from "@/@api/http";

export type PendingKind =
    | "overdue"
    | "gate"
    | "review"
    | "execution"
    | "decision"
    | "archive"
    | "needs_input";

export interface PendingItem {
    kind: PendingKind;
    label: string;
    title: string;
    detail: string;
    project_id: string;
    project_name: string;
    target_type: string;
    target_id: string;
    occurred_at: string;
    level: string;
}

export interface ExecutionItem {
    run_id: string;
    task_id: string;
    task_name: string;
    project_id: string;
    project_name: string;
    status: string;
    /** 第几次尝试，>1 时页面显示「第 N 次」。 */
    attempt: number;
    actor: string;
    model: string;
    skill: string;
    progress: string;
    log_tail: string;
    error: string;
    started_at: string;
    finished_at: string | null;
    elapsed: number;
}

export interface TodoCounts {
    pending: number;
    running: number;
    total: number;
}

export interface TodosResult {
    pending: PendingItem[];
    executions: ExecutionItem[];
    counts: TodoCounts;
}

export function listTodos(): Promise<TodosResult> {
    return request<TodosResult>("/api/todos");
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
