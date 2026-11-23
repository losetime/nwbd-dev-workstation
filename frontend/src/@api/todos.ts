/** 我的待办：任务 / 困难 / 风险 / 审批中的只读聚合。 */
import { request } from "@/@api/http";

export type TodoType = "task" | "issue" | "risk" | "approval";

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
    // 审批
    kind?: "task" | "change";
    applied_on?: string | null;
}

export interface TodoCounts {
    task: number;
    issue: number;
    risk: number;
    approval: number;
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
