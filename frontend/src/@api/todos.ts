/** 我的待办：任务 / 困难 / 风险 / 审批中的只读聚合。 */
import { request } from "@/@api/http";

export type TodoType = "task" | "issue" | "risk" | "approval" | "project_plan";

export interface TodoItem {
    type: TodoType;
    id: string;
    title: string;
    project_id: string;
    project_name: string;
    status: string;
    overdue?: boolean;
    // 任务
    priority?: string;
    due?: string | null;
    subtask_total?: number;
    subtask_done?: number;
    // 困难
    severity?: string;
    reported_on?: string | null;
    // 风险
    level?: string;
    target_date?: string | null;
    // 审批 / 系统待办
    kind?: string;
    applied_on?: string | null;
    created_at?: string;
}

export interface TodoCounts {
    task: number;
    issue: number;
    risk: number;
    approval: number;
    project_plan: number;
    total: number;
}

export interface TodosResult {
    items: TodoItem[];
    counts: TodoCounts;
}

export function listTodos(): Promise<TodosResult> {
    return request<TodosResult>("/api/todos");
}

/** 侧边栏徽章用：只取计数，不取条目。 */
export function getTodoCount(): Promise<TodoCounts> {
    return request<{ counts: TodoCounts }>("/api/todos?count=1").then((d) => d.counts);
}

/** 手动把系统待办标记为已处理。 */
export function markTodoDone(id: string): Promise<{ ok: boolean }> {
    return request<{ ok: boolean }>(`/api/todos/${id}/done`, { method: "PATCH" });
}
