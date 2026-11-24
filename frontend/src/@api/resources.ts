/** 资源视图：研发部人员负荷。 */
import { request } from "@/@api/http";

export interface ResourceSummary {
    people: number;
    assignments: number;
    open_tasks: number;
    overdue: number;
}

export interface ResourcePerson {
    id: string;
    name: string;
    dept: string;
    job_type: string;
    title: string;
    level: string;
    project_open: number;
    daily_open: number;
    open_total: number;
    overdue: number;
    release_date: string | null;
}

export interface ResourceTask {
    id: string;
    title: string;
    status: string;
    priority: string;
    plan_start: string | null;
    plan_due: string | null;
    project_id: string;
    project_name: string;
    task_type: string;
    daily: boolean;
    overdue: boolean;
}

export interface ResourcesResult {
    summary: ResourceSummary;
    items: ResourcePerson[];
}

export function listResources(): Promise<ResourcesResult> {
    return request<ResourcesResult>("/api/resources");
}

export function listPersonTasks(id: string): Promise<{ person: { id: string; name: string }; items: ResourceTask[] }> {
    return request(`/api/resources/${id}/tasks`);
}

export function getPersonCalendar(
    id: string,
    days = 14,
): Promise<{ person: { id: string; name: string }; start: string; days: number; items: ResourceTask[] }> {
    return request(`/api/resources/${id}/calendar?days=${days}`);
}
